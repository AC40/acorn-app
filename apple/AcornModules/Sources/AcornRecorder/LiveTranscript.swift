@preconcurrency import AVFoundation
import Accelerate
import CoreMedia
import Foundation
import Speech

/// Whether this device can write down a language while it records.
package enum LiveLanguage: Sendable, Equatable {
    case ready(Locale)
    /// Apple's model for it is not on this device.
    case needsDownload(Locale)
    case unsupported
}

/// The transcript during the recording, made on this device: one recognition
/// for each track. When a language is missing there is none, and the recording
/// goes on without it. The server writes a better one afterwards.
package final class LiveTranscript: @unchecked Sendable {
    private let lock = NSLock()
    private var builder: TranscriptBuilder
    private let recognizers: [SoundOrigin: TrackRecognizer]
    /// New and changed lines in their order. It ends when the transcript is finished.
    let lines: AsyncStream<[TranscriptSegment]>
    private let out: AsyncStream<[TranscriptSegment]>.Continuation

    package init(locale: Locale, room: Bool, onProblem: @escaping @Sendable (String) -> Void) {
        builder = TranscriptBuilder(room: room)
        recognizers = Dictionary(uniqueKeysWithValues: (room ? [.me] : [SoundOrigin.me, .others]).map { ($0, TrackRecognizer(locale: locale, onProblem: onProblem)) })
        (lines, out) = AsyncStream.makeStream()
        for (origin, r) in recognizers {
            r.onHeard = { [weak self] words, final in
                self?.change { $0.heard(words, final: final, from: origin) }
            }
        }
    }

    /// Gets the recognition ready. Sound that came before is kept for it.
    package func start() async throws {
        for r in recognizers.values { try await r.start() }
    }

    /// 100 ms of each track; `at` in samples of the recording.
    func feed(me: [Float], others: [Float]?, at: Int) {
        let from = Double(at) / Track.rate, to = from + Double(me.count) / Track.rate
        recognizers[.me]?.feed(me, at: at)
        let speak = others.map { recognizers[.others]?.feed($0, at: at) ?? false } ?? false
        // Behind on a busy device: the words of the others are still to come.
        let known = recognizers[.others]?.position(now: to) ?? to
        change {
            if speak { $0.othersSpeak(from: from, to: to) }
            return $0.tick(known)
        }
    }

    func finish() async {
        await withTaskGroup { g in for r in recognizers.values { g.addTask { await r.finish() } } }
        change { $0.finish() }
        out.finish()
    }

    func cancel() async {
        for r in recognizers.values { await r.cancel() }
        out.finish()
    }

    private func change(_ body: (inout TranscriptBuilder) -> [TranscriptSegment]) {
        lock.withLock {
            let new = body(&builder)
            if !new.isEmpty { out.yield(new) }
        }
    }

    // MARK: Languages

    package static func language(_ wanted: Locale?) async -> LiveLanguage {
        guard SpeechTranscriber.isAvailable else { return .unsupported }
        var locales = [wanted ?? Locale.current]
        // The caller chose a language: no other will do.
        if wanted == nil { locales.append(Locale(identifier: "en_US")) }
        var missing: Locale?
        for l in locales {
            guard let l = await SpeechTranscriber.supportedLocale(equivalentTo: l) else { continue }
            let module = TrackRecognizer.module(l)
            if await AssetInventory.status(forModules: [module]) == .installed { return .ready(l) }
            // On this device, but this app never used it: that needs no download.
            if await SpeechTranscriber.installedLocales.contains(where: { $0.identifier(.bcp47) == l.identifier(.bcp47) }) {
                _ = try? await AssetInventory.reserve(locale: l)
                if await AssetInventory.status(forModules: [module]) == .installed { return .ready(l) }
            }
            missing = missing ?? l
        }
        return missing.map { .needsDownload($0) } ?? .unsupported
    }
}

/// Apple's recognition on one track. It gets only the times when somebody
/// speaks, each with its place in the recording: long silence costs nothing.
final class TrackRecognizer: @unchecked Sendable {
    /// Waiting sound, in pieces of 100 ms: five minutes. When the device cannot
    /// keep up, the oldest is left out (the server writes it down later).
    static let limit = 3000

    var onHeard: (@Sendable ([HeardWord], Bool) -> Void)?
    private let locale: Locale
    private let onProblem: @Sendable (String) -> Void
    private let lock = NSLock()

    private var gate = VoiceGate()
    private var follows = false
    /// The recognition hears the pieces without the rests between them: it gets
    /// worse for a while after a jump in time. So it counts its own seconds,
    /// and this tells where they are in the recording.
    private var places: [(heard: Double, at: Double)] = []
    private var given = 0.0
    /// Pieces that were given and not worked on yet, and how far it came.
    private var waiting = 0
    private var reached = 0.0
    /// After somebody spoke it listens on for four seconds: the recognition
    /// needs the silence to know that the sentence is over. (Asking it to
    /// finalize makes it miss the start of the next sentence.)
    private static let rest = 40
    private var quiet = 0
    private var listening = false
    /// The last pieces before somebody spoke: the start of a word is quiet.
    private var before: [(at: Int, samples: [Float])] = []
    /// Until the recognition is ready.
    private var early: [(at: Int, samples: [Float])] = []
    private var format: AVAudioFormat?
    private var converter: AVAudioConverter?
    private var input: AsyncStream<Piece>.Continuation?
    private var run: Run?
    private var over = false
    private var restarts = 0

