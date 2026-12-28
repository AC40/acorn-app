@preconcurrency import AVFoundation
import Accelerate
import CoreMedia
import Foundation
import Speech

public enum LiveLanguage: Sendable, Equatable {
    case detecting
    case downloading(Locale)
    case hearing(Locale)
    case failed
}

package final class LiveTranscript: @unchecked Sendable {
    private static let speechToJudge = [4.0, 8, 14]
    private static let longestDownload = 45.0
    private static let longestFinish = 10.0

    private let lock = NSLock()
    private var builder: TranscriptBuilder
    private let recognizers: [SoundOrigin: TrackRecognizer]
    let lines: AsyncStream<[TranscriptSegment]>
    private let out: AsyncStream<[TranscriptSegment]>.Continuation
    private let onLanguage: @Sendable (LiveLanguage) -> Void
    private let onProblem: @Sendable (String) -> Void
    private var choosing: Task<Void, Never>?
    private var hearing: Locale?
    private var sample: [Float]?
    private var ending = false

    package init(room: Bool, onLanguage: @escaping @Sendable (LiveLanguage) -> Void, onProblem: @escaping @Sendable (String) -> Void) {
        builder = TranscriptBuilder(room: room)
        let stopped: @Sendable (String) -> Void = { onProblem(String(localized: "The live transcript stopped. (\($0))")) }
        recognizers = Dictionary(uniqueKeysWithValues: (room ? [.me] : [SoundOrigin.me, .others]).map { ($0, TrackRecognizer(onProblem: stopped)) })
        (lines, out) = AsyncStream.makeStream()
        self.onLanguage = onLanguage
        self.onProblem = onProblem
        for (origin, r) in recognizers {
            r.onHeard = { [weak self] words, final in
                self?.change { $0.heard(words, final: final, from: origin) }
            }
        }
    }

    package func speak(_ wanted: Locale?) {
        lock.withLock {
            let before = choosing
            before?.cancel()
            choosing = Task { [weak self] in
                await before?.value
                guard !Task.isCancelled else { return }
                do { try await self?.choose(wanted) } catch {
                    guard let self, !Task.isCancelled else { return }
                    onLanguage(.failed)
                    onProblem((error as? NoLanguage)?.words ?? String(localized: "The live transcript could not start. (\(error.localizedDescription))"))
                }
            }
        }
    }

    private struct NoLanguage: Error { var words: String }

    private func choose(_ wanted: Locale?) async throws {
        let locale = if let wanted { try await ready(wanted) } else { try await detect() }
        try Task.checkCancellation()
        if lock.withLock({ hearing }) != locale {
            await withTaskGroup { g in for r in recognizers.values { g.addTask { await r.hush() } } }
            lock.withLock { hearing = nil }
            for r in recognizers.values { try await r.start(locale) }
            lock.withLock { hearing = locale }
        }
        onLanguage(.hearing(locale))
    }

    private func ready(_ wanted: Locale) async throws -> Locale {
        guard let l = await SpeechModels.supported([wanted]).first else {
            throw NoLanguage(words: String(localized: "There is no live transcript: this device can't write down \(Self.name(wanted))."))
        }
        if await SpeechModels.isInstalled(l) { return l }
        onLanguage(.downloading(l))
        do { try await SpeechModels.install(l) } catch {
            throw NoLanguage(words: String(localized: "There is no live transcript: \(Self.name(l)) could not be downloaded."))
        }
        return l
    }

    private func detect() async throws -> Locale {
        onLanguage(.detecting)
        lock.withLock { sample = [] }
        defer { lock.withLock { sample = nil } }
        let own = await SpeechModels.ofThisDevice()
        var there: [Locale] = []
        for l in own {
            if await SpeechModels.isInstalled(l) { there.append(l) } else if await arrives(l) { there.append(l) }
        }
        guard let first = there.first else {
            guard let l = own.first else { throw NoLanguage(words: String(localized: "There is no live transcript: this device can't write down \(Self.name(Locale.current)).")) }
            throw NoLanguage(words: String(localized: "There is no live transcript: \(Self.name(l)) could not be downloaded."))
        }
        guard there.count > 1 else { return first }
        onLanguage(.detecting)
        var pick: LanguagePick?
        for seconds in Self.speechToJudge {
            let heard = try await speech(seconds)
            if heard.isEmpty { break }
            pick = LanguagePick(await LanguageEar.hear(heard, asAnyOf: there))
            if pick?.isClear == true || lock.withLock({ ending }) { break }
        }
        return pick?.locale ?? first
    }

    private func arrives(_ l: Locale) async -> Bool {
        onLanguage(.downloading(l))
        let download = Task { try await SpeechModels.install(l) }
        let done = Mark()
        Task { if (try? await download.value) != nil { done.set(true) } else { done.set(false) } }
        let limit = Date().addingTimeInterval(Self.longestDownload)
        while Date() < limit, !Task.isCancelled, !lock.withLock({ ending }) {
            if let ok = done.value { return ok }
            try? await Task.sleep(for: .milliseconds(200))
        }
        return done.value ?? false
    }

    private func speech(_ seconds: Double) async throws -> [Float] {
        while true {
            let (heard, enough) = lock.withLock { (sample ?? [], ending || Double(sample?.count ?? 0) >= seconds * Track.rate) }
            if enough { return heard }
            try await Task.sleep(for: .milliseconds(200))
        }
    }

    private static func name(_ l: Locale) -> String { Locale(identifier: Bundle.main.preferredLocalizations.first ?? "en").localizedString(forIdentifier: l.identifier) ?? l.identifier }

    func feed(me: [Float], others: [Float]?, at: Int) {
        let from = Double(at) / Track.rate, to = from + Double(me.count) / Track.rate
        let iSpeak = recognizers[.me]?.feed(me, at: at) ?? false
        let speak = others.map { recognizers[.others]?.feed($0, at: at) ?? false } ?? false
        if speak || iSpeak { lock.withLock { sample?.append(contentsOf: speak ? others ?? [] : me) } }
        let known = recognizers[.others]?.position(now: to) ?? to
        change {
            if speak { $0.othersSpeak(from: from, to: to) }
            return $0.tick(known)
        }
    }

    func finish() async {
        let last = lock.withLock { ending = true; return choosing }
        let limit = Task {
            try await Task.sleep(for: .seconds(Self.longestFinish))
            last?.cancel()
        }
        await last?.value
        limit.cancel()
        await withTaskGroup { g in for r in recognizers.values { g.addTask { await r.finish() } } }
        change { $0.finish() }
        out.finish()
    }

    func cancel() async {
        lock.withLock { ending = true; return choosing }?.cancel()
        for r in recognizers.values { await r.cancel() }
        out.finish()
    }

    private func change(_ body: (inout TranscriptBuilder) -> [TranscriptSegment]) {
        lock.withLock {
            let new = body(&builder)
            if !new.isEmpty { out.yield(new) }
        }
    }
}

