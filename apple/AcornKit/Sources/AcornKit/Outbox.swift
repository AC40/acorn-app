import Foundation
import Observation

/// How far a message this device sends has come. Kept in the data of the
/// local item, so the message's row redraws when it changes.
public struct LocalSend: Codable, Hashable, Sendable {
    public enum Stage: String, Codable, Sendable {
        /// Its files are on the way to the server.
        case uploading
        case sending
        /// The server cannot be reached; it goes out by itself later.
        case waiting
        /// The server refused it. The user decides.
        case failed
    }
    public var stage: Stage
    /// Why it was not sent, and what to do.
    public var message: String?
    public var hint: String?
    public init(_ stage: Stage, error: AcornError? = nil) {
        self.stage = stage
        message = error?.message
        hint = error?.hint
    }
}

/// A message on its way to the server.
public struct OutgoingMessage: Codable, Hashable, Identifiable, Sendable {
    /// The `clientId`: the server takes a message with this id once.
    public var id: String
    public var threadId: String
    /// The bot or group that owns the thread.
    public var ownerId: String
    public var createdAt: Date
    public var draft: MessageDraft
    public var deliver: String
    public var send: LocalSend

    var delivery: BusyDelivery { BusyDelivery(rawValue: deliver) ?? .queue }
}

/// A background task waiting for its files to finish uploading and reach the server.
public struct OutgoingTask: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var botId: String
    public var threadId: String
    public var prompt: String
    public var title: String?
    public var mentions: [Mention]
    public var files: [DraftFile]
    public var createdAt: Date
}

/// Messages this device has not handed to the server yet, with their files.
///
/// Every message goes through here: it is written to disk before the first
/// try, so neither a lost connection nor a quit loses it. The messages of one
/// thread go out one after another, in the order they were written. While the
/// server cannot be reached they wait; a message the server refuses stays in
/// the thread as "Not sent" and lets the next ones pass.
@MainActor
@Observable
public final class Outbox {
    /// The folder its files are in, whichever folder that is in.
    public nonisolated static let folderName = "Outbox"

    public private(set) var messages: [OutgoingMessage] = []
    public private(set) var tasks: [OutgoingTask] = []

    @ObservationIgnored private weak var store: AcornStore?
    @ObservationIgnored private let directory: URL
    @ObservationIgnored private var runners: [String: Task<Void, Never>] = [:]
    @ObservationIgnored private var taskRunner: Task<Void, Never>?
    @ObservationIgnored private var activeTasks: Set<String> = []
    @ObservationIgnored private var uploads: [String: Task<AttachmentRef, any Error>] = [:]
    @ObservationIgnored private var refs: [String: AttachmentRef] = [:]
    @ObservationIgnored private var retry: Task<Void, Never>?
    @ObservationIgnored private var attempt = 0
    @ObservationIgnored private var stopped = false
    /// Posted at this moment: too late to take back.
    @ObservationIgnored private var posting: Set<String> = []
    /// The wait before the next try while nothing says the server is back.
    @ObservationIgnored var backoff: Backoff = {
        var b = Backoff()
        b.base = 2
        return b
    }()

