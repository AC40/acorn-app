import Foundation
import Observation

/// The items of one bot's or group's thread: paging, live updates, optimistic sends.
@MainActor
@Observable
public final class ThreadStore {
    public let threadId: String
    /// The bot that owns the thread, or the group's id for a group's thread.
    public let botId: String

    /// Items in seq order (oldest first). Local unsent messages are at the end.
    public private(set) var items: [Item] = []
    public private(set) var hasMoreBefore = true
    public private(set) var isLoadingInitial = false
    public private(set) var isLoadingOlder = false
    public private(set) var loaded = false
    public private(set) var loadError: AcornError?
    /// Bumped on every change, cheap to observe for scrolling.
    public private(set) var revision = 0
    /// What is in the message field and not sent yet. Kept here so
    /// that it is still there after another bot was looked at, or after the
    /// views were built again (a theme change).
    @ObservationIgnored public var draft: MessageDraft {
        get { store?.openDrafts[threadId] ?? MessageDraft() }
        set { store?.openDrafts[threadId] = newValue }
    }

    /// A queued message being changed, with the change so far. The iPad builds
    /// the chat again when its window gets narrow or wide.
    @ObservationIgnored public var queuedEdit: (item: Item, draft: MessageDraft)?

    @ObservationIgnored private weak var store: AcornStore?
    @ObservationIgnored private var index: [String: Int] = [:]
    @ObservationIgnored private var readTask: Task<Void, Never>?
    /// What the server confirmed as read, and what is on its way there.
    @ObservationIgnored private var sentRead = 0
    @ObservationIgnored private var pendingRead = 0
    /// The newest item the reader has seen (its `seq`); nil when nobody
    /// knows (a task, an older server).
    public private(set) var seenSeq: Int?
    /// Where "New messages" stands: before the first message after this
    /// `seq`. It keeps its place for the whole visit.
    public private(set) var newAfter: Int?
    /// The user marked the thread unread while it was open: it stays unread
    /// until it is opened again or the user writes something.
    public private(set) var keepsUnread = false

    /// The bot whose side chat the first message opens; nil for every other thread.
    @ObservationIgnored private let opensSideOf: String?

    init(threadId: String, botId: String, store: AcornStore, opensSideOf: String? = nil) {
        self.threadId = threadId
        self.botId = botId
        self.store = store
        self.opensSideOf = opensSideOf
        if opensSideOf != nil {
            loaded = true
            hasMoreBefore = false
        }
    }

    private var api: APIClient? { store?.api }

    // MARK: Derived

    /// Messages waiting for the bot to finish its current turn, in the
    /// order they will run (the server's queue; new ones last).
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

    /// Highest server seq loaded.
    public var lastSeq: Int { items.last(where: { !$0.id.hasPrefix("local-") })?.seq ?? 0 }
    public var firstSeq: Int? { items.first?.seq }

    /// The pending approval items in this thread.
    public var pendingApprovals: [ApprovalRequest] {
        items.compactMap { if case .approval(let a) = $0.payload, a.state == .pending { return a } else { return nil } }
    }

    public func item(_ id: String) -> Item? { index[id].map { items[$0] } }

    // MARK: Loading

    public func loadInitial(force: Bool = false) async {
        guard let api, force || !loaded, !isLoadingInitial else { return }
        isLoadingInitial = true
        defer { isLoadingInitial = false }
        do {
            let page = try await api.items(thread: threadId, limit: 60)
            let locals = items.filter { $0.id.hasPrefix("local-") }
            // Without an animation: what the cache showed is replaced in place.
            setItems(page.items + locals)
            confirmSent(page.items)
            hasMoreBefore = page.hasMore
            loaded = true
            loadError = nil
            saveCache()
        } catch {
            loadError = AcornError.from(error)
        }
    }

