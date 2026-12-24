@preconcurrency import AVFoundation
import Foundation
import Speech

/// Turns sound into words while it comes in.
@MainActor
protocol Recognizer: AnyObject, Sendable {
    /// Gets ready. `onStep` tells about a longer step (a download).
    func prepare(onStep: @escaping @MainActor (String) -> Void) async throws
    /// Starts; `onWords` gets the text of the piece being spoken and whether
    /// it is final. A final piece never changes again.
    func start(onWords: @escaping @MainActor (_ text: String, _ isFinal: Bool) -> Void) async throws
    nonisolated func feed(_ buffer: AVAudioPCMBuffer)
    /// Writes down what is still open, then returns.
    func finish() async throws
    func cancel()
}

/// Apple's recognition on this device: nothing leaves it and it costs
/// nothing. The newer model where the device has it, else the one of the
/// system's keyboard.
@MainActor
final class DeviceRecognizer: Recognizer {
    private enum Module {
        case speech(SpeechTranscriber)
        case dictation(DictationTranscriber)
        var any: any SpeechModule {
            switch self {
            case .speech(let m): m
            case .dictation(let m): m
            }
        }
    }

    private let locale: Locale
    private let mustMatch: Bool
    private let terms: [String]
    private var module: Module?
    private var analyzer: SpeechAnalyzer?
    private var reading: Task<Void, any Error>?
    private let feeder = Feeder()

    /// `mustMatch`: the user picked this language, so no other will do.
    init(locale: Locale, mustMatch: Bool, terms: [String]) {
        self.locale = locale
        self.mustMatch = mustMatch
        self.terms = terms
    }

    /// The languages this device can write down.
    static func locales() async -> [Locale] {
        var all: [String: Locale] = [:]
        for l in await DictationTranscriber.supportedLocales { all[l.identifier(.bcp47)] = l }
        if SpeechTranscriber.isAvailable { for l in await SpeechTranscriber.supportedLocales { all[l.identifier(.bcp47)] = l } }
        return Array(all.values)
    }

    private func pick(_ locale: Locale) async -> Module? {
        // Measured with recordings: the newer model hears names better, and
        // given words changed nothing in either. So it comes first; what it
        // mishears is put right afterwards (`SpeechText.corrected`).
        if SpeechTranscriber.isAvailable, let l = await SpeechTranscriber.supportedLocale(equivalentTo: locale) {
            return .speech(SpeechTranscriber(locale: l, transcriptionOptions: [], reportingOptions: [.volatileResults, .fastResults], attributeOptions: []))
        }
        if let l = await DictationTranscriber.supportedLocale(equivalentTo: locale) {
            return .dictation(DictationTranscriber(locale: l, contentHints: [], transcriptionOptions: [.punctuation], reportingOptions: [.volatileResults, .frequentFinalization], attributeOptions: []))
        }
        return nil
    }

    func prepare(onStep: @escaping @MainActor (String) -> Void) async throws {
        var found = await pick(locale)
        if found == nil, !mustMatch { found = await pick(Locale(identifier: "en_US")) }
        guard let found else {
            throw SpeechProblem.languageMissing(Locale.current.localizedString(forIdentifier: locale.identifier) ?? locale.identifier)
        }
        module = found
        do {
            if let request = try await AssetInventory.assetInstallationRequest(supporting: [found.any]) {
                onStep("Downloading the language…")
                try await request.downloadAndInstall()
            }
        } catch is CancellationError {
            throw CancellationError()
        } catch {
            throw SpeechProblem.downloadFailed(error.localizedDescription)
        }
        let analyzer = SpeechAnalyzer(modules: [found.any])
        if !terms.isEmpty {
            let context = AnalysisContext()
            context.contextualStrings[.general] = terms
            try? await analyzer.setContext(context)
        }
        guard let format = await SpeechAnalyzer.bestAvailableAudioFormat(compatibleWith: [found.any]) else {
            throw SpeechProblem.recognitionFailed("No audio format fits.")
        }
        try await analyzer.prepareToAnalyze(in: format)
        feeder.format = format
        self.analyzer = analyzer
    }

