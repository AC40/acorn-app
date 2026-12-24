import Foundation
import Observation

/// One recording or file of this device on its way to the server. It is on
/// disk until the server has everything, so a crash or a day without a
/// connection loses nothing.
@MainActor
@Observable
public final class RecordingJob: Identifiable {
    public enum Phase: Hashable, Sendable {
        case recording
        /// The app ended while it recorded: the user decides.
        case unfinished
        /// Waits for the server.
        case waiting
        /// 0…1
        case sending(Double)
        case failed(AcornError)
    }

    public nonisolated let id: String
    public let source: MeetingSource
    /// The server it belongs to.
    public let accountId: String
    public internal(set) var title: String
    public let botId: String?
    /// The app of the call, as the user knows it.
    public let app: String?
    public let language: String?
    public let startedAt: Date
    /// Its id on the server, once the server knows it.
    public internal(set) var meetingId: String?
    public internal(set) var durationMs: Int
    public internal(set) var endedAt: Date?
    public internal(set) var phase: Phase
    /// The copy of a file the user gave, in the desk's folder.
    let file: String?
    let contentType: String?

    init(_ k: Kept, phase: Phase) {
        id = k.id
        source = k.source
        accountId = k.accountId
        title = k.title
        botId = k.botId
        app = k.app
        language = k.language
        startedAt = k.startedAt
        meetingId = k.meetingId
        durationMs = k.durationMs
        endedAt = k.endedAt
        file = k.file
        contentType = k.contentType
        self.phase = phase
    }

    struct Kept: Codable {
        var id: String
        var source: MeetingSource
        var accountId: String
        var title: String
        var botId: String?
        var app: String?
        var language: String?
        var startedAt: Date
        var meetingId: String?
        var durationMs = 0
        var endedAt: Date?
        var file: String?
        var contentType: String?
    }

    var kept: Kept {
        Kept(id: id, source: source, accountId: accountId, title: title, botId: botId, app: app, language: language, startedAt: startedAt, meetingId: meetingId,
             durationMs: durationMs, endedAt: endedAt, file: file, contentType: contentType)
    }
}

/// Records with this device's recorder and brings recordings to the server.
/// One for the whole app: a recording goes on when the user opens another server.
@MainActor
@Observable
public final class RecordingDesk {
    /// Set by the app when it can record. Nil: nothing offers to.
    public var recorder: (any MeetingRecording)? { didSet { connect() } }
    /// Recordings that are not on the server yet, the newest first.
    public private(set) var jobs: [RecordingJob] = []
    /// The recording that runs now.
    public private(set) var current: RecordingJob?
    /// Why the last recording did not start, or ended early. Until it is read.
    public var problem: AcornError?
    /// A recording reached the server; its meeting, to offer opening it.
    public private(set) var lastSent: String?

    @ObservationIgnored private weak var store: AcornStore?
    @ObservationIgnored private let directory: URL?
    @ObservationIgnored private var reader: Task<Void, Never>?
    @ObservationIgnored private var senders: [String: Task<Void, Never>] = [:]
    @ObservationIgnored private var outgoing: [String: RecordedSegment] = [:]
    @ObservationIgnored private var pump: Task<Void, Never>?
    /// Waits between tries without a connection; short in tests.
    @ObservationIgnored var wait: @Sendable (Int) async throws -> Void = { try await Task.sleep(for: .seconds(min(30, 1 << min($0, 5)))) }
    /// Keeps an iPhone app awake while a recording is sent (set by the app).
    @ObservationIgnored public var keepAwake: ((Bool) -> Void)?

    /// - directory: where jobs and copies of files are kept; nil: only in memory (previews).
    public init(directory: URL?) {
        self.directory = directory
        guard let directory, let data = try? Data(contentsOf: directory.appendingPathComponent("jobs.json")),
              let kept = try? AcornJSON.decoder.decode([RecordingJob.Kept].self, from: data) else { return }
        jobs = kept.map { RecordingJob($0, phase: $0.endedAt == nil ? .unfinished : .waiting) }
    }

    /// The server that is open now. What waits for it goes on.
    public func attach(_ store: AcornStore) {
        self.store = store
        for t in senders.values { t.cancel() }
        senders = [:]
        adoptStored()
        for job in jobs where job.phase != .recording && job.phase != .unfinished { send(job) }
    }