    /// The server went back to a backup: the items here may not exist any
    /// more. Unsent messages stay.
    func forgetForRestore() {
        guard opensSideOf == nil else { return }
        // Places in the thread mean something else now; the next visit knows
        // again what is new.
        stopReading()
        sentRead = 0
        seenSeq = nil
        newAfter = nil
        keepsUnread = false
        setItems(items.filter { $0.id.hasPrefix("local-") && $0.status == .error })
        hasMoreBefore = true
        guard loaded else { return }
        loaded = false
        Task { await loadInitial(force: true) }
    }

    public func loadOlder(limit: Int = 50) async {
        guard let api, loaded, hasMoreBefore, !isLoadingOlder, let first = firstSeq else { return }
        isLoadingOlder = true
        defer { isLoadingOlder = false }
        do {
            let page = try await api.items(thread: threadId, before: first, limit: limit)
            setItems(page.items + items)
            hasMoreBefore = page.hasMore
        } catch {
            store?.report(error)
        }
    }

    /// After a reconnect: fetch everything newer than what we have, and the
    /// newest page again. While the connection was down, items we already
    /// have may have changed (the server restarted: an approval was
    /// cancelled, a half-written answer was closed), and no event said so.
    public func catchUp() async {
        // Opened while the server was away: its messages were never loaded.
        if !loaded, opensSideOf == nil, loadError != nil { return await loadInitial() }
        guard let api, loaded, opensSideOf == nil else { return }
        if let page = try? await api.items(thread: threadId, limit: 60) {
            var changed = false
            for item in page.items {
                guard let i = index[item.id], items[i] != item else { continue }
                items[i] = item
                changed = true
            }
            if changed { revision += 1 }
            confirmSent(page.items)
        }
        var after = lastSeq
        for _ in 0..<20 {
            guard let page = try? await api.items(thread: threadId, after: after, limit: 100) else { return }
            for item in page.items { upsert(item) }
            guard page.hasMore, let last = page.items.last?.seq, last > after else { return }
            after = last
        }
    }

    // MARK: Live events

