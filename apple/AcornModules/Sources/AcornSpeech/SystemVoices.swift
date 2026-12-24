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
        // The country of the user first ("en-GB"), then the better voice.
        return fitting.max { a, b in
            (a.quality, a.language == device ? 1 : 0, a.language == "en-US" ? 1 : 0, b.name) < (b.quality, b.language == device ? 1 : 0, b.language == "en-US" ? 1 : 0, a.name)
        } ?? voices.first { base($0.language) == base(device) } ?? voices.first
    }

    init(id: String, name: String, language: String, quality: Int) {
        self.id = id
        self.name = name
        self.language = language
        self.quality = quality
    }

    /// A made-up voice, for tests.
    public static func sample(_ name: String, _ language: String) -> SystemVoice { SystemVoice(id: name, name: name, language: language, quality: 1) }

    init(_ v: AVSpeechSynthesisVoice) {
        self.init(id: v.identifier, name: v.name, language: v.language, quality: v.quality.rawValue)
    }
}

/// Speaks text into a sound file instead of the speakers, so that a system
/// voice and a server voice play the same way.
final class VoiceFile: NSObject, AVSpeechSynthesizerDelegate, @unchecked Sendable {
    private let synth = AVSpeechSynthesizer()
    private let lock = NSLock()
    private var file: AVAudioFile?
    private var done: CheckedContinuation<Void, any Error>?

    static func make(_ text: String, voice: SystemVoice?) async throws -> URL {
        let url = FileManager.default.temporaryDirectory.appending(path: "acorn-speech-\(UUID().uuidString).caf")
        let v = VoiceFile()
        do {
            try await withTaskCancellationHandler {
                try await withCheckedThrowingContinuation { c in v.run(text, voice, url, c) }
            } onCancel: { v.finish(CancellationError()) }
        } catch {
            try? FileManager.default.removeItem(at: url)
            throw error
        }
        return url
    }

    private func run(_ text: String, _ voice: SystemVoice?, _ url: URL, _ c: CheckedContinuation<Void, any Error>) {
        lock.lock()
        done = c
        lock.unlock()
        let u = AVSpeechUtterance(string: text)
        if let voice { u.voice = AVSpeechSynthesisVoice(identifier: voice.id) }
        synth.write(u) { [self] buffer in
            guard let pcm = buffer as? AVAudioPCMBuffer else { return }
            if pcm.frameLength == 0 {
                finish(file == nil ? SpeechProblem.voiceFailed("The voice of this device made no sound.") : nil)
                return
            }
            do {
                if file == nil { file = try AVAudioFile(forWriting: url, settings: pcm.format.settings, commonFormat: pcm.format.commonFormat, interleaved: pcm.format.isInterleaved) }
                try file?.write(from: pcm)
            } catch { finish(SpeechProblem.voiceFailed(error.localizedDescription)) }
        }
    }

    private func finish(_ error: (any Error)?) {
        lock.lock()
        let c = done
        done = nil
        file = nil // closes it
        lock.unlock()
        if let error { c?.resume(throwing: error) } else { c?.resume() }
    }
}