    #if DEBUG
    /// Pictures and tests: a job in a phase, as if it came that far.
    @discardableResult
    public func show(_ phase: RecordingJob.Phase, title: String = "", source: MeetingSource = .mac, meetingId: String? = nil, minutes: Int = 42) -> RecordingJob {
        let job = RecordingJob(.init(id: UUID().uuidString, source: source, accountId: store?.account.id ?? "", title: title, startedAt: Date().addingTimeInterval(Double(-minutes * 60)),
                                     meetingId: meetingId, durationMs: minutes * 60_000), phase: phase)
        jobs = [job]
        return job
    }
    #endif

    /// The jobs of the server that is open.
    public var visible: [RecordingJob] { jobs.filter { $0.accountId == store?.account.id && $0.phase != .recording } }

    /// The job of a meeting: its sound is on this device or on its way.
    public func job(meeting id: String) -> RecordingJob? { jobs.first { $0.meetingId == id } }

    /// A meeting as this device knows it: of its own recording it knows the
    /// state and the time before the server does.
    public func asHere(_ m: Meeting) -> Meeting {
        guard m.state.isLive else { return m }
        var m = m
        if let job = job(meeting: m.id), job.phase == .unfinished {
            // The app closed while it recorded; the server does not know that.
            m.state = .paused
            m.detail = "Not saved yet"
            m.durationMs = job.durationMs
            return m
        }
        guard let recorder, current?.meetingId == m.id else { return m }
        switch recorder.state {
        case .paused:
            m.state = .paused
            m.detail = "Paused"
            m.durationMs = Int(recorder.elapsed * 1000)
        case .recording:
            m.state = .live
            m.detail = "Live"
        default: break
        }
        return m
    }

    /// The time of a running recording of this device; nil for any other meeting.
    public func elapsed(of id: String) -> TimeInterval? { current?.meetingId == id ? recorder?.elapsed : nil }

    public func canRecord(_ source: RecordingSource) -> Bool { recorder?.sources.contains(source) == true }
    public var isRecording: Bool { current != nil }

    // MARK: Recording

    /// Starts to record. The meeting is made on the server once sound comes in,
    /// so a refused permission leaves nothing behind.
    @discardableResult
    public func start(_ source: RecordingSource, title: String = "", botId: String? = nil, language: String? = nil, app: DetectedCall? = nil) async -> RecordingJob? {
        guard let recorder, let store, current == nil, !recorder.state.isActive else { return nil }
        problem = nil
        let job = RecordingJob(.init(id: UUID().uuidString.lowercased(), source: source.meetingSource, accountId: store.account.id, title: title, botId: botId,
                                     app: app?.app, language: language, startedAt: Date()), phase: .recording)
        current = job
        await recorder.start(source: source, meetingId: job.id, language: language, app: app?.appId)
        if case .failed(let words) = recorder.state {
            current = nil
            problem = AcornError(code: "recorder", message: words)
            if !recorder.stored.contains(where: { $0.id == job.id }) { return nil }
            job.phase = .unfinished
            jobs.insert(job, at: 0)
            save()
            return nil
        }
        jobs.insert(job, at: 0)
        save()
        startPump()
        return job
    }

    public func pause() {
        recorder?.pause()
        tell { store, id in try await store.meetings.pause(id) }
    }

    public func resume() {
        recorder?.resume()
        tell { store, id in try await store.meetings.resume(id) }
    }

    /// The files come through the recorder's stream, then they are sent.
    public func stop() { recorder?.stop() }

    /// The server shows the pause; when it does not hear of it, nothing is lost.
    private func tell(_ work: @escaping @MainActor (AcornStore, String) async throws -> Void) {
        guard let store, let job = current, job.accountId == store.account.id, let id = job.meetingId else { return }
        Task { try? await work(store, id) }
    }

    /// Saves a recording that a crash interrupted.
    public func finish(_ job: RecordingJob) {
        guard job.phase == .unfinished, let recorder else { return }
        job.phase = .waiting
        Task {
            do { closed(try await recorder.close(job.id)) } catch { job.phase = .failed(AcornError.from(error)) }
        }
    }

    /// Throws a recording of this device away, also its empty meeting on the server.
    public func discard(_ job: RecordingJob) {
        senders[job.id]?.cancel()
        senders[job.id] = nil
        if senders.isEmpty { keepAwake?(false) }
        if let id = job.meetingId, let store, job.accountId == store.account.id { Task { try? await store.meetings.delete(id) } }
        remove(job)
    }

