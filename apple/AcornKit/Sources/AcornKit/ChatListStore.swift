import Foundation

extension AcornStore {
    public func chat(_ id: String?) -> ChatEntry? {
        guard let id else { return nil }
        return bot(id).map(ChatEntry.bot) ?? group(id).map(ChatEntry.group)
    }

    public func thread(for chat: ChatEntry) -> ThreadStore {
        switch chat {
        case .bot(let b): thread(for: b)
        case .group(let g): thread(for: g)
        }
    }

    public func isMuted(_ id: String) -> Bool { chatList.place(id).muted }

    public var chatsWithApprovals: Set<String> {
        let threads = Set(pendingApprovals.map(\.threadId))
        return Set(bots.filter { threads.contains($0.threadId) }.map(\.id) + groups.filter { threads.contains($0.threadId) }.map(\.id))
    }

    public func pendingApprovals(tasksOf chat: String) -> [ApprovalRequest] {
        let waiting = pendingApprovals
        guard !waiting.isEmpty else { return [] }
        let threads = Set(openTasks(chat: chat).map(\.threadId))
        return waiting.filter { threads.contains($0.threadId) }
    }

    public func waitingApproval(in chat: ChatEntry) -> ApprovalRequest? {
        let state = switch chat {
        case .bot(let b): b.status.state
        case .group(let g): g.status.state
        }
        guard state == .waitingApproval else { return nil }
        let own = pendingApprovals(thread: chat.threadId)
        let all = own.isEmpty ? pendingApprovals(tasksOf: chat.id) : own
        return all.min { ($0.createdAt, $0.id) < ($1.createdAt, $1.id) }
    }

    public var inboxNotes: [AcornNotification] { notifications.filter { !isSnoozed($0) } }
    public var snoozedNotes: [AcornNotification] { notifications.filter { isSnoozed($0) } }

    public func isSnoozed(_ note: AcornNotification) -> Bool {
        note.snoozedUntil.map { $0 > Date() } ?? false
    }

    private func change(to shown: ChatList, _ work: () async throws -> ChatList) async throws {
        if openChatListChanges == 0 { savedChatList = chatList }
        openChatListChanges += 1
        defer { openChatListChanges -= 1 }
        chatList = shown
        do { take(chatList: try await work()) } catch {
            if openChatListChanges == 1 { chatList = savedChatList }
            throw error
        }
    }

    public func updateChat(_ id: String, _ patch: ChatPlacePatch) async throws {
        try await change(to: patch.applied(to: chatList, id: id)) { try await api.updateChat(id, patch) }
    }

    public func setPins(_ ids: [String]) async throws {
        var l = chatList
        l.pins = ids
        try await change(to: l) { try await api.setPins(ids) }
    }

    public func addSection(name: String, chatIds: [String] = []) async throws {
        take(chatList: try await api.addSection(name: name, chatIds: chatIds))
    }

    public func updateSection(_ id: String, name: String? = nil, folded: Bool? = nil, index: Int? = nil) async throws {
        var l = chatList
        if let i = l.sections.firstIndex(where: { $0.id == id }) {
            if let name { l.sections[i].name = name }
            if let folded { l.sections[i].folded = folded }
            if let index {
                let s = l.sections.remove(at: i)
                l.sections.insert(s, at: min(max(index, 0), l.sections.count))
            }
        }
        try await change(to: l) { try await api.updateSection(id, name: name, folded: folded, index: index) }
    }

    public func deleteSection(_ id: String) async throws {
        take(chatList: try await api.deleteSection(id))
    }

    public func setMuted(_ id: String, _ muted: Bool) async throws {
        try await updateChat(id, ChatPlacePatch(muted: muted))
    }

    @discardableResult
    public func duplicateBot(_ id: String, name: String?, memory: Bool) async throws -> Bot {
        let bot = try await api.duplicateBot(id, name: name, memory: memory)
        apply(.botUpdated(bot))
        return bot
    }

    public func markNotificationsUnread(_ ids: [String]) async throws {
        try await api.markNotificationsUnread(ids: ids)
        for var n in notifications where ids.contains(n.id) {
            n.read = false
            replaceNotification(n)
        }
    }

    public func snoozeNotification(_ id: String, until: Date?) async throws {
        replaceNotification(try await api.snoozeNotification(id, until: until))
    }

    public func deleteNotification(_ id: String) async throws {
        try await api.deleteNotification(id)
        removeNotification(id)
    }

    public func loadDeleted() async throws {
        deletedThings = try await api.deletedThings().sorted { $0.deletedAt > $1.deletedAt }
    }

    func refreshDeleted() async { try? await loadDeleted() }

    @discardableResult
    public func restore(_ kind: DeletedKind, id: String) async throws -> RestoreResult {
        let result = try await api.restoreDeleted(kind, id: id)
        deletedThings?.removeAll { $0.kind == kind && $0.id == id }
        switch kind {
        case .bot: await refreshAll()
        case .group: if let list = try? await api.groups() { for g in list { apply(.groupUpdated(g)) } }
        case .routine: await refreshRoutines()
        case .rule: await loadRules()
        case .secret: await refreshSecrets()
        case .notification: await refreshNotifications()
        case .meeting: await meetings.returned(id)
        case .unknown: break
        }
        return result
    }

    public func purge(_ thing: DeletedThing) async throws {
        try await api.purgeDeleted(thing.kind, id: thing.id)
        deletedThings?.removeAll { $0.kind == thing.kind && $0.id == thing.id }
    }
}
