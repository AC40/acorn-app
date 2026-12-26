import Foundation
import Observation

/// One recording or file of this device on its way to the server. It is on
/// disk until the server has everything, so a crash or a day without a
/// connection loses nothing.
@MainActor
@Observable
@dynamicMemberLookup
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

    /// What is on disk about it.
    public struct Record: Codable, Sendable {
        public var id: String
        public var source: MeetingSource
        /// The server it belongs to.
        public var accountId: String
        public var title: String
        public var botId: String?
        /// The app of the call, as the user knows it.
        public var app: String?
        public var language: String?
        public var startedAt: Date
        /// Its id on the server, once the server knows it.
        public var meetingId: String?
        public var durationMs = 0
        public var endedAt: Date?
        /// The copy of a file the user gave, in the desk's folder.
        var file: String?
        var contentType: String?
    }

    public nonisolated let id: String
    public internal(set) var record: Record
    public internal(set) var phase: Phase

    init(_ record: Record, phase: Phase) {
        id = record.id
        self.record = record
        self.phase = phase
    }

    public subscript<Value>(dynamicMember path: KeyPath<Record, Value>) -> Value { record[keyPath: path] }

    /// It runs, or was cut off and the user has not decided yet: nothing is sent.
    var isOpen: Bool { phase == .recording || phase == .unfinished }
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
    /// Why the last recording did not start, ended early, or could not be written down. Until it is read.
    public var problem: AcornError?
    /// A recording reached the server; its meeting, to offer opening it.
    public private(set) var lastSent: String?

    @ObservationIgnored private weak var store: AcornStore?
    @ObservationIgnored private let directory: URL?
    @ObservationIgnored private var reader: Task<Void, Never>?
    @ObservationIgnored private var senders: [String: Task<Void, Never>] = [:] { didSet { keepAwake?(!senders.isEmpty) } }
    @ObservationIgnored private var outgoing: [String: RecordedSegment] = [:]
    /// Tells the server about the recording that runs.
    @ObservationIgnored private var live: Task<Void, Never>?
    /// Waits between tries without a connection; short in tests.
    @ObservationIgnored var wait: @Sendable (Int) async throws -> Void = { try await Task.sleep(for: .seconds(min(30, 1 << min($0, 5)))) }
    /// Keeps an iPhone app awake while a recording is sent (set by the app).
    @ObservationIgnored public var keepAwake: ((Bool) -> Void)?

    /// - directory: where jobs and copies of files are kept; nil: only in memory (previews).
    public init(directory: URL?) {
        self.directory = directory
        jobs = readRecords().map { RecordingJob($0, phase: $0.endedAt == nil ? .unfinished : .waiting) }
    }

    /// The server that is open now. What waits for it goes on.
    public func attach(_ store: AcornStore) {
        self.store = store
        for t in senders.values { t.cancel() }
        senders = [:]
        adoptStored()
        tellServer()
        for job in jobs where !job.isOpen { send(job) }
    }

    /// The device was paired again with the same server: what waits is for
    /// the new sign-in.
    public func hand(from old: String, to new: String) {
        let mine = jobs.filter { $0.accountId == old }
        guard old != new, !mine.isEmpty else { return }
        for job in mine { job.record.accountId = new }
        save()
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
            m.detail = String(localized: "Not saved yet")
            m.durationMs = job.durationMs
            return m
        }
        guard let recorder, current?.meetingId == m.id else { return m }
        switch recorder.state {
        case .paused:
            m.state = .paused
            m.detail = String(localized: "Paused")
            m.durationMs = Int(recorder.elapsed * 1000)
        case .recording:
            m.state = .live
            m.detail = String(localized: "Live")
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
        outgoing = [:]
        tellServer()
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
        if let id = job.meetingId, let store, job.accountId == store.account.id { Task { try? await store.meetings.delete(id) } }
        remove(job)
    }

    /// Tries again now.
    public func retry(_ job: RecordingJob) {
        guard !job.isOpen else { return }
        senders[job.id]?.cancel()
        senders[job.id] = nil
        send(job)
    }

    public func clearLastSent() { lastSent = nil }

    // MARK: Files of the user

    /// Takes a copy of an audio file and sends it.
    @discardableResult
    public func add(file: URL, title: String, contentType: String, durationMs: Int, recordedAt: Date?, botId: String? = nil) async throws -> RecordingJob {
        guard let store else { throw AcornError(code: "no_server", message: String(localized: "No server is connected.")) }
        let id = UUID().uuidString.lowercased()
        let folder = folder
        let name = id + "." + (file.pathExtension.isEmpty ? "audio" : file.pathExtension), copy = folder.appendingPathComponent(name)
        do {
            // Not on the main thread: from another disk a long recording takes a while.
            try await Task.detached {
                try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
                try FileManager.default.copyItem(at: file, to: copy)
            }.value
        } catch {
            throw AcornError(code: "copy", message: String(localized: "Acorn could not read this file."), hint: error.localizedDescription)
        }
        let start = recordedAt ?? Date()
        let job = RecordingJob(.init(id: id, source: .file, accountId: store.account.id, title: title, botId: botId, startedAt: start, durationMs: durationMs,
                                     endedAt: start.addingTimeInterval(Double(durationMs) / 1000), file: name, contentType: contentType), phase: .waiting)
        jobs.insert(job, at: 0)
        do { try write() } catch {
            jobs.removeAll { $0 === job }
            try? FileManager.default.removeItem(at: copy)
            throw Self.notWritten(error)
        }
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
                case .failed(let id, let words): self.failed(id, words)
                }
            }
        }
        for job in jobs where !job.isOpen { send(job) }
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
            job.record.durationMs = r.durationMs
        }
    }

    private func closed(_ f: FinishedRecording) {
        guard let job = jobs.first(where: { $0.id == f.meetingId }) else { return }
        job.record.durationMs = f.durationMs
        job.record.endedAt = f.endedAt
        job.phase = .waiting
        end(job)
        save()
        send(job)
    }

    /// The recorder stopped by itself. What it has until then is sent.
    /// (`start` itself says when a recording did not begin.)
    private func failed(_ id: String, _ words: String) {
        guard let recorder, let job = jobs.first(where: { $0.id == id }), job.phase == .recording else { return }
        end(job)
        problem = AcornError(code: "recorder", message: words)
        guard recorder.stored.contains(where: { $0.id == id }) else { return discard(job) }
        job.phase = .unfinished
        finish(job)
    }

    /// It does not run any more.
    private func end(_ job: RecordingJob) {
        guard current === job else { return }
        current = nil
        live?.cancel()
        live = nil
    }

    /// Makes the meeting of the running recording on its server, then sends new lines once a second.
    private func tellServer() {
        live?.cancel()
        guard let store, let job = current, job.accountId == store.account.id else { return }
        live = Task { [weak self] in
            guard let id = await self?.meetingId(of: job, store) else { return }
            while !Task.isCancelled {
                await self?.sendLines(to: id, store)
                try? await Task.sleep(for: .seconds(1))
            }
        }
    }

    private func meetingId(of job: RecordingJob, _ store: AcornStore) async -> String? {
        // When the server refuses it now, sending the sound says why.
        try? await patiently { try await makeMeeting(job, store) }
    }

    private func sendLines(to id: String, _ store: AcornStore) async {
        guard !outgoing.isEmpty else { return }
        let batch = outgoing
        do {
            try await store.api.sendSegments(id, batch.values.sorted { $0.startMs < $1.startMs })
            for (k, s) in batch where outgoing[k] == s { outgoing[k] = nil }
        } catch {
            // Kept for the next round. The real transcript comes from the sound.
            if AcornError.from(error).status == 404 { outgoing = [:] }
        }
    }

    @discardableResult
    private func makeMeeting(_ job: RecordingJob, _ store: AcornStore) async throws -> String {
        if let id = job.meetingId { return id }
        let m = try await store.meetings.newRecording(NewRecording(source: job.source, botId: job.botId, title: job.title.isEmpty ? nil : job.title, app: job.app,
                                                                   startedAt: job.startedAt, language: job.language, clientId: job.id))
        job.record.meetingId = m.id
        save()
        return m.id
    }

    // MARK: Sending

    private func send(_ job: RecordingJob) {
        guard let store, job.accountId == store.account.id, senders[job.id] == nil else { return }
        // The recorder comes a moment after the app; `connect` sends then.
        if job.file == nil, recorder == nil { return }
        job.phase = .waiting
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
        }
    }

    private func deliver(_ job: RecordingJob, _ store: AcornStore) async throws {
        let files: [RecordedFile]
        if let name = job.file {
            files = [RecordedFile(part: .mix, url: folder.appendingPathComponent(name), contentType: job.contentType ?? "audio/mp4")]
        } else {
            guard let recorder else { throw AcornError(code: "no_recorder", message: String(localized: "This device can't read the recording now.")) }
            files = try await recorder.close(job.id).files
        }
        guard !files.isEmpty else { throw AcornError(code: "audio_empty", message: String(localized: "The recording is empty.")) }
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
        store.meetings.take(m)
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
                guard e.canWait else { throw e }
                tries += 1
                try await wait(tries)
            }
        }
    }

    // MARK: On disk

    private var folder: URL { directory ?? FileManager.default.temporaryDirectory }

    private func remove(_ job: RecordingJob) {
        if let name = job.file { try? FileManager.default.removeItem(at: folder.appendingPathComponent(name)) } else { recorder?.discard(job.id) }
        end(job)
        jobs.removeAll { $0 === job }
        save()
    }

    private func save() {
        do { try write() } catch { problem = Self.notWritten(error) }
    }

    private func write() throws {
        guard let directory else { return }
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        try AcornJSON.encoder.encode(jobs.map(\.record)).write(to: directory.appendingPathComponent(Self.list), options: .atomic)
    }

    private static let list = "jobs.json", damaged = "jobs-damaged.json"

    private static func notWritten(_ error: any Error) -> AcornError {
        AcornError(code: "recordings_list", message: String(localized: "Acorn could not write down what it still has to send."), hint: error.localizedDescription)
    }

    private func readRecords() -> [RecordingJob.Record] {
        guard let directory, let data = try? Data(contentsOf: directory.appendingPathComponent(Self.list)) else { return [] }
        if let all = try? AcornJSON.decoder.decode([RecordingJob.Record].self, from: data) { return all }
        // The next write would replace a list with a damaged entry: it stays beside the new one.
        try? data.write(to: directory.appendingPathComponent(Self.damaged))
        return AcornJSON.readablePart(of: [RecordingJob.Record].self, in: data) ?? []
    }
}
