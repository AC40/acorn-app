import Foundation
import Observation

@MainActor
@Observable
public final class ThreadStore {
    public let threadId: String
    public let botId: String

    public private(set) var items: [Item] = []
    public private(set) var hasMoreBefore = true
    public private(set) var isLoadingInitial = false
    public private(set) var loaded = false
    public private(set) var loadError: AcornError?
    public private(set) var revision = 0
    @ObservationIgnored private var savedAt = -1
    @ObservationIgnored public var draft: MessageDraft {
        get { store?.openDrafts[threadId] ?? MessageDraft() }
        set { store?.openDrafts[threadId] = newValue }
    }

    @ObservationIgnored public var queuedEdit: (item: Item, draft: MessageDraft)?

    @ObservationIgnored private weak var store: AcornStore?
    @ObservationIgnored private let api: APIClient
    @ObservationIgnored private var older: Task<Void, any Error>?
    @ObservationIgnored private var initial: Task<Void, Never>?
    @ObservationIgnored private var nextTry: Task<Void, Never>?
    @ObservationIgnored private var failedLoads = 0
    static let tries = Backoff(base: 2, cap: 30)
    @ObservationIgnored private var catchingUp: Task<Void, Never>?
    @ObservationIgnored private var catchUps = 0
    @ObservationIgnored private var index: [String: Int] = [:]
    @ObservationIgnored private var readTask: Task<Void, Never>?
    @ObservationIgnored private var sentRead = 0
    @ObservationIgnored private var pendingRead = 0
    public private(set) var seenSeq: Int?
    public private(set) var newAfter: Int?
    public private(set) var keepsUnread = false

    @ObservationIgnored private let opensSideOf: String?

    init(threadId: String, botId: String, store: AcornStore, opensSideOf: String? = nil) {
        self.threadId = threadId
        self.botId = botId
        self.store = store
        self.api = store.api
        self.opensSideOf = opensSideOf
        if opensSideOf != nil {
            loaded = true
            hasMoreBefore = false
        }
    }

    public var queued: [Item] {
        let waiting = items.filter { $0.kind == .userMessage && $0.status == .queued }
        guard let order = (store?.bot(botId)?.status ?? store?.side(ownerId: botId)?.status)?.queue, !order.isEmpty else { return waiting }
        let pos = Dictionary(order.enumerated().map { ($1, $0) }, uniquingKeysWith: { a, _ in a })
        return waiting.enumerated().sorted { a, b in
            switch (pos[a.element.id], pos[b.element.id]) {
            case let (x?, y?): return x < y
            case (.some, nil): return true
            case (nil, .some): return false
            default: return a.offset < b.offset
            }
        }.map(\.element)
    }

    public var lastSeq: Int { items.last(where: { !$0.isLocal })?.seq ?? 0 }
    public var firstSeq: Int? { items.first?.seq }

    public var pendingApprovals: [ApprovalRequest] {
        items.compactMap { if case .approval(let a) = $0.payload, a.state == .pending { return a } else { return nil } }
    }

    public func item(_ id: String) -> Item? { index[id].map { items[$0] } }

    public func loadInitial(force: Bool = false) async {
        if let initial { return await initial.value }
        guard force || !loaded else { return }
        nextTry?.cancel()
        nextTry = nil
        let load = Task { await loadFirstPage() }
        initial = load
        await load.value
    }

    private func loadFirstPage() async {
        isLoadingInitial = true
        defer { (isLoadingInitial, initial) = (false, nil) }
        let before = Set(items.map(\.id))
        do {
            let page = try await api.items(thread: threadId, limit: 60)
            let kept = items.filter { $0.isLocal || !before.contains($0.id) }
            setItems(page.items + kept)
            confirmSent(page.items)
            hasMoreBefore = page.hasMore
            loaded = true
            loadError = nil
            failedLoads = 0
            saveCacheNow()
        } catch {
            let error = AcornError.from(error)
            loadError = error
            if !loaded, error.canWait { tryAgainLater() }
        }
    }

    private func tryAgainLater() {
        let wait = Self.tries.delay(attempt: failedLoads)
        failedLoads += 1
        nextTry = Task { [weak self] in
            try? await Task.sleep(for: .seconds(wait))
            guard !Task.isCancelled, let self, store?.streamState == .connected else { return }
            nextTry = nil
            await loadInitial()
        }
    }

