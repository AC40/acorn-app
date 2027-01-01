@preconcurrency import AVFoundation
import Foundation
import NaturalLanguage

public struct SystemVoice: Identifiable, Hashable, Sendable {
    public var id: String
    public var name: String
    public var language: String
    public var quality: Int

    public var languageName: String { Locale.current.localizedString(forIdentifier: language) ?? language }

    public static func all() -> [SystemVoice] {
        AVSpeechSynthesisVoice.speechVoices()
            .filter { !$0.voiceTraits.contains(.isNoveltyVoice) && !$0.identifier.contains("eloquence") && !$0.identifier.hasPrefix("com.apple.speech.synthesis.voice.") }
            .map(SystemVoice.init)
            .sorted { ($0.languageName, -$0.quality, $0.name) < ($1.languageName, -$1.quality, $1.name) }
    }

    @concurrent public static func load() async -> [SystemVoice] { all() }

    public static func find(_ id: String?) -> SystemVoice? {
        id.flatMap { AVSpeechSynthesisVoice(identifier: $0) }.map(SystemVoice.init)
    }

    public static func best(for text: String, wanted: String?) -> SystemVoice? {
        let recognizer = NLLanguageRecognizer()
        recognizer.processString(String(text.prefix(600)))
        let guess = recognizer.languageHypotheses(withMaximum: 1).first.flatMap { $0.value > 0.6 ? $0.key.rawValue : nil }
        let device = Locale.preferredLanguages.first ?? "en-US"
        return choose(from: all(), language: guess, device: device, wanted: find(wanted))
    }

    static func choose(from voices: [SystemVoice], language: String?, device: String, wanted: SystemVoice?) -> SystemVoice? {
        func base(_ l: String) -> String { String(l.prefix { $0 != "-" && $0 != "_" }).lowercased() }
        if let wanted, language == nil || base(wanted.language) == base(language!) { return wanted }
        let want = language ?? device
        let fitting = voices.filter { base($0.language) == base(want) }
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

final class VoiceFile: NSObject, AVSpeechSynthesizerDelegate, @unchecked Sendable {
    private enum State {
        case new
        case speaking(CheckedContinuation<Void, any Error>, AVAudioFile?)
        case over
    }

    private let synth = AVSpeechSynthesizer()
    private let lock = NSLock()
    private var state = State.new
    private let url: URL

    private init(_ url: URL) {
        self.url = url
        super.init()
        if #available(macOS 27, iOS 27, *) { synth.delegate = self }
    }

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

    func speechSynthesizer(_ synthesizer: AVSpeechSynthesizer, didFinish utterance: AVSpeechUtterance) { end() }

    /// An empty piece is the end.
    private func add(_ pcm: AVAudioPCMBuffer) {
        guard pcm.frameLength > 0 else { return end() }
        let failure: SpeechProblem? = lock.withLock {
            guard case .speaking(let c, let open) = state else { return nil }
            do {
                let file = try open ?? AVAudioFile(forWriting: url, settings: pcm.format.settings, commonFormat: pcm.format.commonFormat, interleaved: pcm.format.isInterleaved)
                try file.write(from: pcm)
                state = .speaking(c, file)
                return nil
            } catch { return .voiceFailed(error.localizedDescription) }
        }
        if let failure { finish(.failure(failure)) }
    }

    private func end() {
        let hasSound = lock.withLock { if case .speaking(_, .some) = state { true } else { false } }
        finish(hasSound ? .success(()) : .failure(SpeechProblem.voiceFailed(String(localized: "The voice of this device made no sound."))))
    }

    private func finish(_ result: Result<Void, any Error>) {
        closeFileAndTakeContinuation()?.resume(with: result)
    }

    private func closeFileAndTakeContinuation() -> CheckedContinuation<Void, any Error>? {
        lock.withLock {
            defer { state = .over }
            if case .speaking(let c, _) = state { return c } else { return nil }
        }
    }
}
