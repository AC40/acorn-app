import Foundation
import Observation

public struct LocalSend: Codable, Hashable, Sendable {
    public enum Stage: String, Codable, Sendable {
        case uploading
        case sending
        case waiting
        case failed
    }
    public var stage: Stage
    public var message: String?
    public var hint: String?
    public var unconfirmed: Bool?
    public init(_ stage: Stage, error: AcornError? = nil, unconfirmed: Bool = false) {
        self.stage = stage
        self.unconfirmed = unconfirmed ? true : nil
        message = error?.message
        hint = error?.hint
    }
}

public struct OutgoingMessage: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var threadId: String
    public var ownerId: String
    public var createdAt: Date
    public var draft: MessageDraft
    public var deliver: String?
    public var send: LocalSend

    var steers: Bool { deliver == "steer" }
}

@MainActor
@Observable
public final class Outbox {
    public nonisolated static let folderName = "Outbox"

    public private(set) var messages: [OutgoingMessage] = []

    @ObservationIgnored private weak var store: AcornStore?
    @ObservationIgnored let directory: URL
    @ObservationIgnored let temporaryFolder: URL?
    @ObservationIgnored private var runners: [String: Task<Void, Never>] = [:]
    @ObservationIgnored private var uploads: [String: Task<AttachmentRef, any Error>] = [:]
    @ObservationIgnored private var refs: [String: AttachmentRef] = [:]
    @ObservationIgnored private var retry: Task<Void, Never>?
    @ObservationIgnored private var attempt = 0
    @ObservationIgnored private var stopped = false
    @ObservationIgnored private var posting: Set<String> = []
    @ObservationIgnored private var mayHaveArrived: Set<String> = []
    @ObservationIgnored var backoff: Backoff = {
        var b = Backoff()
        b.base = 2
        return b
    }()

    init(store: AcornStore, directory: URL?) {
        self.store = store
        let own = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        temporaryFolder = directory == nil ? own : nil
        self.directory = directory ?? own.appendingPathComponent(Self.folderName)
        load()
    }

    private var filesDirectory: URL { directory.appendingPathComponent("files") }

    var bodiesDirectory: URL { directory.appendingPathComponent("bodies") }

    public func url(of file: DraftFile) -> URL { filesDirectory.appendingPathComponent(file.id) }

    public func data(of file: DraftFile) -> Data? { try? Data(contentsOf: url(of: file)) }

    public func add(name: String, mimeType: String, data: Data, pasted: Bool = false) throws -> DraftFile {
        let file = DraftFile(name: name, mimeType: mimeType, size: data.count, pasted: pasted ? true : nil)
        try FileManager.default.createDirectory(at: filesDirectory, withIntermediateDirectories: true)
        try data.write(to: url(of: file), options: .atomic)
        return file
    }

    public func ref(of file: DraftFile) -> AttachmentRef? { file.ref ?? refs[file.id] }