    /// Tries again now.
    public func retry(_ job: RecordingJob) {
        guard job.phase != .recording, job.phase != .unfinished else { return }
        senders[job.id]?.cancel()
        senders[job.id] = nil
        send(job)
    }

    public func clearLastSent() { lastSent = nil }

    // MARK: Files of the user

    /// Takes a copy of an audio file and sends it.
    @discardableResult
    public func add(file: URL, title: String, contentType: String, durationMs: Int, recordedAt: Date?, botId: String? = nil) throws -> RecordingJob {
        guard let store else { throw AcornError(code: "no_server", message: "No server is connected.") }
        let id = UUID().uuidString.lowercased()
        let folder = directory ?? FileManager.default.temporaryDirectory
        let name = id + "." + (file.pathExtension.isEmpty ? "audio" : file.pathExtension)
        do {
            try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
            try FileManager.default.copyItem(at: file, to: folder.appendingPathComponent(name))
        } catch {
            throw AcornError(code: "copy", message: "Acorn could not read this file.", hint: error.localizedDescription)
        }
        let start = recordedAt ?? Date()
        let job = RecordingJob(.init(id: id, source: .file, accountId: store.account.id, title: title, botId: botId, startedAt: start, durationMs: durationMs,
                                     endedAt: start.addingTimeInterval(Double(durationMs) / 1000), file: name, contentType: contentType), phase: .waiting)
        jobs.insert(job, at: 0)
        save()
        send(job)
        return job
    }

    // MARK: From the recorder

    private func connect() {
        reader?.cancel()
        guard let recorder else { return }
        adoptStored()
        let output = recorder.output
        reader = Task { [weak self] in
            for await o in output {
                guard let self else { return }
                switch o {
                case .segments(let id, let list) where id == self.current?.id: for s in list { self.outgoing[s.key] = s }
                case .segments: break
                case .finished(let f): self.closed(f)
                }
            }
        }
        for job in jobs where job.phase != .recording && job.phase != .unfinished && senders[job.id] == nil { send(job) }
    }

    /// What the recorder still has from before: a recording whose job was
    /// lost is still the user's, and a job without sound is none.
    private func adoptStored() {
        guard let recorder else { return }
        let stored = recorder.stored, known = Set(jobs.map(\.id))
        if let account = store?.account.id {
            for r in stored where !known.contains(r.id) && r.id != current?.id {
                jobs.append(RecordingJob(.init(id: r.id, source: r.source.meetingSource, accountId: account, title: "", startedAt: r.startedAt, durationMs: r.durationMs), phase: .unfinished))
            }
        }
        for job in jobs where job.phase == .unfinished {
            guard let r = stored.first(where: { $0.id == job.id }) else { remove(job); continue }
            job.durationMs = r.durationMs
        }
    }

    private func closed(_ f: FinishedRecording) {
        guard let job = jobs.first(where: { $0.id == f.meetingId }) else { return }
        job.durationMs = f.durationMs
        job.endedAt = f.endedAt
        job.phase = .waiting
        if current === job {
            current = nil
            pump?.cancel()
            pump = nil
        }
        save()
        send(job)
    }

    /// Once a second: makes the meeting on the server, sends new lines, and
    /// notices when the recorder stopped by itself.
    private func startPump() {
        pump?.cancel()
        outgoing = [:]
        pump = Task { [weak self] in
            var round = 0
            while !Task.isCancelled {
                guard let self, let job = self.current else { return }
                if case .failed(let words)? = self.recorder?.state {
                    self.current = nil
                    self.problem = AcornError(code: "recorder", message: words)
                    if self.recorder?.stored.contains(where: { $0.id == job.id }) == true { job.phase = .unfinished; self.finish(job) } else { self.discard(job) }
                    return
                }
                if let store = self.store, store.account.id == job.accountId {
                    if job.meetingId == nil, round % 10 == 0 { _ = try? await self.makeMeeting(job, store) }
                    if let id = job.meetingId, !self.outgoing.isEmpty {
                        let batch = self.outgoing
                        do {
                            try await store.api.sendSegments(id, batch.values.sorted { $0.startMs < $1.startMs })
                            for (k, s) in batch where self.outgoing[k] == s { self.outgoing[k] = nil }
                        } catch {
                            // Kept for the next round. The real transcript comes from the sound.
                            if AcornError.from(error).status == 404 { self.outgoing = [:] }
                        }
                    }
                }
                round += 1
                try? await Task.sleep(for: .seconds(1))
            }
        }
    }