private final class Mark: @unchecked Sendable {
    private let lock = NSLock()
    private var kept: Bool?
    var value: Bool? { lock.withLock { kept } }
    func set(_ v: Bool) { lock.withLock { kept = v } }
}

final class TrackRecognizer: @unchecked Sendable {
    static let limit = 3000

    var onHeard: (@Sendable ([HeardWord], Bool) -> Void)?
    private var locale: Locale?
    private let onProblem: @Sendable (String) -> Void
    private let lock = NSLock()

    private var gate = VoiceGate()
    private var follows = false
    /// The recognition hears the pieces without the rests between them: it gets
    /// worse for a while after a jump in time. So it counts its own seconds,
    /// and this tells where they are in the recording.
    private var places: [(heard: Double, at: Double)] = []
    private var given = 0.0
    private var waiting = 0
    private var reached = 0.0
    /// After somebody spoke it listens on for four seconds: the recognition
    /// needs the silence to know that the sentence is over. (Asking it to
    /// finalize makes it miss the start of the next sentence.)
    private static let rest = 40
    private var quiet = 0
    private var listening = false
    private var before: [(at: Int, samples: [Float])] = []
    private var early: [(at: Int, samples: [Float])] = []
    private var format: AVAudioFormat?
    private var converter: AVAudioConverter?
    private var input: AsyncStream<Piece>.Continuation?
    private var run: Run?
    private var over = false
    private var restarts = 0