    func start(onWords: @escaping @MainActor (String, Bool) -> Void) async throws {
        guard let analyzer, let module else { throw SpeechProblem.recognitionFailed("Not ready.") }
        switch module {
        case .speech(let m):
            reading = Task { for try await r in m.results { onWords(String(r.text.characters), r.isFinal) } }
        case .dictation(let m):
            reading = Task { for try await r in m.results { onWords(String(r.text.characters), r.isFinal) } }
        }
        try await analyzer.start(inputSequence: feeder.stream)
    }

    nonisolated func feed(_ buffer: AVAudioPCMBuffer) { feeder.feed(buffer) }

    func finish() async throws {
        feeder.end()
        try await analyzer?.finalizeAndFinishThroughEndOfInput()
        try await reading?.value
    }

    func cancel() {
        feeder.end()
        reading?.cancel()
        let analyzer = analyzer
        Task { await analyzer?.cancelAndFinishNow() }
    }
}

extension Dictation {
    /// For checks: is the language of each model on this device?
    public static func assetState(_ language: String) async -> String {
        let locale = Locale(identifier: language)
        var out: [String] = ["speech model \(SpeechTranscriber.isAvailable ? "works here" : "does not work here")"]
        if let l = await SpeechTranscriber.supportedLocale(equivalentTo: locale) {
            out.append("speech \(await AssetInventory.status(forModules: [SpeechTranscriber(locale: l, preset: .progressiveTranscription)]))")
        }
        if let l = await DictationTranscriber.supportedLocale(equivalentTo: locale) {
            out.append("dictation \(await AssetInventory.status(forModules: [DictationTranscriber(locale: l, preset: .progressiveLongDictation)]))")
        }
        return out.joined(separator: ", ")
    }
}

/// Converts sound to the format the recognition wants and passes it on.
private final class Feeder: @unchecked Sendable {
    let stream: AsyncStream<AnalyzerInput>
    private let out: AsyncStream<AnalyzerInput>.Continuation
    private let lock = NSLock()
    private var converter: AVAudioConverter?
    var format: AVAudioFormat?

    init() { (stream, out) = AsyncStream.makeStream() }

    func end() { out.finish() }

    func feed(_ buffer: AVAudioPCMBuffer) {
        lock.lock()
        defer { lock.unlock() }
        guard let format else { return }
        if buffer.format == format { out.yield(AnalyzerInput(buffer: buffer)); return }
        if converter?.inputFormat != buffer.format {
            converter = AVAudioConverter(from: buffer.format, to: format)
            converter?.primeMethod = .none
        }
        guard let converter else { return }
        let size = AVAudioFrameCount((Double(buffer.frameLength) * format.sampleRate / buffer.format.sampleRate).rounded(.up)) + 16
        guard let to = AVAudioPCMBuffer(pcmFormat: format, frameCapacity: size) else { return }
        nonisolated(unsafe) var given = false
        nonisolated(unsafe) let from = buffer
        var failure: NSError?
        converter.convert(to: to, error: &failure) { _, status in
            if given { status.pointee = .noDataNow; return nil }
            given = true
            status.pointee = .haveData
            return from
        }
        if failure == nil, to.frameLength > 0 { out.yield(AnalyzerInput(buffer: to)) }
    }
}

/// "Hears" given words, one after another (see `SpeechStandIn`).
@MainActor
final class ScriptedRecognizer: Recognizer {
    private let words: [String]
    private let pace: Double
    private var said: [String] = []
    private var task: Task<Void, Never>?
    private var onWords: (@MainActor (String, Bool) -> Void)?

    init(words: String, perSecond: Double) {
        self.words = words.split(separator: " ").map(String.init)
        pace = perSecond
    }

    func prepare(onStep: @escaping @MainActor (String) -> Void) async throws {}

    func start(onWords: @escaping @MainActor (String, Bool) -> Void) async throws {
        self.onWords = onWords
        task = Task { [words, pace] in
            for w in words {
                try? await Task.sleep(for: .seconds(1 / pace))
                if Task.isCancelled { return }
                said.append(w)
                onWords(said.joined(separator: " "), false)
                if w.last == "." { onWords(said.joined(separator: " "), true); said = [] }
            }
        }
    }

    nonisolated func feed(_ buffer: AVAudioPCMBuffer) {}

    func finish() async throws {
        task?.cancel()
        if !said.isEmpty { onWords?(said.joined(separator: " "), true) }
    }

    func cancel() { task?.cancel() }
}