    func apply(_ event: ServerEvent) {
        switch event {
        case .itemCreated(let item), .itemUpdated(let item):
            upsert(item)
        case .itemDelta(let delta):
            guard let i = index[delta.itemId] else {
                Task { await catchUp() }
                return
            }
            var item = items[i]
            item.text = (item.text ?? "") + delta.textDelta
            if item.status == .queued { item.status = .streaming }
            items[i] = item
            revision += 1
        case .approvalRequested(let a), .approvalResolved(let a):
            // Keep the inline approval card in sync with the inbox.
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

    /// Client ids of messages sent while the bot was free (see `send`).
    private var startsNow: Set<String> = []

    /// A message whose turn starts at once is shown in the thread, not in the queue.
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
        // The server's copy of a message this app sent replaces the local one in place.
        if let cid = item.clientId, let i = index["local-\(cid)"] {
            items[i] = item
            rebuildIndex()
            revision += 1
            confirmSent([item])
            return
        }
        if let i = index[item.id] {
            // A message that waited moves to where its turn starts (new seq).
            if items[i].seq != item.seq, !item.id.hasPrefix("local-") {
                var list = items
                list[i] = item
                setItems(list)
                return
            }
            items[i] = item
        } else if let last = items.last(where: { !$0.id.hasPrefix("local-") }), item.seq > last.seq || items.isEmpty {
            // Fast path: append before local unsent items.
            let insertAt = items.firstIndex(where: { $0.id.hasPrefix("local-") }) ?? items.count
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
        let server = unique.filter { !$0.id.hasPrefix("local-") }.sorted { $0.seq < $1.seq }
        let locals = unique.filter { $0.id.hasPrefix("local-") }.sorted { $0.createdAt < $1.createdAt }
        items = server + locals
        rebuildIndex()
        revision += 1
    }

    private func rebuildIndex() {
        index = Dictionary(uniqueKeysWithValues: items.enumerated().map { ($1.id, $0) })
    }

    // MARK: Actions

    /// Sends a message. Shows it at once; replaces it with the server's item.
    @discardableResult
    public func send(text: String, attachments: [AttachmentRef] = [], voice: Bool = false, clientId: String? = nil,
                     mentions: [Mention] = [], replyTo: ReplyRef? = nil, deliver: BusyDelivery = .queue) async throws -> Item? {
        guard let api else { return nil }
        keepsUnread = false
        // Who writes has read what is there.
        newAfter = nil
        // The server refuses a kind it does not know.
        let mentions = mentions.filter { $0.kind != .unknown }
        let clientId = clientId ?? UUID().uuidString
        let localId = "local-\(clientId)"
        let botBusy = store?.isBusy(ownerId: botId) ?? false
        let startsAtOnce = startsAtOnce(deliver)
        let local = Item(id: localId, threadId: threadId, seq: lastSeq + 1, kind: .userMessage, author: Author(type: .user, name: "You"),
                         createdAt: Date(), status: startsAtOnce ? .done : .queued, text: text,
                         data: try? JSONValue(encoding: UserMessageData(attachments: attachments, voice: voice, mentions: mentions, clientId: clientId,
                                                                                         replyTo: replyTo)))
        // Sent to a bot that is not busy: its turn starts at once. The server
        // still reports the message as queued until then; showing it in the
        // queue for that moment made the thread jump twice.
        if startsAtOnce { startsNow.insert(clientId) }
        setItems(items + [local])
        do {
            let body = SendMessageRequest(text: text, attachments: attachments.isEmpty ? nil : attachments, voice: voice ? true : nil, clientId: clientId,
                                          mentions: mentions.isEmpty ? nil : mentions, replyTo: replyTo.map { ReplyTarget($0) },
                                          deliver: botBusy && deliver != .queue ? deliver.rawValue : nil)
            if let botId = opensSideOf, let store {
                let answer = try await api.askSide(bot: botId, body)
                let next = store.thread(for: answer.side)
                next.upsert(answer.item)
                setItems([])
                store.setSide(answer.side, botId: botId)
                return answer.item
            }
            let item = try await api.sendMessage(thread: threadId, body)
            // A steer the brain could not take waits in the queue after all.
            if botBusy, deliver == .steer, item.status == .queued { startsNow.remove(clientId) }
            setItems(items.filter { $0.id != localId } + [shown(item)])
            return item
        } catch {
            startsNow.remove(clientId)
            setItems(items.filter { $0.id != localId })
            throw AcornError.from(error)
        }
    }

    // MARK: Outbox

    /// The local items made from the outbox, by client id.
    private var fromOutbox: Set<String> = []

    /// Whether a message sent now goes into the thread and not the queue: the
    /// bot is free, or takes it into its turn, or stops for it. A group has
    /// neither of the last two; its messages wait their turn.
    private func startsAtOnce(_ deliver: BusyDelivery) -> Bool {
        guard store?.isBusy(ownerId: botId) == true else { return true }
        // A running task takes a message at once: its turn reads it, or is
        // stopped for it.
        if store?.task(botId)?.state == .running { return true }
        guard let status = store?.bot(botId)?.status else { return false }
        return status.free && deliver != .steer || deliver == .now || (deliver == .steer && status.canSteer)
    }

    /// Puts the field's message on its way (see `Outbox`): it shows at once,
    /// is never lost and goes out when the server can be reached.
    @discardableResult
    public func post(_ draft: MessageDraft, deliver: BusyDelivery = .queue) -> OutgoingMessage? {
        store?.outbox.send(draft, thread: self, deliver: deliver)
    }

    /// The outbox posts this message now.
    func willSend(_ clientId: String, deliver: BusyDelivery) {
        keepsUnread = false // the user wrote something
        if startsAtOnce(deliver) { startsNow.insert(clientId) } else { startsNow.remove(clientId) }
    }

    func notSent(_ clientId: String) { startsNow.remove(clientId) }

    /// The server took a message of the outbox.
    func sent(_ item: Item, clientId: String, steer: Bool) {
        // A steer the brain could not take waits in the queue after all.
        if steer, item.status == .queued { startsNow.remove(clientId) }
        // An event can be faster than the answer: what is newer stays.
        if let i = index[item.id], items[i].updatedAt > item.updatedAt { return }
        fromOutbox.remove(clientId)
        setItems(items.filter { $0.id != "local-\(clientId)" } + [shown(item)])
    }

    /// Shows the outbox's messages of this thread at its end.
    func outboxChanged() {
        guard let outbox = store?.outbox else { return }
        let waiting = outbox.messages(thread: threadId)
        guard !waiting.isEmpty || !fromOutbox.isEmpty else { return }
        let known = Set(items.filter { !$0.id.hasPrefix("local-") }.compactMap(\.clientId))
        let locals = waiting.filter { !known.contains($0.id) }.enumerated().map { localItem($1, offset: $0, outbox: outbox) }
        let kept = items.filter { item in
            guard item.id.hasPrefix("local-"), let cid = item.clientId else { return true }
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
        // Only a message on its way right now can be in the bot's queue; one
        // that waits for the server or was refused shows in the thread.
        let queued = m.send.stage == .sending && !startsNow.contains(m.id)
        return Item(id: "local-\(m.id)", threadId: threadId, seq: lastSeq + 1 + offset, kind: .userMessage, author: Author(type: .user, name: "You"),
                    createdAt: m.createdAt, status: queued ? .queued : .done, text: m.draft.text, data: try? JSONValue(encoding: data))
    }

    /// Messages the server has are no longer waiting here.
    private func confirmSent(_ list: [Item]) {
        guard let outbox = store?.outbox, !outbox.messages.isEmpty else { return }
        let ids = Set(list.compactMap(\.clientId))
        guard !ids.isEmpty, outbox.messages.contains(where: { ids.contains($0.id) }) else { return }
        outbox.confirm(ids)
        outboxChanged()
    }

    public func cancelTurn() async throws {
        try await api?.cancelTurn(thread: threadId)
    }

    /// Changes a waiting message. It changes at once; when its turn took it
    /// already, it is put back and the error says so (`not_queued`).
    @discardableResult
    public func editQueued(_ itemId: String, text: String, attachments: [AttachmentRef], mentions: [Mention], replyTo: ReplyRef?,
                           quotes: [MessageQuote] = []) async throws -> Item? {
        guard let api, let i = index[itemId] else { return nil }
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
            // Put the old text back unless the server sent something newer.
            if let j = index[itemId], items[j] == local {
                items[j] = before
                revision += 1
            }
            throw AcornError.from(error)
        }
    }

    /// Stops the running turn and runs this message next.
    public func sendQueuedNow(_ itemId: String) async throws {
        guard let api else { return }
        var order = queued.map(\.id)
        order.removeAll { $0 == itemId }
        store?.setQueueOrder(botId: botId, [itemId] + order)
        do {
            try await api.sendQueuedNow(thread: threadId, itemId: itemId)
        } catch {
            throw AcornError.from(error)
        }
    }

    /// Gives the message to the running turn. Returns false when the turn
    /// had ended and it runs next instead.
    @discardableResult
    public func steerQueued(_ itemId: String) async throws -> Bool {
        guard let api else { return false }
        do {
            let answer = try await api.steerQueued(thread: threadId, itemId: itemId)
            upsert(answer.item)
            return answer.steered
        } catch {
            throw AcornError.from(error)
        }
    }

    /// Moves a waiting message to `position` among the waiting ones.
    public func moveQueued(_ itemId: String, to position: Int) async throws {
        guard let api else { return }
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
            throw AcornError.from(error)
        }
    }

    public func removeQueued(_ itemId: String) async throws {
        let before = items
        setItems(items.filter { $0.id != itemId })
        do {
            try await api?.removeQueued(thread: threadId, itemId: itemId)
        } catch {
            setItems(before)
            throw AcornError.from(error)
        }
    }

    /// Adds the user's reaction, or takes it away when it is there. The
    /// chip changes at once; the server's answer (and its `item.updated`)
    /// then sets the real list.
    public func toggleReaction(itemId: String, emoji: String) async throws {
        guard let api, let i = index[itemId] else { return }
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
            throw AcornError.from(error)
        }
    }

