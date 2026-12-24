import Foundation

// The arranged list of bots, snoozed notes, and deleted things.

extension AcornStore {

    // MARK: Lookups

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

    public func isSnoozed(_ id: String?, at now: Date = Date()) -> Bool { id.map { chatList.place($0).isSnoozed(at: now) } ?? false }

    /// No system notifications from this chat. An older server has no field
    /// for it; this device's own setting counts then.
    public func isMuted(_ id: String) -> Bool { supportsChatList ? chatList.place(id).muted : NotificationPrefs.load().isMuted(id) }

    /// Chats with an approval or a question that waits for the user.
    public var chatsWithApprovals: Set<String> {
        let threads = Set(pendingApprovals.map(\.threadId))
        return Set(bots.filter { threads.contains($0.threadId) }.map(\.id) + groups.filter { threads.contains($0.threadId) }.map(\.id))
    }

    /// The notes in the inbox: not snoozed, and not from a snoozed bot.
    public var inboxNotes: [AcornNotification] { notifications.filter { !isSnoozed($0) } }
    public var snoozedNotes: [AcornNotification] { notifications.filter { isSnoozed($0) } }

    public func isSnoozed(_ note: AcornNotification) -> Bool {
        note.snoozedUntil.map { $0 > Date() } ?? false || isSnoozed(note.botId)
    }

    // MARK: The list

    public func refreshChatList() async {
        do {
            chatList = try await api.chatList()
            supportsChatList = true
        } catch {
            let e = AcornError.from(error)
            if e.status == 404 || e.status == 405 { supportsChatList = false }
        }
    }

    /// Shows a change at once and takes it back when the server refuses it.
    private func change(to shown: ChatList, _ work: () async throws -> ChatList) async throws {
        let before = chatList
        chatList = shown
        do { chatList = try await work() } catch {
            if chatList == shown { chatList = before }
            throw AcornError.from(error)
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
        do { chatList = try await api.addSection(name: name, chatIds: chatIds) } catch { throw AcornError.from(error) }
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
        do { chatList = try await api.deleteSection(id) } catch { throw AcornError.from(error) }
    }

    /// Mute was a setting of each device; now the server keeps it. What this
    /// device had muted moves there once.
    func adoptLocalMutes(defaults: UserDefaults = .standard) async {
        guard supportsChatList else { return }
        var prefs = NotificationPrefs.load(defaults)
        // Bots of other servers stay in the set until that server is open.
        let mine = prefs.mutedBots.filter { chat($0) != nil }
        guard !mine.isEmpty else { return }
        for id in mine {
            if !chatList.place(id).muted, (try? await updateChat(id, ChatPlacePatch(muted: true))) == nil { continue }
            prefs.mutedBots.remove(id)
        }
        prefs.save(defaults)
    }

    public func setMuted(_ id: String, _ muted: Bool) async throws {
        if supportsChatList {
            try await updateChat(id, ChatPlacePatch(muted: muted))
        } else {
            var prefs = NotificationPrefs.load()
            prefs.setNotifies(!muted, botId: id)
            prefs.save()
        }
    }

    // MARK: Bots

    @discardableResult
    public func duplicateBot(_ id: String, name: String?, memory: Bool) async throws -> Bot {
        let bot = try await api.duplicateBot(id, name: name, memory: memory)
        apply(.botUpdated(bot))
        return bot
    }

    // MARK: Notes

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

    // MARK: Deleted things

    public func loadDeleted() async throws {
        deletedThings = try await api.deletedThings().sorted { $0.deletedAt > $1.deletedAt }
    }

    func refreshDeleted() async { try? await loadDeleted() }

    /// Brings a deleted thing back and reads the lists it belongs to.
    @discardableResult
    public func restore(_ kind: DeletedKind, id: String) async throws -> RestoreResult {
        let result: RestoreResult
        do { result = try await api.restoreDeleted(kind, id: id) } catch { throw AcornError.from(error) }
        deletedThings?.removeAll { $0.kind == kind && $0.id == id }
        switch kind {
        case .bot: await refreshAll()
        case .group: if let list = try? await api.groups() { for g in list { apply(.groupUpdated(g)) } }
        case .routine: await refreshRoutines()
        case .rule: await loadRules()
        case .secret: await refreshSecrets()
        case .notification: await refreshNotifications()
        case .memory: memoriesTick &+= 1
        case .meeting: await meetings.returned(id)
        case .unknown: break
        }
        return result
    }

    public func purge(_ thing: DeletedThing) async throws {
        do { try await api.purgeDeleted(thing.kind, id: thing.id) } catch { throw AcornError.from(error) }
        deletedThings?.removeAll { $0.kind == thing.kind && $0.id == thing.id }
    }
}