    func stop() {
        nextTry?.cancel()
        saveCacheSoon()
    }

    func forgetForRestore() {
        guard opensSideOf == nil else { return }
        stopReading()
        sentRead = 0
        seenSeq = nil
        newAfter = nil
        keepsUnread = false
        setItems(items.filter { $0.isLocal })
        hasMoreBefore = true
        guard loaded else { return }
        loaded = false
        Task { await loadInitial(force: true) }
    }

    public func loadOlder(limit: Int = 50) async throws {
        if let older { return try await older.value }
        guard loaded, hasMoreBefore, let first = firstSeq else { return }
        let task = Task {
            defer { older = nil }
            let page = try await api.items(thread: threadId, before: first, limit: limit)
            setItems(page.items + items)
            hasMoreBefore = page.hasMore
        }
        older = task
        try await task.value
    }

    public func catchUp() async { await startCatchUp().value }

    private func startCatchUp() -> Task<Void, Never> {
        let before = catchingUp
        catchUps += 1
        let task = Task {
            await before?.value
            await readMissed()
            catchUps -= 1
            if catchUps == 0 { catchingUp = nil }
        }
        catchingUp = task
        return task
    }

    private func readMissed() async {
        if !loaded, opensSideOf == nil {
            await initial?.value
            if !loaded, loadError != nil { return await loadInitial() }
        }
        guard loaded, opensSideOf == nil else { return }
        var after = lastSeq
        for _ in 0..<20 {
            guard let page = try? await api.items(thread: threadId, after: after, limit: 100) else { return }
            for item in page.items { upsert(item) }
            guard page.hasMore, let last = page.items.last?.seq, last > after else { break }
            after = last
        }
        guard let page = try? await api.items(thread: threadId, limit: 60) else { return }
        for item in page.items { if let i = index[item.id], items[i] != item { upsert(item) } }
        confirmSent(page.items)
    }

    func apply(_ event: ServerEvent) {
        switch event {
        case .itemCreated(let item), .itemUpdated(let item):
            upsert(item)
        case .itemDelta(let delta):
            guard let i = index[delta.itemId] else {
                if catchUps == 0 { _ = startCatchUp() }
                return
            }
            var item = items[i]
            item.text = (item.text ?? "") + delta.textDelta
            if item.status == .queued { item.status = .streaming }
            items[i] = item
            revision += 1
        case .approvalRequested(let a), .approvalResolved(let a):
            if let itemId = a.itemId, let i = index[itemId], case .approval = items[i].payload {
                var item = items[i]
                if let data = try? JSONValue(encoding: a) { item.data = data }
                items[i] = item
                revision += 1
            }
        default:
            break
        }
    }

    private var startsNow: Set<String> = []

    private func shown(_ item: Item) -> Item {
        guard let cid = item.clientId, startsNow.contains(cid) else { return item }
        guard item.status == .queued else {
            startsNow.remove(cid)
            return item
        }
        var item = item
        item.status = .done
        return item
    }

    func upsert(_ item: Item) {
        let item = shown(item)
        if let cid = item.clientId, let i = index[Item.localId(cid)] {
            items[i] = item
            rebuildIndex()
            revision += 1
            confirmSent([item])
            return
        }
        if let i = index[item.id] {
            if items[i].seq != item.seq, !item.isLocal {
                var list = items
                list[i] = item
                setItems(list)
                return
            }
            items[i] = item
        } else if let last = items.last(where: { !$0.isLocal }), item.seq > last.seq || items.isEmpty {
            let insertAt = items.firstIndex(where: { $0.isLocal }) ?? items.count
            items.insert(item, at: insertAt)
            rebuildIndex()
        } else {
            setItems(items + [item])
            return
        }
        revision += 1
    }

    private func setItems(_ list: [Item]) {
        var seen = Set<String>()
        var unique: [Item] = []
        for item in list.reversed() where seen.insert(item.id).inserted { unique.append(item) }
        let server = unique.filter { !$0.isLocal }.sorted { $0.seq < $1.seq }
        let locals = unique.filter { $0.isLocal }.sorted { $0.createdAt < $1.createdAt }
        items = server + locals
        rebuildIndex()
        revision += 1
    }

    private func rebuildIndex() {
        index = Dictionary(uniqueKeysWithValues: items.enumerated().map { ($1.id, $0) })
    }

    private var fromOutbox: Set<String> = []

