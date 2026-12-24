@preconcurrency import AVFoundation
import Foundation
import Observation

/// Writes down what the user says, live, on this device. It only gives out
/// text; the message field decides what to do with it, and nothing is sent.
@MainActor
@Observable
public final class Dictation {
    public enum Phase: Equatable, Sendable {
        case idle
        /// Permission, language, microphone. The words say what takes long.
        case preparing(String)
        case listening
        /// Stopped; the last words are being written down.
        case finishing
    }

    public private(set) var phase: Phase = .idle
    /// All words so far; the last ones may still change.
    public private(set) var text = ""
    /// The microphone, 0 to 1.
    public private(set) var level: Double = 0
    /// Why it did not start or stopped.
    public private(set) var problem: SpeechProblem?

    public var isActive: Bool { phase != .idle }

    /// Called with all words so far, each time they change.
    @ObservationIgnored public var onText: ((String) -> Void)?
    /// Called once when it is over (the text is final then).
    @ObservationIgnored public var onEnd: (() -> Void)?

    @ObservationIgnored private let devices: AudioDevices
    @ObservationIgnored private var input: (any DictationInput)?
    @ObservationIgnored private var recognizer: (any Recognizer)?
    @ObservationIgnored private var terms: [SpokenTerm] = []
    @ObservationIgnored private var done = ""
    @ObservationIgnored private var open = ""
    @ObservationIgnored private var run = 0
    @ObservationIgnored private var lastWords = ContinuousClock.now
    @ObservationIgnored private var watch: Task<Void, Never>?
    @ObservationIgnored private var listener: UUID?
    @ObservationIgnored private var microphone: AudioDevice?
    @ObservationIgnored private let meter = Meter()

    /// It ends by itself after this long without a word: a forgotten
    /// microphone must not stay open.
    public static let quietLimit: Duration = .seconds(45)

    public init(devices: AudioDevices = .shared) { self.devices = devices }

    /// The languages this device can write down, by name.
    public static func languages() async -> [Locale] {
        await DeviceRecognizer.locales().sorted {
            (Locale.current.localizedString(forIdentifier: $0.identifier) ?? $0.identifier)
                .localizedStandardCompare(Locale.current.localizedString(forIdentifier: $1.identifier) ?? $1.identifier) == .orderedAscending
        }
    }

    /// Starts. `language` nil uses the language of the device. `terms` are
    /// names to listen for and to write the user's way.
    public func start(language: String? = nil, terms: [SpokenTerm] = [], names: [String] = []) async {
        let standIn = SpeechStandIn.current
        let recognizer: any Recognizer
        if let words = standIn?.words {
            recognizer = ScriptedRecognizer(words: words, perSecond: standIn?.wordsPerSecond ?? 3)
        } else {
            let locale = language.map { Locale(identifier: $0) } ?? Locale(identifier: Locale.preferredLanguages.first ?? Locale.current.identifier)
            recognizer = DeviceRecognizer(locale: locale, mustMatch: language != nil, terms: Array((terms.map(\.term) + names).prefix(100)))
        }
        let input: any DictationInput
        if let standIn {
            if let file = standIn.recording { input = RecordedInput(url: URL(filePath: file)) } else { input = SilentInput() }
        } else {
            input = Microphone(devices: devices)
        }
        await start(recognizer, input, terms, permission: MicrophonePermission.ask)
    }

    /// `permission` asks for the microphone; tests put their own here, so that
    /// they never ask the system.
    func start(_ recognizer: any Recognizer, _ input: any DictationInput, _ terms: [SpokenTerm],
               permission: @MainActor () async throws -> Void) async {
        guard phase == .idle else { return }
        run += 1
        let mine = run
        problem = nil
        text = ""
        done = ""
        open = ""
        self.terms = terms
        phase = .preparing("Getting ready…")
        do {
            try await permission()
            guard mine == run else { return }
            try await recognizer.prepare { [weak self] step in
                if let self, mine == self.run { self.phase = .preparing(step) }
            }
            guard mine == run else { recognizer.cancel(); return }
            try await recognizer.start { [weak self] words, isFinal in
                if let self, mine == self.run { self.heard(words, isFinal) }
            }
            guard mine == run else { recognizer.cancel(); return }
            let meter = meter
            try input.start { buffer in
                meter.hear(buffer)
                recognizer.feed(buffer)
            }
            self.recognizer = recognizer
            self.input = input
            phase = .listening
            lastWords = .now
            watchOver(mine)
            microphone = devices.resolution(.input).device ?? devices.system(.input)
            // Another microphone was picked, or the chosen one is gone.
            listener = devices.listen { [weak self] in self?.changeMicrophone() }
        } catch {
            recognizer.cancel()
            input.stop()
            guard mine == run else { return }
            end(error)
        }
    }