    /// Loads older pages until the item with this seq is loaded (or the
    /// start of the thread is reached). Returns its id.
    @discardableResult
    public func loadUntil(seq: Int) async -> String? {
        if !loaded { await loadInitial() }
        for _ in 0..<400 {
            if let it = items.first(where: { $0.seq == seq && !$0.id.hasPrefix("local-") }) { return it.id }
            guard let first = firstSeq, first > seq, hasMoreBefore, let api else { return nil }
            // Big steps when the target is far away.
            let limit = min(200, max(50, first - seq + 10))
            isLoadingOlder = true
            defer { isLoadingOlder = false }
            do {
                let page = try await api.items(thread: threadId, before: first, limit: limit)
                setItems(page.items + items)
                hasMoreBefore = page.hasMore
            } catch {
                store?.report(error)
                return nil
            }
        }
        return nil
    }

    /// The newest item that can count as seen while the end is on screen. An
    /// answer that is still being written is not: who leaves before its end
    /// finds it unread.
    public var endSeq: Int {
        for item in items.reversed() where !item.id.hasPrefix("local-") {
            if item.kind == .assistantMessage && item.status == .streaming { return item.seq - 1 }
            // Only what ran next to that answer can stand after it.
            if item.kind == .userMessage || item.kind == .turnSummary { break }
        }
        return lastSeq
    }