    private func startsAtOnce(steer: Bool) -> Bool {
        guard store?.isBusy(ownerId: botId) == true else { return true }
        if store?.task(botId)?.state == .running { return true }
        guard let status = store?.bot(botId)?.status else { return false }
        return steer ? status.canSteer : status.free
    }

    @discardableResult
    public func post(_ draft: MessageDraft, steer: Bool = false) throws -> OutgoingMessage {
        guard let store else { throw CancellationError() }
        return try store.outbox.send(draft, thread: self, steer: steer)
    }

    func willSend(_ clientId: String, steer: Bool) {
        keepsUnread = false
        if startsAtOnce(steer: steer) { startsNow.insert(clientId) } else { startsNow.remove(clientId) }
    }

    func notSent(_ clientId: String) { startsNow.remove(clientId) }

    func sent(_ item: Item, clientId: String, steer: Bool) {
        if steer, item.status == .queued { startsNow.remove(clientId) }
        if let i = index[item.id], items[i].updatedAt > item.updatedAt { return }
        fromOutbox.remove(clientId)
        setItems(items.filter { $0.id != Item.localId(clientId) } + [shown(item)])
    }

    func outboxChanged() {
        guard let outbox = store?.outbox else { return }
        let waiting = outbox.messages(thread: threadId)
        guard !waiting.isEmpty || !fromOutbox.isEmpty else { return }
        let known = Set(items.filter { !$0.isLocal }.compactMap(\.clientId))
        let locals = waiting.filter { !known.contains($0.id) }.enumerated().map { localItem($1, offset: $0, outbox: outbox) }
        let kept = items.filter { item in
            guard item.isLocal, let cid = item.clientId else { return true }
            return !fromOutbox.contains(cid)
        }
        fromOutbox = Set(waiting.map(\.id))
        setItems(kept + locals)
    }

    private func localItem(_ m: OutgoingMessage, offset: Int, outbox: Outbox) -> Item {
        let refs = m.draft.files.map { f in
            AttachmentRef(id: f.id, name: f.name, mimeType: f.mimeType, size: f.size, url: outbox.url(of: f).absoluteString)
        }
        let data = UserMessageData(attachments: refs, mentions: m.draft.mentions, clientId: m.id, replyTo: m.draft.replyTo,
                                   quotes: m.draft.quotes.map(\.quote), local: m.send)
        let queued = m.send.stage == .sending && !startsNow.contains(m.id)
        return Item(id: Item.localId(m.id), threadId: threadId, seq: lastSeq + 1 + offset, kind: .userMessage, author: Author(type: .user, name: "You"),
                    createdAt: m.createdAt, status: queued ? .queued : .done, text: m.draft.text, data: try? JSONValue(encoding: data))
    }

    private func confirmSent(_ list: [Item]) {
        guard let outbox = store?.outbox, !outbox.messages.isEmpty else { return }
        let ids = Set(list.compactMap(\.clientId))
        guard !ids.isEmpty, outbox.messages.contains(where: { ids.contains($0.id) }) else { return }
        outbox.confirm(ids)
        outboxChanged()
    }

    public func cancelTurn() async throws {
        let takeBack = store?.showStopping(ownerId: botId)
        do {
            try await api.cancelTurn(thread: threadId)
        } catch {
            takeBack?()
            throw error
        }
    }

    func showAnswer(_ state: ApprovalState, to approval: ApprovalRequest) -> (() -> Void)? {
        guard let itemId = approval.itemId, let i = index[itemId], case .approval(let before) = items[i].payload, before.state == .pending else { return nil }
        var answered = before
        answered.state = state
        apply(.approvalResolved(answered))
        return { [weak self] in
            guard let self, let i = index[itemId], case .approval(answered) = items[i].payload else { return }
            apply(.approvalResolved(before))
        }
    }