    private struct Run {
        var analyzer: SpeechAnalyzer
        var work: Task<Void, Never>
        var reading: Task<Void, Never>

        func ended() async { await work.value; await reading.value }
    }
    private struct NoFormat: LocalizedError { var errorDescription: String? { String(localized: "No sound format fits.") } }

    private struct Piece: @unchecked Sendable { var sound: AVAudioPCMBuffer; var to: Double }

    init(onProblem: @escaping @Sendable (String) -> Void) {
        self.onProblem = onProblem
    }

    static func module(_ locale: Locale) -> SpeechTranscriber {
        SpeechTranscriber(locale: locale, transcriptionOptions: [], reportingOptions: [.volatileResults], attributeOptions: [.audioTimeRange])
    }

    func start(_ locale: Locale) async throws {
        let module = Self.module(locale)
        let analyzer = SpeechAnalyzer(modules: [module], options: .init(priority: .utility, modelRetention: .whileInUse))
        guard let format = await SpeechAnalyzer.bestAvailableAudioFormat(compatibleWith: [module]) else {
            throw NoFormat()
        }
        try await analyzer.prepareToAnalyze(in: format)
        let (stream, input) = AsyncStream<Piece>.makeStream(bufferingPolicy: .bufferingNewest(Self.limit))
        lock.withLock {
            run = makeRunLocked(analyzer, module, stream)
            self.locale = locale
            self.format = format
            converter = nil
            self.input = input
            (follows, places, given, waiting) = (false, [], 0, 0)
            for e in early { sendLocked(e.at, e.samples) }
            early = []
            if over { input.finish() }
        }
    }

    func hush() async {
        let old = lock.withLock {
            input?.finish()
            input = nil
            restarts = 0
            return run
        }
        guard let old else { return }
        let limit = Task {
            try await Task.sleep(for: .seconds(1.5))
            await old.analyzer.cancelAndFinishNow()
        }
        await old.ended()
        limit.cancel()
    }

    private func makeRunLocked(_ analyzer: SpeechAnalyzer, _ module: SpeechTranscriber, _ stream: AsyncStream<Piece>) -> Run {
        let reading = Task { [weak self] in
            do {
                for try await r in module.results { self?.tell(Self.words(r.text, r.range), final: r.isFinal) }
            } catch { await self?.broke(analyzer, error) }
        }
        let work = Task { [weak self] in
            do {
                for await piece in stream {
                    _ = try await analyzer.analyzeSequence(Once(AnalyzerInput(buffer: piece.sound)))
                    self?.did(piece)
                }
                try await analyzer.finalizeAndFinishThroughEndOfInput()
            } catch { await self?.broke(analyzer, error) }
        }
        return Run(analyzer: analyzer, work: work, reading: reading)
    }

    @discardableResult
    func feed(_ samples: [Float], at: Int) -> Bool {
        lock.withLock {
            guard !over else { return false }
            let open = gate.hear(samples.isEmpty ? 0 : Double(vDSP.rootMeanSquare(samples)))
            quiet = open ? 0 : quiet + 1
            if open || (listening && quiet <= Self.rest) {
                for b in before { sendLocked(b.at, b.samples) }
                before = []
                listening = true
                sendLocked(at, samples)
            } else {
                if listening { listening = false; follows = false; converter?.reset() }
                before.append((at, samples))
                if before.count > 5 { before.removeFirst() }
            }
            return open
        }
    }

    private func did(_ p: Piece) { lock.withLock { waiting -= 1; reached = p.to } }

    func position(now: Double) -> Double { lock.withLock { waiting <= 0 ? now : min(now, reached) } }