    @discardableResult
    private func makeMeeting(_ job: RecordingJob, _ store: AcornStore) async throws -> String {
        if let id = job.meetingId { return id }
        let m = try await store.meetings.newRecording(NewRecording(source: job.source, botId: job.botId, title: job.title.isEmpty ? nil : job.title, app: job.app,
                                                                   startedAt: job.startedAt, language: job.language, clientId: job.id))
        job.meetingId = m.id
        save()
        return m.id
    }

    // MARK: Sending

    private func send(_ job: RecordingJob) {
        guard let store, job.accountId == store.account.id, senders[job.id] == nil else { return }
        // The recorder comes a moment after the app; `connect` sends then.
        if job.file == nil, recorder == nil { return }
        job.phase = .waiting
        keepAwake?(true)
        senders[job.id] = Task { [weak self] in
            guard let self else { return }
            do {
                try await self.deliver(job, store)
                self.lastSent = job.meetingId
                // The sound is on the server: the copy here can go.
                self.remove(job)
            } catch {
                let e = AcornError.from(error)
                guard !Task.isCancelled, e.code != "cancelled" else { return }
                job.phase = .failed(e)
            }
            self.senders[job.id] = nil
            if self.senders.isEmpty { self.keepAwake?(false) }
        }
    }

    private func deliver(_ job: RecordingJob, _ store: AcornStore) async throws {
        let files: [RecordedFile]
        if let name = job.file {
            files = [RecordedFile(part: .mix, url: (directory ?? FileManager.default.temporaryDirectory).appendingPathComponent(name), contentType: job.contentType ?? "audio/mp4")]
        } else {
            guard let recorder else { throw AcornError(code: "no_recorder", message: "This device can't read the recording now.") }
            files = try await recorder.close(job.id).files
        }
        guard !files.isEmpty else { throw AcornError(code: "audio_empty", message: "The recording is empty.") }
        let sizes = files.map { f in (try? FileManager.default.attributesOfItem(atPath: f.url.path)[.size] as? Int) ?? 0 }
        let total = max(1, sizes.reduce(0, +))
        let id = try await patiently { try await self.makeMeeting(job, store) }
        var parts: [String: Int] = [:], before = 0
        for (f, size) in zip(files, sizes) {
            let base = before
            parts[f.part.rawValue] = try await store.api.uploadAudio(id, part: f.part, file: f.url, contentType: f.contentType, pause: { [weak self, wait] n in
                await MainActor.run { if n > 1 { self?.waiting(job) } }
                try await wait(n)
            }, progress: { [weak self] p in
                Task { @MainActor in self?.moved(job, to: (Double(base) + p * Double(size)) / Double(total)) }
            })
            before += size
        }
        let body = MeetingFinish(durationMs: job.durationMs, parts: parts, endedAt: job.endedAt ?? Date())
        let m = try await patiently { try await store.api.finishMeeting(id, body) }
        store.meetings.upsert(m)
    }

    private func waiting(_ job: RecordingJob) { if jobs.contains(where: { $0 === job }) { job.phase = .waiting } }

    private func moved(_ job: RecordingJob, to p: Double) {
        guard senders[job.id] != nil else { return }
        if case .sending(let old) = job.phase, p < old { return }
        job.phase = .sending(min(1, p))
    }

    /// Repeats a call until there is a connection.
    private func patiently<T>(_ work: () async throws -> T) async throws -> T {
        var tries = 0
        while true {
            do { return try await work() } catch {
                let e = AcornError.from(error)
                guard e.isConnectivity || [502, 503, 504].contains(e.status) else { throw e }
                tries += 1
                try await wait(tries)
            }
        }
    }

    // MARK: On disk

    private func remove(_ job: RecordingJob) {
        if let name = job.file { try? FileManager.default.removeItem(at: (directory ?? FileManager.default.temporaryDirectory).appendingPathComponent(name)) }
        else { recorder?.discard(job.id) }
        if current === job {
            current = nil
            pump?.cancel()
            pump = nil
        }
        jobs.removeAll { $0 === job }
        save()
    }

    private func save() {
        guard let directory else { return }
        try? FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        guard let data = try? AcornJSON.encoder.encode(jobs.map(\.kept)) else { return }
        try? data.write(to: directory.appendingPathComponent("jobs.json"), options: .atomic)
    }
}