    @discardableResult
    public func editQueued(_ itemId: String, text: String, attachments: [AttachmentRef], mentions: [Mention], replyTo: ReplyRef?,
                           quotes: [MessageQuote] = []) async throws -> Item {
        guard let i = index[itemId] else { throw AcornError(code: "not_queued", message: String(localized: "This message is no longer waiting.")) }
        let before = items[i]
        var local = before
        local.text = text
        if case .userMessage(var d) = before.payload {
            d.attachments = attachments
            d.mentions = mentions
            d.replyTo = replyTo
            d.quotes = quotes
            d.editedAt = Date()
            local.data = try? JSONValue(encoding: d)
        }
        items[i] = local
        revision += 1
        do {
            let mentions = mentions.filter { $0.kind != .unknown }
            let item = try await api.editQueued(thread: threadId, itemId: itemId,
                                                SendMessageRequest(text: text, attachments: attachments, mentions: mentions,
                                                                   replyTo: replyTo.map { ReplyTarget($0) },
                                                                   quotes: quotes.isEmpty ? nil : quotes.map(QuoteInput.init)))
            upsert(item)
            return item
        } catch {
            if let j = index[itemId], items[j] == local {
                items[j] = before
                revision += 1
            }
            throw error
        }
    }

    @discardableResult
    public func steerQueued(_ itemId: String) async throws -> Bool {
        let answer = try await api.steerQueued(thread: threadId, itemId: itemId)
        upsert(answer.item)
        return answer.steered
    }

    public func moveQueued(_ itemId: String, to position: Int) async throws {
        var order = queued.map(\.id)
        guard let from = order.firstIndex(of: itemId) else { return }
        order.remove(at: from)
        order.insert(itemId, at: min(max(position, 0), order.count))
        let before = store?.bot(botId)?.status.queue ?? []
        store?.setQueueOrder(botId: botId, order)
        revision += 1
        do {
            let q = try await api.reorderQueue(thread: threadId, itemIds: order)
            store?.setQueueOrder(botId: botId, q)
        } catch {
            store?.setQueueOrder(botId: botId, before)
            revision += 1
            throw error
        }
    }

    public func removeQueued(_ itemId: String) async throws {
        let removed = item(itemId)
        setItems(items.filter { $0.id != itemId })
        do {
            try await api.removeQueued(thread: threadId, itemId: itemId)
        } catch {
            if let removed, index[itemId] == nil { upsert(removed) }
            throw error
        }
    }

    public func toggleReaction(itemId: String, emoji: String) async throws {
        guard let i = index[itemId] else { throw AcornError(code: "not_found", message: String(localized: "That message is not in this chat.")) }
        let before = items[i]
        let remove = before.hasUserReaction(emoji)
        var local = before
        if remove {
            local.reactions.removeAll { $0.emoji == emoji && $0.author.type == .user }
        } else {
            local.reactions.append(Reaction(emoji: emoji, author: Author(type: .user), createdAt: Date()))
        }
        items[i] = local
        revision += 1
        do {
            let item = remove ? try await api.removeReaction(item: itemId, emoji: emoji) : try await api.addReaction(item: itemId, emoji: emoji)
            upsert(item)
        } catch {
            if let j = index[itemId], items[j].reactions == local.reactions {
                items[j].reactions = before.reactions
                revision += 1
            }
            throw error
        }
    }

    public func loadUntil(seq: Int) async throws -> String? {
        if !loaded { await loadInitial() }
        if !loaded, let loadError { throw loadError }
        for _ in 0..<400 {
            if let it = items.first(where: { $0.seq == seq && !$0.isLocal }) { return it.id }
            guard let first = firstSeq, first > seq, hasMoreBefore else { return nil }
            try await loadOlder(limit: min(200, max(50, first - seq + 10)))
            if firstSeq == first { return nil }
        }
        return nil
    }

    public var endSeq: Int {
        for item in items.reversed() where !item.isLocal {
            if item.kind == .assistantMessage && item.status == .streaming { return item.seq - 1 }
            if item.kind == .userMessage || item.kind == .turnSummary { break }
        }
        return lastSeq
    }

