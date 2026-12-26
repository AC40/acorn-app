@preconcurrency import AVFoundation
import Foundation
import NaturalLanguage

/// A voice that is on this device. It is free and works without a server.
public struct SystemVoice: Identifiable, Hashable, Sendable {
    public var id: String
    public var name: String
    /// BCP 47, like "en-GB".
    public var language: String
    /// 1 = standard, 2 = enhanced, 3 = premium.
    public var quality: Int

    public var languageName: String { Locale.current.localizedString(forIdentifier: language) ?? language }

    /// The voices of this device: the best first, joke voices left out.
    public static func all() -> [SystemVoice] {
        AVSpeechSynthesisVoice.speechVoices()
            // Not the robot voices of old Macs (Fred, Ralph) and Eloquence.
            .filter { !$0.voiceTraits.contains(.isNoveltyVoice) && !$0.identifier.contains("eloquence") && !$0.identifier.hasPrefix("com.apple.speech.synthesis.voice.") }
            .map(SystemVoice.init)
            .sorted { ($0.languageName, -$0.quality, $0.name) < ($1.languageName, -$1.quality, $1.name) }
    }

    /// The same, away from the main thread: a Mac with many voices needs a moment.
    @concurrent public static func load() async -> [SystemVoice] { all() }

    public static func find(_ id: String?) -> SystemVoice? {
        id.flatMap { AVSpeechSynthesisVoice(identifier: $0) }.map(SystemVoice.init)
    }

    /// The voice for a text: the wanted one when it speaks that language,
    /// else the best one that does.
    public static func best(for text: String, wanted: String?) -> SystemVoice? {
        let recognizer = NLLanguageRecognizer()
        recognizer.processString(String(text.prefix(600)))
        // Short texts are guesses; then the language of the device counts.
        let guess = recognizer.languageHypotheses(withMaximum: 1).first.flatMap { $0.value > 0.6 ? $0.key.rawValue : nil }
        let device = Locale.preferredLanguages.first ?? "en-US"
        return choose(from: all(), language: guess, device: device, wanted: find(wanted))
    }

    static func choose(from voices: [SystemVoice], language: String?, device: String, wanted: SystemVoice?) -> SystemVoice? {
        func base(_ l: String) -> String { String(l.prefix { $0 != "-" && $0 != "_" }).lowercased() }
        if let wanted, language == nil || base(wanted.language) == base(language!) { return wanted }
        let want = language ?? device
        let fitting = voices.filter { base($0.language) == base(want) }
        // The better voice first: a user who loaded a premium voice wants to
        // hear it. Of the same quality, the one of the user's country ("en-GB").
        return fitting.max { a, b in
            (a.quality, a.language == device ? 1 : 0, a.language == "en-US" ? 1 : 0, b.name) < (b.quality, b.language == device ? 1 : 0, b.language == "en-US" ? 1 : 0, a.name)
        } ?? voices.first { base($0.language) == base(device) } ?? voices.first
    }

    public init(id: String, name: String, language: String, quality: Int) {
        self.id = id
        self.name = name
        self.language = language
        self.quality = quality
    }

    init(_ v: AVSpeechSynthesisVoice) {
        self.init(id: v.identifier, name: v.name, language: v.language, quality: v.quality.rawValue)
    }
}

/// Speaks text into a sound file instead of the speakers, so that a system
/// voice and a server voice play the same way.
final class VoiceFile: @unchecked Sendable {
    /// The synthesizer calls on a thread of its own, and cancelling comes from
    /// any other: all of them take the lock. Once it is over nothing opens the
    /// file again.
    private enum State {
        case new
        case speaking(CheckedContinuation<Void, any Error>, AVAudioFile?)
        case over
    }

    private let synth = AVSpeechSynthesizer()
    private let lock = NSLock()
    private var state = State.new
    private let url: URL

    private init(_ url: URL) { self.url = url }

    static func make(_ text: String, voice: SystemVoice?, in folder: URL = FileManager.default.temporaryDirectory) async throws -> URL {
        let url = folder.appending(path: "acorn-speech-\(UUID().uuidString).caf")
        let v = VoiceFile(url)
        do {
            try await withTaskCancellationHandler {
                try await withCheckedThrowingContinuation { v.speak(text, voice, $0) }
            } onCancel: {
                v.finish(.failure(CancellationError()))
                v.synth.stopSpeaking(at: .immediate)
            }
        } catch {
            try? FileManager.default.removeItem(at: url)
            throw error
        }
        return url
    }

    private func speak(_ text: String, _ voice: SystemVoice?, _ c: CheckedContinuation<Void, any Error>) {
        let isCancelled = lock.withLock {
            guard case .new = state else { return true }
            state = .speaking(c, nil)
            return false
        }
        if isCancelled { return c.resume(throwing: CancellationError()) }
        let u = AVSpeechUtterance(string: text)
        if let voice { u.voice = AVSpeechSynthesisVoice(identifier: voice.id) }
        synth.write(u) { [self] buffer in
            if let pcm = buffer as? AVAudioPCMBuffer { add(pcm) }
        }
    }

    /// An empty piece is the end.
    private func add(_ pcm: AVAudioPCMBuffer) {
        let end: Result<Void, any Error>? = lock.withLock {
            guard case .speaking(let c, let open) = state else { return nil }
            guard pcm.frameLength > 0 else {
                return open == nil ? .failure(SpeechProblem.voiceFailed(String(localized: "The voice of this device made no sound."))) : .success(())
            }
            do {
                let file = try open ?? AVAudioFile(forWriting: url, settings: pcm.format.settings, commonFormat: pcm.format.commonFormat, interleaved: pcm.format.isInterleaved)
                try file.write(from: pcm)
                state = .speaking(c, file)
                return nil
            } catch { return .failure(SpeechProblem.voiceFailed(error.localizedDescription)) }
        }
        if let end { finish(end) }
    }

    /// Closes the file before anybody hears that it is ready.
    private func finish(_ result: Result<Void, any Error>) {
        let c: CheckedContinuation<Void, any Error>? = lock.withLock {
            defer { state = .over }
            if case .speaking(let c, _) = state { return c } else { return nil }
        }
        c?.resume(with: result)
    }
}