    @discardableResult
    public func upload(_ file: DraftFile) async throws -> AttachmentRef {
        if let ref = ref(of: file) { return ref }
        if let running = uploads[file.id] { return try await running.value }
        guard let api = store?.api else { throw CancellationError() }
        let url = url(of: file), bodies = bodiesDirectory
        let task = Task {
            if file.size > Self.streamsAbove, FileManager.default.fileExists(atPath: url.path) {
                try FileManager.default.createDirectory(at: bodies, withIntermediateDirectories: true)
                return try await api.upload(file: url, name: file.name, mimeType: file.mimeType, scratch: bodies)
            }
            guard let data = try? Data(contentsOf: url) else {
                throw AcornError(code: "file_gone", message: String(localized: "“\(file.name)” is no longer on this device."), hint: String(localized: "Edit the message and attach the file again."))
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

    public func discard(_ files: [DraftFile]) {
        for f in files {
            uploads[f.id]?.cancel()
            refs[f.id] = nil
            try? FileManager.default.removeItem(at: url(of: f))
        }
    }

    public func messages(thread threadId: String) -> [OutgoingMessage] { messages.filter { $0.threadId == threadId } }

    func send(_ draft: MessageDraft, thread: ThreadStore, steer: Bool) throws -> OutgoingMessage {
        var draft = draft
        draft.text = draft.text.trimmingCharacters(in: .whitespacesAndNewlines)
        if draft.replyTo == nil, draft.quotes.count == 1, let q = draft.quotes.first?.quote, !q.hasComment, let reply = q.reply {
            draft.replyTo = reply
            draft.quotes = []
        }
        let m = OutgoingMessage(id: UUID().uuidString, threadId: thread.threadId, ownerId: thread.botId, createdAt: nextDate(), draft: draft,
                                deliver: steer ? "steer" : nil, send: LocalSend(uploaded(draft) ? .sending : .uploading))
        try write(m)
        messages.append(m)
        prepare(m)
        store?.threadIfOpen(m.threadId)?.outboxChanged()
        run(m.threadId)
        return m
    }

    public func adopt(_ id: String, from share: ShareOutbox, owner: String, thread threadId: String) -> Bool {
        guard let claim = share.claim(id) else { return false }
        defer { claim.release() }
        guard let item = share.item(id) else { return false }
        if !messages.contains(where: { $0.id == item.id }) {
            let files = item.files.map { DraftFile(id: $0.id, name: $0.name, mimeType: $0.mimeType, size: $0.size, ref: $0.ref) }
            do {
                try FileManager.default.createDirectory(at: filesDirectory, withIntermediateDirectories: true)
                for f in item.files {
                    let to = filesDirectory.appendingPathComponent(f.id)
                    try? FileManager.default.removeItem(at: to)
                    try FileManager.default.copyItem(at: share.url(of: f, in: item.id), to: to)
                }
                let m = OutgoingMessage(id: item.id, threadId: threadId, ownerId: owner, createdAt: nextDate(), draft: MessageDraft(text: item.text, files: files),
                                        send: LocalSend(.waiting))
                try write(m)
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

    public func flush() async {
        wake()
        for r in Array(runners.values) { await r.value }
    }

    public func resend(_ id: String) {
        guard let i = messages.firstIndex(where: { $0.id == id }) else { return }
        var m = messages.remove(at: i)
        m.createdAt = nextDate()
        m.send = LocalSend(uploaded(m.draft) ? .sending : .uploading)
        messages.append(m)
        save(m)
        prepare(m)
        store?.threadIfOpen(m.threadId)?.outboxChanged()
        run(m.threadId)
    }

    public func take(_ id: String) -> MessageDraft? {
        guard let i = messages.firstIndex(where: { $0.id == id }), !posting.contains(id) else { return nil }
        var m = messages.remove(at: i)
        for j in m.draft.files.indices { m.draft.files[j].ref = ref(of: m.draft.files[j]) }
        try? FileManager.default.removeItem(at: messageURL(m))
        store?.threadIfOpen(m.threadId)?.outboxChanged()
        return m.draft
    }

    public func delete(_ id: String) {
        if let draft = take(id) { discard(draft.files) }
    }

    func confirm(_ clientIds: Set<String>) {
        for m in messages where clientIds.contains(m.id) { drop(m) }
    }

    public func wake() {
        retry?.cancel()
        retry = nil
        attempt = 0
        for id in Set(messages.filter { $0.send.stage != .failed }.map(\.threadId)) { run(id) }
    }

    func stop() {
        stopped = true
        retry?.cancel()
        for t in runners.values { t.cancel() }
        runners = [:]
        for t in uploads.values { t.cancel() }
    }

    private static let stepThatSurvivesTheFile: TimeInterval = 0.002

    private func nextDate() -> Date {
        max(Date(), (messages.map(\.createdAt).max() ?? .distantPast).addingTimeInterval(Self.stepThatSurvivesTheFile))
    }

    private func uploaded(_ draft: MessageDraft) -> Bool { draft.files.allSatisfy { ref(of: $0) != nil } }

    private func prepare(_ m: OutgoingMessage) {
        if m.send.stage == .sending { store?.threadIfOpen(m.threadId)?.willSend(m.id, steer: m.steers) }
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
                    for w in messages where w.threadId == threadId && w.send.stage != .failed { set(w.id, LocalSend(.waiting, unconfirmed: mayHaveArrived.contains(w.id))) }
                    store?.threadIfOpen(threadId)?.outboxChanged()
                    scheduleRetry()
                    return
                }
                store?.threadIfOpen(threadId)?.notSent(m.id)
                set(m.id, LocalSend(.failed, error: e, unconfirmed: mayHaveArrived.contains(m.id)))
                store?.threadIfOpen(threadId)?.outboxChanged()
            }
        }
    }

    private func deliver(_ m: OutgoingMessage) async throws {
        guard let store else { throw CancellationError() }
        if m.send.stage == .waiting { _ = try await store.api.info() }
        guard messages.contains(where: { $0.id == m.id }) else { return }
        var refs: [AttachmentRef] = []
        if !uploaded(m.draft) {
            if m.send.stage != .waiting { update(m.id, LocalSend(.uploading)) }
            for f in m.draft.files { refs.append(try await upload(f)) }
            guard messages.contains(where: { $0.id == m.id }) else { return }
        } else {
            refs = m.draft.files.compactMap { ref(of: $0) }
        }
        store.threadIfOpen(m.threadId)?.willSend(m.id, steer: m.steers)
        if m.send.stage != .waiting { update(m.id, LocalSend(.sending)) }
        let d = m.draft
        let mentions = d.mentions.filter { $0.kind != .unknown }
        let steer = m.steers && store.isBusy(ownerId: m.ownerId)
        posting.insert(m.id)
        defer { posting.remove(m.id) }
        let body = SendMessageRequest(
            text: d.text, attachments: refs.isEmpty ? nil : refs, clientId: m.id, mentions: mentions.isEmpty ? nil : mentions,
            replyTo: d.replyTo.map { ReplyTarget($0) }, quotes: d.quotes.isEmpty ? nil : d.quotes.map { QuoteInput($0.quote) }, deliver: steer ? "steer" : nil,
            pageId: d.writtenByPage)
        if let draft = SideChat(draftThread: m.threadId) {
            let answer = try await noting(m.id) { try await store.api.askSide(bot: draft.botId, body) }
            messages.removeAll { $0.id == m.id }
            store.sideOpened(answer)
            drop(m)
            return
        }
        let item = try await noting(m.id) { try await store.api.sendMessage(thread: m.threadId, body) }
        messages.removeAll { $0.id == m.id }
        store.threadIfOpen(m.threadId)?.sent(item, clientId: m.id, steer: steer)
        drop(m)
    }

    private func noting<T>(_ id: String, _ post: () async throws -> T) async throws -> T {
        do { return try await post() } catch {
            let e = AcornError.from(error)
            if e.leavesOpenWhetherItArrived { mayHaveArrived.insert(id) } else if e.provesItDidNotArrive { mayHaveArrived.remove(id) }
            throw error
        }
    }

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
        mayHaveArrived.remove(m.id)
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

    private func scheduleRetry() {
        guard retry == nil else { return }
        let delay = backoff.delay(attempt: attempt)
        attempt += 1
        retry = Task { [weak self] in
            try? await Task.sleep(for: .seconds(delay))
            guard let self, !Task.isCancelled else { return }
            self.retry = nil
            for id in Set(self.messages.filter { $0.send.stage != .failed }.map(\.threadId)) { self.run(id) }
        }
    }

    private func messageURL(_ m: OutgoingMessage) -> URL { directory.appendingPathComponent(m.id + ".json") }

    private func write(_ m: OutgoingMessage) throws {
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true)
        try AcornJSON.encoder.encode(m).write(to: messageURL(m), options: .atomic)
    }

    private func save(_ m: OutgoingMessage) { if !stopped { try? write(m) } }

    private func load() {
        let files = (try? FileManager.default.contentsOfDirectory(at: directory, includingPropertiesForKeys: nil)) ?? []
        messages = files.filter { $0.pathExtension == "json" }
            .compactMap { try? AcornJSON.decoder.decode(OutgoingMessage.self, from: Data(contentsOf: $0)) }
            .sorted { $0.createdAt < $1.createdAt }
        mayHaveArrived = Set(messages.filter { $0.send.unconfirmed == true }.map(\.id))
        for list in Dictionary(grouping: messages, by: \.threadId).values {
            if let wasOnItsWay = list.first(where: { $0.send.stage == .sending }) { mayHaveArrived.insert(wasOnItsWay.id) }
        }
        for i in messages.indices where messages[i].send.stage != .failed {
            messages[i].send = LocalSend(.waiting, unconfirmed: mayHaveArrived.contains(messages[i].id))
        }
    }

    func removeLeftovers(keep drafts: [MessageDraft]) {
        if uploads.isEmpty { try? FileManager.default.removeItem(at: bodiesDirectory) }
        let used = Set((messages.map(\.draft) + drafts).flatMap(\.files).map(\.id))
        for name in (try? FileManager.default.contentsOfDirectory(atPath: filesDirectory.path)) ?? [] where !used.contains(name) {
            try? FileManager.default.removeItem(at: filesDirectory.appendingPathComponent(name))
        }
    }
}