    public func markRead(upTo seq: Int? = nil) {
        guard !keepsUnread else { return }
        store?.readNotes(seenIn: self)
        let seq = seq ?? endSeq
        if let seen = seenSeq, seq > seen { seenSeq = seq }
        guard seq > sentRead, seq > pendingRead else { return }
        pendingRead = seq
        guard readTask == nil else { return }
        readTask = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(600))
            guard let self, !Task.isCancelled else { return }
            self.readTask = nil
            let seq = self.pendingRead
            defer { if self.readTask == nil { self.pendingRead = 0 } }
            do {
                try await self.api.markRead(thread: self.threadId, seq: seq)
                guard !self.keepsUnread else { return }
                self.sentRead = max(self.sentRead, seq)
                self.store?.setRead(botId: self.botId, seq: seq, unread: self.unseen(after: seq))
            } catch {}
        }
    }

    private func unseen(after seq: Int) -> Int {
        var n = 0
        for item in items.reversed() where !item.isLocal {
            if item.seq <= seq { break }
            if item.countsAsUnread { n += 1 }
        }
        return n
    }

    public var unseenCount: Int { seenSeq.map(unseen(after:)) ?? 0 }

    public var unseenItems: [Item] {
        guard let seen = seenSeq else { return [] }
        return items.reversed().prefix { $0.seq > seen }.filter(\.countsAsUnread).reversed()
    }

    public func noteUnseen() {
        guard newAfter == nil, let seen = seenSeq, unseen(after: seen) > 0 else { return }
        newAfter = seen
    }

    public func returned() {
        guard let seen = seenSeq else { return }
        newAfter = unseen(after: seen) > 0 ? seen : newAfter
    }

    public func loadUnseen() async {
        guard let seen = seenSeq else { return }
        for _ in 0..<6 {
            guard let first = firstSeq, first > seen + 1, hasMoreBefore else { return }
            do { try await loadOlder(limit: 100) } catch { store?.report(error, inBackground: true); return }
            if firstSeq == first { return }
        }
    }

    public func markUnread() async throws {
        stopReading()
        keepsUnread = true
        do {
            try await api.markUnread(thread: threadId)
            sentRead = 0
        } catch {
            keepsUnread = false
            throw error
        }
    }

    public func markReadNow() async throws {
        keepsUnread = false
        stopReading()
        if !loaded { await loadInitial() }
        if let loadError { throw loadError }
        guard lastSeq > 0 else { return }
        let seq = lastSeq
        try await api.markRead(thread: threadId, seq: seq)
        sentRead = seq
        if seenSeq != nil { seenSeq = seq }
        store?.setRead(botId: botId, seq: seq, unread: 0)
        store?.readNotes(seenIn: self)
    }

    private func stopReading() {
        readTask?.cancel()
        readTask = nil
        pendingRead = 0
    }

    public func opened() {
        let marked = keepsUnread
        keepsUnread = false
        if let server = store?.lastReadSeq(of: botId) {
            seenSeq = marked ? server : max(server, readTask == nil ? 0 : pendingRead)
            sentRead = server
            newAfter = (store?.chat(botId)?.unreadCount ?? 0) > 0 || unseenCount > 0 ? seenSeq : nil
        } else {
            seenSeq = nil
            newAfter = nil
        }
    }

    private struct Cached: Codable, Sendable {
        var items: [Item]
        var hasMoreBefore: Bool
    }

    private var cacheURL: URL? {
        guard let dir = store?.threadCacheDirectory else { return nil }
        let name = Data(threadId.utf8).base64EncodedString().replacingOccurrences(of: "/", with: "_")
        return dir.appendingPathComponent(name + ".json")
    }

    func restoreCache() {
        guard items.isEmpty, !loaded, let url = cacheURL, let data = try? Data(contentsOf: url),
              let cached = try? AcornJSON.decoder.decode(Cached.self, from: data), !cached.items.isEmpty else { return }
        setItems(cached.items)
        hasMoreBefore = cached.hasMoreBefore
    }

    public func saveCacheNow() { saveCache(waits: true) }

    public func saveCacheSoon() {
        if savedAt != revision { saveCache(waits: false) }
    }

    private func saveCache(waits: Bool) {
        guard loaded, opensSideOf == nil, let url = cacheURL else { return }
        let page = Array(items.filter { !$0.isLocal && $0.status != .queued }.suffix(60))
        let cached = Cached(items: page, hasMoreBefore: hasMoreBefore || items.count > page.count)
        savedAt = revision
        let write = { @Sendable in
            guard let data = try? AcornJSON.encoder.encode(cached) else { return }
            try? FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
            try? data.write(to: url, options: .atomic)
        }
        if waits { ThreadCacheWriter.writeNow(write) } else { ThreadCacheWriter.writeSoon(write) }
    }
}

enum ThreadCacheWriter {
    private static let serial = DispatchQueue(label: "app.acorn.thread-cache", qos: .utility)

    static func writeNow(_ write: @Sendable () -> Void) { serial.sync(execute: write) }
    static func writeSoon(_ write: @escaping @Sendable () -> Void) { serial.async(execute: write) }
    static func finish() { serial.sync {} }
}
