@preconcurrency import AVFoundation
import Foundation
import Observation

@MainActor
@Observable
public final class Dictation {
    public enum Phase: Equatable, Sendable {
        case idle
        case preparing(String)
        case listening
        case finishing
    }

    public private(set) var phase: Phase = .idle
    public private(set) var text = ""
    public private(set) var level: Double = 0
    public private(set) var problem: SpeechProblem?

    public var isActive: Bool { phase != .idle }

    @ObservationIgnored public var onText: ((String) -> Void)?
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
    @ObservationIgnored private let quietLimit: Duration

    public init(devices: AudioDevices = .shared, quietLimit: Duration = .seconds(45)) {
        self.devices = devices
        self.quietLimit = quietLimit
    }

    public static func languages() async -> [Locale] {
        await DeviceRecognizer.locales().sorted {
            (Locale.current.localizedString(forIdentifier: $0.identifier) ?? $0.identifier)
                .localizedStandardCompare(Locale.current.localizedString(forIdentifier: $1.identifier) ?? $1.identifier) == .orderedAscending
        }
    }

    public func start(language: String? = nil, terms: [SpokenTerm] = [], names: [String] = []) async {
        let locale = Locale(identifier: language ?? Locale.preferredLanguages.first ?? Locale.current.identifier)
        let known = Array((terms.map(\.term) + names).prefix(100))
        await start(devices.hardware.makeRecognizer(for: locale, terms: known), devices.hardware.makeInput(for: devices), terms)
    }

    func start(_ recognizer: any Recognizer, _ input: any DictationInput, _ terms: [SpokenTerm]) async {
        guard phase == .idle else { return }
        run += 1
        let mine = run
        problem = nil
        text = ""
        done = ""
        open = ""
        self.terms = terms
        phase = .preparing(String(localized: "Getting ready…"))
        do {
            try await devices.askForMicrophone()
            guard mine == run else { return }
            try await recognizer.prepare { [weak self] step in
                if let self, mine == self.run { self.phase = .preparing(step) }
            }
            guard mine == run else { recognizer.cancel(); return }
            try await recognizer.start { [weak self] words, isFinal in
                if let self, mine == self.run { self.heard(words, isFinal) }
            } onFailure: { [weak self] error in
                guard let self, mine == self.run, self.phase != .finishing else { return }
                recognizer.cancel()
                input.stop()
                self.end(error)
            }
            guard mine == run else { recognizer.cancel(); return }
            let meter = meter
            try input.start { buffer in
                meter.hear(buffer)
                recognizer.feed(buffer)
            } onFailure: { [weak self] error in
                if let self, mine == self.run { self.microphoneIsLost(error) }
            }
            self.recognizer = recognizer
            self.input = input
            phase = .listening
            lastWords = .now
            watchOver(mine)
            microphone = devices.resolution(.input).device ?? devices.system(.input)
            listener = devices.listen { [weak self] in self?.changeMicrophone() }
        } catch {
            recognizer.cancel()
            input.stop()
            guard mine == run else { return }
            end(error)
        }
    }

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
        do { try input?.restart() } catch { microphoneIsLost(error) }
    }

    private func microphoneIsLost(_ error: any Error) {
        guard phase == .listening else { return }
        input?.stop()
        phase = .finishing
        let mine = run, recognizer = recognizer
        Task {
            try? await recognizer?.finish()
            if mine == run { end(error) }
        }
    }

    private func watchOver(_ mine: Int) {
        watch = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(for: .milliseconds(50))
                guard let self, mine == self.run else { return }
                let l = self.meter.read()
                if abs(l - self.level) > 0.01 { self.level = l }
                if self.phase == .listening, ContinuousClock.now - self.lastWords > self.quietLimit {
                    await self.stop()
                    return
                }
            }
        }
    }
}