    private func sendLocked(_ at: Int, _ samples: [Float]) {
        guard let input, let format else {
            early.append((at, samples))
            if early.count > 600 { early.removeFirst() }
            return
        }
        if converter == nil, let f = AVAudioFormat(commonFormat: .pcmFormatFloat32, sampleRate: Track.rate, channels: 1, interleaved: false) {
            converter = AVAudioConverter(from: f, to: format)
            converter?.primeMethod = .none
        }
        if let converter, let from = PCM.buffer(samples, converter.inputFormat),
           let to = AVAudioPCMBuffer(pcmFormat: format, frameCapacity: AVAudioFrameCount(Double(samples.count) * format.sampleRate / Track.rate) + 64) {
            PCM.run(converter, from, to)
            if to.frameLength > 0 {
                if !follows { places.append((heard: given, at: Double(at) / Track.rate)); follows = true }
                given += Double(to.frameLength) / format.sampleRate
                if case .dropped(let lost) = input.yield(Piece(sound: to, to: Double(at + samples.count) / Track.rate)) {
                    droppedLocked(Double(lost.sound.frameLength) / format.sampleRate)
                } else { waiting += 1 }
            }
        }
    }

    func finish() async {
        lock.withLock { over = true; input?.finish() }
        let limit = Task {
            try await Task.sleep(for: .seconds(20))
            await lock.withLock { run }?.analyzer.cancelAndFinishNow()
        }
        var last: SpeechAnalyzer?
        while let now = lock.withLock({ run }), now.analyzer !== last {
            await now.ended()
            last = now.analyzer
        }
        limit.cancel()
    }

    func cancel() async {
        let now = lock.withLock { over = true; input?.finish(); return run }
        now?.work.cancel()
        now?.reading.cancel()
        await now?.analyzer.cancelAndFinishNow()
    }

    private func broke(_ analyzer: SpeechAnalyzer, _ error: any Error) async {
        let again: Bool? = lock.withLock {
            guard !over, input != nil, run?.analyzer === analyzer else { return nil }
            input?.finish()
            input = nil
            restarts += 1
            return restarts <= 5
        }
        guard let again else { return }
        guard again else { return onProblem(error.localizedDescription) }
        await analyzer.cancelAndFinishNow()
        guard let locale = lock.withLock({ locale }) else { return }
        do { try await start(locale) } catch { onProblem(error.localizedDescription) }
    }

    private func tell(_ words: [HeardWord], final: Bool) {
        let placed = lock.withLock {
            let w = Self.place(words, places)
            if final, let end = words.last?.end, let i = places.lastIndex(where: { $0.heard < end - 1 }), i > 0 { places.removeFirst(i) }
            return w
        }
        onHeard?(placed, final)
    }

    static func place(_ words: [HeardWord], _ places: [(heard: Double, at: Double)]) -> [HeardWord] {
        words.map { w in
            // The first word after a rest often begins inside the rest: its end counts.
            guard let p = places.last(where: { $0.heard <= w.end - 0.1 }) ?? places.first else { return w }
            let start = max(p.at, w.start - p.heard + p.at)
            return HeardWord(raw: w.raw, start: start, end: max(start, w.end - p.heard + p.at))
        }
    }

    private func droppedLocked(_ seconds: Double) {
        given -= seconds
        for i in places.indices.dropFirst() { places[i].heard -= seconds }
        if !places.isEmpty { places[0].at += seconds }
    }

    static func words(_ text: AttributedString, _ range: CMTimeRange) -> [HeardWord] {
        var out: [HeardWord] = []
        for run in text.runs {
            let raw = String(text[run.range].characters)
            if let t = run.audioTimeRange, t.isValid {
                out.append(HeardWord(raw: raw, start: t.start.seconds, end: t.end.seconds))
            } else if !out.isEmpty {
                out[out.count - 1].raw += raw
            } else {
                out.append(HeardWord(raw: raw, start: range.start.seconds, end: range.end.seconds))
            }
        }
        return out
    }
}

struct Once: AsyncSequence, Sendable {
    let input: AnalyzerInput
    init(_ input: AnalyzerInput) { self.input = input }
    struct Iterator: AsyncIteratorProtocol {
        var input: AnalyzerInput?
        mutating func next() async -> AnalyzerInput? { defer { input = nil }; return input }
    }
    func makeAsyncIterator() -> Iterator { Iterator(input: input) }
}