    /// One recognition: its two tasks end when it is over, and start the next
    /// one first when it broke.
    private struct Run {
        var analyzer: SpeechAnalyzer
        var work: Task<Void, Never>
        var reading: Task<Void, Never>

        func ended() async { await work.value; await reading.value }
    }
    private struct NoFormat: LocalizedError { var errorDescription: String? { String(localized: "No sound format fits.") } }

    private struct Piece: @unchecked Sendable { var sound: AVAudioPCMBuffer; var to: Double }

    init(locale: Locale, onProblem: @escaping @Sendable (String) -> Void) {
        self.locale = locale
        self.onProblem = onProblem
    }

    static func module(_ locale: Locale) -> SpeechTranscriber {
        SpeechTranscriber(locale: locale, transcriptionOptions: [], reportingOptions: [.volatileResults], attributeOptions: [.audioTimeRange])
    }

    func start() async throws {
        let module = Self.module(locale)
        let analyzer = SpeechAnalyzer(modules: [module], options: .init(priority: .utility, modelRetention: .whileInUse))
        guard let format = await SpeechAnalyzer.bestAvailableAudioFormat(compatibleWith: [module]) else {
            throw NoFormat()
        }
        try await analyzer.prepareToAnalyze(in: format)
        let (stream, input) = AsyncStream<Piece>.makeStream(bufferingPolicy: .bufferingNewest(Self.limit))
        lock.withLock {
            // Under the lock: a task that breaks at once finds its run.
            let reading = Task { [weak self] in
                do {
                    for try await r in module.results { self?.tell(Self.words(r.text, r.range), final: r.isFinal) }
                } catch { await self?.broke(analyzer, error) }
            }
            let work = Task { [weak self] in
                do {
                    for await piece in stream {
                        // One after another, so that nothing piles up inside.
                        _ = try await analyzer.analyzeSequence(Once(AnalyzerInput(buffer: piece.sound)))
                        self?.did(piece)
                    }
                    try await analyzer.finalizeAndFinishThroughEndOfInput()
                } catch { await self?.broke(analyzer, error) }
            }
            run = Run(analyzer: analyzer, work: work, reading: reading)
            self.format = format
            self.input = input
            (follows, places, given, waiting) = (false, [], 0, 0)
            for e in early { send(e.at, e.samples) }
            early = []
            if over { input.finish() }
        }
    }

    /// Returns whether somebody speaks.
    @discardableResult
    func feed(_ samples: [Float], at: Int) -> Bool {
        lock.withLock {
            guard !over else { return false }
            let open = gate.hear(samples.isEmpty ? 0 : Double(vDSP.rootMeanSquare(samples)))
            quiet = open ? 0 : quiet + 1
            if open || (listening && quiet <= Self.rest) {
                for b in before { send(b.at, b.samples) }
                before = []
                listening = true
                send(at, samples)
            } else {
                if listening { listening = false; follows = false; converter?.reset() }
                before.append((at, samples))
                if before.count > 5 { before.removeFirst() }
            }
            return open
        }
    }

    private func did(_ p: Piece) { lock.withLock { waiting -= 1; reached = p.to } }

    /// So far (in seconds of the recording) everything was listened to.
    func position(now: Double) -> Double { lock.withLock { waiting <= 0 ? now : min(now, reached) } }

    /// Under the lock.
    private func send(_ at: Int, _ samples: [Float]) {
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
                    dropped(Double(lost.sound.frameLength) / format.sampleRate)
                } else { waiting += 1 }
            }
        }
    }

    func finish() async {
        lock.withLock { over = true; input?.finish() }
        // Not for ever: the files matter more.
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

    /// The recognition stopped by itself: a new one, a few times. Both tasks of
    /// a run can say so; only the first counts.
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
        do { try await start() } catch { onProblem(error.localizedDescription) }
    }

    private func tell(_ words: [HeardWord], final: Bool) {
        let placed = lock.withLock {
            let w = Self.place(words, places)
            // What is final is never asked for again.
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

    /// The device cannot keep up and the oldest sound was left out: the times
    /// of what is still waiting move. Under the lock.
    private func dropped(_ seconds: Double) {
        given -= seconds
        for i in places.indices.dropFirst() { places[i].heard -= seconds }
        if !places.isEmpty { places[0].at += seconds }
    }

    /// The words with their times. The recognition gives a time to each piece
    /// of the text; pieces without one belong to the word before.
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

/// One thing as a sequence.
private struct Once: AsyncSequence, Sendable {
    let input: AnalyzerInput
    init(_ input: AnalyzerInput) { self.input = input }
    struct Iterator: AsyncIteratorProtocol {
        var input: AnalyzerInput?
        mutating func next() async -> AnalyzerInput? { defer { input = nil }; return input }
    }
    func makeAsyncIterator() -> Iterator { Iterator(input: input) }
}