    /// `directory` nil (tests, previews): kept only while the app runs.
    init(store: AcornStore, directory: URL?) {
        self.store = store
        self.directory = directory ?? FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString).appendingPathComponent(Self.folderName)
        load()
    }

    // MARK: Files

    private var filesDirectory: URL { directory.appendingPathComponent("files") }

    /// Where the bytes of a file are on this device.
    public func url(of file: DraftFile) -> URL { filesDirectory.appendingPathComponent(file.id) }

    public func data(of file: DraftFile) -> Data? { try? Data(contentsOf: url(of: file)) }

    /// Keeps the bytes of a file the user attached.
    public func add(name: String, mimeType: String, data: Data, pasted: Bool = false) throws -> DraftFile {
        let file = DraftFile(name: name, mimeType: mimeType, size: data.count, pasted: pasted ? true : nil)
        try FileManager.default.createDirectory(at: filesDirectory, withIntermediateDirectories: true)
        try data.write(to: url(of: file), options: .atomic)
        return file
    }

    /// The server's copy, when the file is uploaded.
    public func ref(of file: DraftFile) -> AttachmentRef? { file.ref ?? refs[file.id] }

    /// Uploads a file once, whoever asks: the message field right after it
    /// was attached, or the message that takes it along.
    @discardableResult
    public func upload(_ file: DraftFile) async throws -> AttachmentRef {
        if let ref = ref(of: file) { return ref }
        if let running = uploads[file.id] { return try await running.value }
        guard let api = store?.api else { throw CancellationError() }
        let url = url(of: file)
        let task = Task {
            // A large file goes from disk: it must not fill the memory.
            if file.size > Self.streamsAbove, FileManager.default.fileExists(atPath: url.path) {
                return try await api.upload(file: url, name: file.name, mimeType: file.mimeType, scratch: FileManager.default.temporaryDirectory)
            }
            guard let data = try? Data(contentsOf: url) else {
                throw AcornError(code: "file_gone", message: "“\(file.name)” is no longer on this device.", hint: "Edit the message and attach the file again.")
            }
            return try await api.upload(fileName: file.name, mimeType: file.mimeType, data: data)
        }
        uploads[file.id] = task
        defer { uploads[file.id] = nil }
        let ref = try await task.value
        refs[file.id] = ref
        return ref
    }

    nonisolated static let streamsAbove = 8 << 20

    /// The server's copies of all these files, uploaded first where needed.
    public func uploadAll(_ files: [DraftFile]) async throws -> [AttachmentRef] {
        var out: [AttachmentRef] = []
        for f in files { out.append(try await upload(f)) }
        return out
    }

    /// Forgets files the user took out of a message.
    public func discard(_ files: [DraftFile]) {
        for f in files {
            uploads[f.id]?.cancel()
            refs[f.id] = nil
            try? FileManager.default.removeItem(at: url(of: f))
        }
    }

    // MARK: Messages

    /// The waiting messages of a thread, in the order they were written.
    public func messages(thread threadId: String) -> [OutgoingMessage] { messages.filter { $0.threadId == threadId } }

    /// Puts a message on its way.
    @discardableResult
    public func send(_ draft: MessageDraft, thread: ThreadStore, deliver: BusyDelivery = .queue) -> OutgoingMessage {
        var draft = draft
        draft.text = draft.text.trimmingCharacters(in: .whitespacesAndNewlines)
        // One quoted part with nothing said about it is a plain reply, which
        // every server and app understands.
        if draft.replyTo == nil, draft.quotes.count == 1, let q = draft.quotes.first?.quote, !q.hasComment, let reply = q.reply {
            draft.replyTo = reply
            draft.quotes = []
        }
        let m = OutgoingMessage(id: UUID().uuidString, threadId: thread.threadId, ownerId: thread.botId, createdAt: nextDate(), draft: draft,
                                deliver: deliver.rawValue, send: LocalSend(uploaded(draft) ? .sending : .uploading))
        messages.append(m)
        save(m)
        // The try starts before the row is drawn, so that a message to a
        // free bot never shows in the queue first.
        prepare(m)
        store?.threadIfOpen(m.threadId)?.outboxChanged()
        run(m.threadId)
        return m
    }

    /// Takes over what the share sheet could not send, so that it waits in the
    /// chat like every other message. False when it cannot be done now: the
    /// share sheet sends it at this moment, or the disk is full.
    public func adopt(_ item: ShareItem, from share: ShareOutbox, owner: String, thread threadId: String) -> Bool {
        guard let claim = share.claim(item.id) else { return false }
        defer { claim.release() }
        // The share sheet may have changed it since the list was read.
        guard let item = share.item(item.id) else { return false }
        if !messages.contains(where: { $0.id == item.id }) {
            let files = item.files.map { DraftFile(id: $0.id, name: $0.name, mimeType: $0.mimeType, size: $0.size, ref: $0.ref) }
            do {
                try FileManager.default.createDirectory(at: filesDirectory, withIntermediateDirectories: true)
                // Copies first (the disk shares the bytes): a stop halfway must
                // leave the shared item whole.
                for f in item.files {
                    let to = filesDirectory.appendingPathComponent(f.id)
                    try? FileManager.default.removeItem(at: to)
                    try FileManager.default.copyItem(at: share.url(of: f, in: item.id), to: to)
                }
                let m = OutgoingMessage(id: item.id, threadId: threadId, ownerId: owner, createdAt: nextDate(), draft: MessageDraft(text: item.text, files: files),
                                        deliver: BusyDelivery.queue.rawValue, send: LocalSend(.waiting))
                try AcornJSON.encoder.encode(m).write(to: messageURL(m), options: .atomic)
                messages.append(m)
            } catch {
                for f in item.files { try? FileManager.default.removeItem(at: filesDirectory.appendingPathComponent(f.id)) }
                return false
            }
        }
        share.remove(item.id)
        store?.threadIfOpen(threadId)?.outboxChanged()
        run(threadId)
        return true
    }

    /// Sends what waits and comes back when that is done or cannot go on.
    /// For the moments iOS gives an app in the background.
    public func flush() async {
        wake()
        for r in Array(runners.values) { await r.value }
        if let t = taskRunner { await t.value }
    }

    /// Starts a background task, persisting it on disk first so quitting while
    /// attachments upload does not lose it. Returns nil when queued for retry.
    @discardableResult
    public func startTask(botId: String, threadId: String, prompt: String, title: String?, mentions: [Mention], files: [DraftFile]) async throws -> BotTask? {
        let pending = OutgoingTask(id: UUID().uuidString, botId: botId, threadId: threadId, prompt: prompt, title: title, mentions: mentions, files: files, createdAt: nextDate())
        tasks.append(pending)
        saveTask(pending)
        activeTasks.insert(pending.id)
        defer { activeTasks.remove(pending.id) }
        do {
            let started = try await deliverTask(pending)
            dropTask(pending, discardFiles: true)
            return started
        } catch is CancellationError {
            return nil
        } catch {
            let e = AcornError.from(error)
            if e.canWait {
                scheduleRetry()
                return nil
            }
            dropTask(pending, discardFiles: false)
            throw error
        }
    }

    /// Tries a refused message again.
    public func resend(_ id: String) {
        guard let i = messages.firstIndex(where: { $0.id == id }) else { return }
        // It goes after what is waiting already: the user sends it now.
        var m = messages.remove(at: i)
        m.createdAt = nextDate()
        m.send = LocalSend(uploaded(m.draft) ? .sending : .uploading)
        messages.append(m)
        save(m)
        prepare(m)
        store?.threadIfOpen(m.threadId)?.outboxChanged()
        run(m.threadId)
    }

    /// Takes a message back, to change it or to throw it away. Nil when it
    /// is being sent at this moment or already gone.
    public func take(_ id: String) -> MessageDraft? {
        guard let i = messages.firstIndex(where: { $0.id == id }), !posting.contains(id) else { return nil }
        var m = messages.remove(at: i)
        for j in m.draft.files.indices { m.draft.files[j].ref = ref(of: m.draft.files[j]) }
        try? FileManager.default.removeItem(at: messageURL(m))
        store?.threadIfOpen(m.threadId)?.outboxChanged()
        return m.draft
    }

    /// Throws a message away.
    public func delete(_ id: String) {
        if let draft = take(id) { discard(draft.files) }
    }

    /// The server has these messages: a try whose answer was lost got through.
    func confirm(_ clientIds: Set<String>) {
        for m in messages where clientIds.contains(m.id) { drop(m) }
    }

    /// Sends what waits: the connection is back, or the app came to the front.
    public func wake() {
        retry?.cancel()
        retry = nil
        attempt = 0
        for id in Set(messages.filter { $0.send.stage != .failed }.map(\.threadId)) { run(id) }
        runTasks()
    }

    func stop() {
        stopped = true
        retry?.cancel()
        for t in runners.values { t.cancel() }
        runners = [:]
        taskRunner?.cancel()
        taskRunner = nil
    }

    // MARK: Sending

    /// Later than every waiting message. The files keep milliseconds only, and
    /// after a restart this time alone says the order.
    private func nextDate() -> Date {
        max(Date(), (messages.map(\.createdAt).max() ?? .distantPast).addingTimeInterval(0.002))
    }

    private func uploaded(_ draft: MessageDraft) -> Bool { draft.files.allSatisfy { ref(of: $0) != nil } }

    private func prepare(_ m: OutgoingMessage) {
        if m.send.stage == .sending { store?.threadIfOpen(m.threadId)?.willSend(m.id, deliver: m.delivery) }
    }

    private func run(_ threadId: String) {
        guard !stopped, runners[threadId] == nil else { return }
        runners[threadId] = Task { [weak self] in
            await self?.drain(threadId)
            self?.runners[threadId] = nil
        }
    }

    private func drain(_ threadId: String) async {
        while !Task.isCancelled, let m = messages.first(where: { $0.threadId == threadId && $0.send.stage != .failed }) {
            do {
                try await deliver(m)
                attempt = 0
            } catch {
                let e = AcornError.from(error)
                guard !Task.isCancelled, messages.contains(where: { $0.id == m.id }) else { continue }
                if e.canWait {
                    // The messages after it wait too, so the order stays.
                    for w in messages where w.threadId == threadId && w.send.stage != .failed { set(w.id, LocalSend(.waiting)) }
                    store?.threadIfOpen(threadId)?.outboxChanged()
                    scheduleRetry()
                    return
                }
                store?.threadIfOpen(threadId)?.notSent(m.id)
                set(m.id, LocalSend(.failed, error: e))
                store?.threadIfOpen(threadId)?.outboxChanged()
            }
        }
    }

    private func deliver(_ m: OutgoingMessage) async throws {
        guard let store else { throw CancellationError() }
        // Ask first whether the server is there: a message that is only
        // tried can still be changed or deleted.
        if m.send.stage == .waiting { _ = try await store.api.info() }
        guard messages.contains(where: { $0.id == m.id }) else { return }
        var refs: [AttachmentRef] = []
        if !uploaded(m.draft) {
            if m.send.stage != .waiting { update(m.id, LocalSend(.uploading)) }
            for f in m.draft.files { refs.append(try await upload(f)) }
            guard messages.contains(where: { $0.id == m.id }) else { return } // taken back meanwhile
        } else {
            refs = m.draft.files.compactMap { ref(of: $0) }
        }
        store.threadIfOpen(m.threadId)?.willSend(m.id, deliver: m.delivery)
        // A message that waits keeps saying so until the server answers:
        // each try would else flicker through "Sending…".
        if m.send.stage != .waiting { update(m.id, LocalSend(.sending)) }
        let d = m.draft
        let mentions = d.mentions.filter { $0.kind != .unknown } // the server refuses a kind it does not know
        let how = store.isBusy(ownerId: m.ownerId) && m.delivery != .queue ? m.deliver : nil
        posting.insert(m.id)
        defer { posting.remove(m.id) }
        let body = SendMessageRequest(
            text: d.text, attachments: refs.isEmpty ? nil : refs, clientId: m.id, mentions: mentions.isEmpty ? nil : mentions,
            replyTo: d.replyTo.map { ReplyTarget($0) }, quotes: d.quotes.isEmpty ? nil : d.quotes.map { QuoteInput($0.quote) }, deliver: how)
        if let draft = SideChat(draftThread: m.threadId) {
            // The first question on the side opens the thread it goes into.
            let answer = try await store.api.askSide(bot: draft.botId, body)
            messages.removeAll { $0.id == m.id }
            store.sideOpened(answer)
            drop(m)
            return
        }
        let item = try await store.api.sendMessage(thread: m.threadId, body)
        messages.removeAll { $0.id == m.id }
        store.threadIfOpen(m.threadId)?.sent(item, clientId: m.id, steer: how == BusyDelivery.steer.rawValue)
        drop(m)
    }

    /// The messages of a thread that ends go on in another one.
    func move(from threadId: String, to next: ThreadStore) {
        let moved = messages.indices.filter { messages[$0].threadId == threadId }
        defer { store?.threadIfOpen(threadId)?.outboxChanged() }
        guard !moved.isEmpty else { return }
        for i in moved {
            messages[i].threadId = next.threadId
            messages[i].ownerId = next.botId
            save(messages[i])
        }
        next.outboxChanged()
        run(next.threadId)
    }

    private func drop(_ m: OutgoingMessage) {
        messages.removeAll { $0.id == m.id }
        try? FileManager.default.removeItem(at: messageURL(m))
        discard(m.draft.files)
    }

    private func update(_ id: String, _ send: LocalSend) {
        guard let m = messages.first(where: { $0.id == id }), m.send != send else { return }
        set(id, send)
        store?.threadIfOpen(m.threadId)?.outboxChanged()
    }

    private func set(_ id: String, _ send: LocalSend) {
        guard let i = messages.firstIndex(where: { $0.id == id }), messages[i].send != send else { return }
        messages[i].send = send
        save(messages[i])
    }

    /// Tries again after a while even when no event says the server is back.
    private func scheduleRetry() {
        guard retry == nil else { return }
        let delay = backoff.delay(attempt: attempt)
        attempt += 1
        retry = Task { [weak self] in
            try? await Task.sleep(for: .seconds(delay))
            guard let self, !Task.isCancelled else { return }
            self.retry = nil
            for id in Set(self.messages.filter { $0.send.stage != .failed }.map(\.threadId)) { self.run(id) }
            self.runTasks()
        }
    }

    private func runTasks() {
        guard !stopped, taskRunner == nil, tasks.contains(where: { !activeTasks.contains($0.id) }) else { return }
        taskRunner = Task { [weak self] in
            await self?.drainTasks()
            self?.taskRunner = nil
        }
    }

    private func drainTasks() async {
        while !Task.isCancelled, let t = tasks.first(where: { !activeTasks.contains($0.id) }) {
            activeTasks.insert(t.id)
            defer { activeTasks.remove(t.id) }
            do {
                _ = try await deliverTask(t)
                attempt = 0
                dropTask(t, discardFiles: true)
            } catch is CancellationError {
                return
            } catch {
                let e = AcornError.from(error)
                if e.canWait {
                    scheduleRetry()
                    return
                }
                dropTask(t, discardFiles: false)
                store?.returnDraft(MessageDraft(text: t.prompt, mentions: t.mentions, files: t.files), thread: t.threadId)
                store?.lastError = e
            }
        }
    }

    private func deliverTask(_ t: OutgoingTask) async throws -> BotTask {
        guard let store else { throw CancellationError() }
        let refs = try await uploadAll(t.files)
        return try await store.startTask(TaskInput(botId: t.botId, prompt: t.prompt, title: t.title, attachments: refs, mentions: t.mentions))
    }

    private func dropTask(_ t: OutgoingTask, discardFiles: Bool) {
        tasks.removeAll { $0.id == t.id }
        try? FileManager.default.removeItem(at: taskURL(t))
        if discardFiles { discard(t.files) }
    }

    // MARK: Disk

    private var tasksDirectory: URL { directory.appendingPathComponent("tasks") }
    private func taskURL(_ t: OutgoingTask) -> URL { tasksDirectory.appendingPathComponent(t.id + ".json") }

    private func saveTask(_ t: OutgoingTask) {
        guard let data = try? AcornJSON.encoder.encode(t) else { return }
        try? FileManager.default.createDirectory(at: tasksDirectory, withIntermediateDirectories: true)
        try? data.write(to: taskURL(t), options: .atomic)
    }

    private func messageURL(_ m: OutgoingMessage) -> URL { directory.appendingPathComponent(m.id + ".json") }

    private func save(_ m: OutgoingMessage) {
        guard let data = try? AcornJSON.encoder.encode(m) else { return }
        try? FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        try? data.write(to: messageURL(m), options: .atomic)
    }

    private func load() {
        let files = (try? FileManager.default.contentsOfDirectory(at: directory, includingPropertiesForKeys: nil)) ?? []
        messages = files.filter { $0.pathExtension == "json" && $0.lastPathComponent != "stash.json" }
            .compactMap { try? AcornJSON.decoder.decode(OutgoingMessage.self, from: Data(contentsOf: $0)) }
            .sorted { $0.createdAt < $1.createdAt }
        // What was on its way when the app quit goes out again.
        for i in messages.indices where messages[i].send.stage != .failed { messages[i].send = LocalSend(.waiting) }
        let taskFiles = (try? FileManager.default.contentsOfDirectory(at: tasksDirectory, includingPropertiesForKeys: nil)) ?? []
        tasks = taskFiles.filter { $0.pathExtension == "json" }
            .compactMap { try? AcornJSON.decoder.decode(OutgoingTask.self, from: Data(contentsOf: $0)) }
            .sorted { $0.createdAt < $1.createdAt }
    }

    /// Deletes the bytes of files no message and no draft holds
    /// (attached and never sent before the app quit).
    func removeLeftovers(keep drafts: [MessageDraft]) {
        let used = Set((messages.map(\.draft) + drafts).flatMap(\.files).map(\.id) + tasks.flatMap(\.files).map(\.id))
        for name in (try? FileManager.default.contentsOfDirectory(atPath: filesDirectory.path)) ?? [] where !used.contains(name) {
            try? FileManager.default.removeItem(at: filesDirectory.appendingPathComponent(name))
        }
    }
}

extension AcornError {
    /// The message can go out later without the user: the server is away,
    /// starting or overloaded.
    public var canWait: Bool { isConnectivity && code != "network_bad_url" || [502, 503, 504].contains(status ?? 0) }
}