    /// Marks the thread read up to `seq`, or up to its end (sent a moment later).
    public func markRead(upTo seq: Int? = nil) {
        guard !keepsUnread else { return }
        store?.readNotes(seenIn: self)
        let seq = seq ?? endSeq
        if let seen = seenSeq, seq > seen { seenSeq = seq }
        guard seq > sentRead, seq > pendingRead else { return }
        pendingRead = seq
        guard readTask == nil else { return } // it sends the newest place when it fires
        readTask = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(600))
            guard let self, !Task.isCancelled else { return }
            self.readTask = nil
            let seq = self.pendingRead
            defer { if self.readTask == nil { self.pendingRead = 0 } }
            guard let api = self.api else { return }
            do {
                try await api.markRead(thread: self.threadId, seq: seq)
                guard !self.keepsUnread else { return }
                self.sentRead = max(self.sentRead, seq)
                self.store?.setRead(botId: self.botId, seq: seq, unread: self.unseen(after: seq))
            } catch {}
        }
    }

    /// Messages after `seq` that count as unread.
    private func unseen(after seq: Int) -> Int {
        var n = 0
        for item in items.reversed() where !item.id.hasPrefix("local-") {
            if item.seq <= seq { break }
            if item.countsAsUnread { n += 1 }
        }
        return n
    }

    /// How many messages the reader has not seen yet.
    public var unseenCount: Int { seenSeq.map(unseen(after:)) ?? 0 }

    /// The messages the reader has not seen yet, oldest first.
    public var unseenItems: [Item] {
        guard let seen = seenSeq else { return [] }
        return items.reversed().prefix { $0.seq > seen }.filter(\.countsAsUnread).reversed()
    }

    /// Messages came that the reader has not on screen: "New messages" goes
    /// before the first of them, unless it stands in the thread already.
    public func noteUnseen() {
        guard newAfter == nil, let seen = seenSeq, unseen(after: seen) > 0 else { return }
        newAfter = seen
    }

    /// The reader came back to the app: what arrived meanwhile is what is new now.
    public func returned() {
        guard let seen = seenSeq else { return }
        newAfter = unseen(after: seen) > 0 ? seen : newAfter
    }

    /// Loads older pages until everything after the read position is there
    /// (at most a few hundred items).
    public func loadUnseen() async {
        guard let seen = seenSeq else { return }
        for _ in 0..<6 {
            guard let first = firstSeq, first > seen + 1, hasMoreBefore else { return }
            await loadOlder(limit: 100)
            if firstSeq == first { return } // it failed
        }
    }

    /// Marks the newest message that counts as unread.
    public func markUnread() async throws {
        guard let api else { return }
        stopReading()
        keepsUnread = true
        do {
            try await api.markUnread(thread: threadId)
            // The next visit marks the same items read again.
            sentRead = 0
        } catch {
            keepsUnread = false
            throw AcornError.from(error)
        }
    }

    /// Marks it read from outside the thread (a swipe or a menu).
    public func markReadNow() async throws {
        guard let api else { return }
        keepsUnread = false
        stopReading()
        if !loaded { await loadInitial() }
        if let loadError { throw loadError }
        guard lastSeq > 0 else { return }
        let seq = lastSeq
        do { try await api.markRead(thread: threadId, seq: seq) } catch { throw AcornError.from(error) }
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

    /// The reader opened the thread: what is seen counts as read again, and
    /// "New messages" stands after what was read before.
    public func opened() {
        let marked = keepsUnread
        keepsUnread = false
        if let server = store?.lastReadSeq(of: botId) {
            // What was seen a moment ago may still be on its way to the server.
            seenSeq = marked ? server : max(server, readTask == nil ? 0 : pendingRead)
            sentRead = server
            newAfter = (store?.chat(botId)?.unreadCount ?? 0) > 0 || unseenCount > 0 ? seenSeq : nil
        } else {
            seenSeq = nil
            newAfter = nil
        }
    }

    // MARK: Cache

    private struct Cached: Codable {
        var items: [Item]
        var hasMoreBefore: Bool
    }

    private var cacheURL: URL? {
        guard let dir = store?.threadCacheDirectory else { return nil }
        let name = Data(threadId.utf8).base64EncodedString().replacingOccurrences(of: "/", with: "_")
        return dir.appendingPathComponent(name + ".json")
    }

    /// Shows the items saved at the last visit until the server's page
    /// arrives. The thread still counts as not loaded, so that page is fetched.
    func restoreCache() {
        guard items.isEmpty, !loaded, let url = cacheURL, let data = try? Data(contentsOf: url),
              let cached = try? AcornJSON.decoder.decode(Cached.self, from: data), !cached.items.isEmpty else { return }
        setItems(cached.items)
        hasMoreBefore = cached.hasMoreBefore
    }

    /// Saves the newest page (the last 60 server items) for the next launch.
    /// Written at once (a millisecond or so): a write in a background task
    /// could be lost when the app quits.
    public func saveCache() {
        guard loaded, opensSideOf == nil, let url = cacheURL else { return }
        let page = Array(items.filter { !$0.id.hasPrefix("local-") && $0.status != .queued }.suffix(60))
        let cached = Cached(items: page, hasMoreBefore: hasMoreBefore || items.count > page.count)
        guard let data = try? AcornJSON.encoder.encode(cached) else { return }
        try? FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
        try? data.write(to: url, options: .atomic)
    }

    /// Replaces the thread content (offline cache, previews, tests).
    public func replaceItems(_ list: [Item], hasMoreBefore: Bool) {
        setItems(list)
        self.hasMoreBefore = hasMoreBefore
        loaded = true
    }
}

/// What sending does while the bot works (Settings: "While a bot works,
/// Send…").
public enum BusyDelivery: String, CaseIterable, Identifiable, Sendable {
    /// Talk: the bot answers and goes on with its work (the default). Work
    /// that has just begun may end first; in a group the message waits.
    case queue
    /// Give it to the running turn without stopping it.
    case steer
    /// Stop the running turn and run it at once.
    case now

    public var id: String { rawValue }

    /// "Talk", "Steer", "Send now".
    public var title: String {
        switch self {
        case .queue: "Talk"
        case .steer: "Steer"
        case .now: "Send now"
        }
    }

    /// The other main action (⌥↩ on the Mac): steer, else send now, for
    /// queue; queue for the others.
    public func alternate(canSteer: Bool) -> BusyDelivery {
        switch self {
        case .queue: canSteer ? .steer : .now
        case .steer, .now: .queue
        }
    }

    /// What really happens: a steer the brain cannot take waits in the queue.
    public func effective(canSteer: Bool) -> BusyDelivery {
        self == .steer && !canSteer ? .queue : self
    }

    /// UserDefaults key of the per-device choice.
    public static let storageKey = "busyEnter"
}