    /// Stops listening and writes down the last words.
    public func stop() async {
        switch phase {
        case .idle, .finishing: return
        case .preparing: cancel(); return
        case .listening: break
        }
        let mine = run
        phase = .finishing
        input?.stop()
        do {
            try await recognizer?.finish()
            if mine == run { end(nil) }
        } catch {
            if mine == run { end(error) }
        }
    }

    /// Stops at once. Words that were not final stay as they are.
    public func cancel() {
        guard isActive else { return }
        recognizer?.cancel()
        input?.stop()
        end(nil)
    }

    public func dismissProblem() { problem = nil }

    private func end(_ error: (any Error)?) {
        run += 1
        watch?.cancel()
        devices.stopListening(listener)
        listener = nil
        recognizer = nil
        input = nil
        level = 0
        phase = .idle
        if let error, !(error is CancellationError) {
            problem = error as? SpeechProblem ?? .recognitionFailed(error.localizedDescription)
        }
        onEnd?()
    }

    private func heard(_ words: String, _ isFinal: Bool) {
        let words = SpeechText.correct(words, terms)
        if isFinal {
            done = Self.join(done, words)
            open = ""
        } else {
            open = words
        }
        let now = Self.join(done, open)
        guard now != text else { return }
        text = now
        lastWords = .now
        onText?(now)
    }

    nonisolated static func join(_ a: String, _ b: String) -> String {
        let a = a.trimmingCharacters(in: .whitespacesAndNewlines), b = b.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !a.isEmpty, let first = b.first else { return a + b }
        return a + (first.isPunctuation && !"\"“„(¿¡'’-".contains(first) ? "" : " ") + b
    }

    private func changeMicrophone() {
        let now = devices.resolution(.input).device ?? devices.system(.input)
        guard phase == .listening, now != microphone else { return }
        microphone = now
        do { try input?.restart() } catch {
            let recognizer = recognizer
            input?.stop()
            phase = .finishing
            let mine = run
            Task {
                try? await recognizer?.finish()
                if mine == run { end(error) }
            }
        }
    }

    private func watchOver(_ mine: Int) {
        watch = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(for: .milliseconds(50))
                guard let self, mine == self.run else { return }
                let l = self.meter.read()
                if abs(l - self.level) > 0.01 { self.level = l }
                if self.phase == .listening, ContinuousClock.now - self.lastWords > Self.quietLimit {
                    await self.stop()
                    return
                }
            }
        }
    }
}

/// A microphone that hears nothing (stand-in without a recording).
@MainActor
final class SilentInput: DictationInput {
    func start(_ onBuffer: @escaping @Sendable (AVAudioPCMBuffer) -> Void) throws {}
    func restart() throws {}
    func stop() {}
}

/// The loudness of the sound that goes by.
final class Meter: @unchecked Sendable {
    private let lock = NSLock()
    private var value: Double = 0

    func hear(_ buffer: AVAudioPCMBuffer) {
        guard let data = buffer.floatChannelData, buffer.frameLength > 0 else { return }
        var sum: Float = 0
        for i in 0..<Int(buffer.frameLength) { sum += data[0][i] * data[0][i] }
        let db = 10 * log10(max(sum / Float(buffer.frameLength), 1e-10))
        let level = Double(min(max((db + 55) / 43, 0), 1))
        lock.lock()
        value = max(level, value * 0.7)
        lock.unlock()
    }

    func read() -> Double {
        lock.lock()
        defer { lock.unlock() }
        let v = value
        value *= 0.85
        return v
    }
}
