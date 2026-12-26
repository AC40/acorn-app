import Foundation
import Observation

extension AcornStore {
    // MARK: Events

    /// Applies one live event. Public so tests and caches can replay events.
    /// `replayed`: the event is a replay after a reconnect (see `EventEnvelope`).
    public func apply(_ event: ServerEvent, replayed: Bool = false) {
        if listReads > 0 {
            if case .itemDelta = event {} else { eventsWhileReading.append(event) }
        }
        applyToLists(event)
        switch event {
        case .hello(let h):
            deviceId = h.deviceId
            take(rights: h.rights)
            noticeRestore(h.restoreId)
        case .itemCreated(let item), .itemUpdated(let item):
            threads[item.threadId]?.apply(event)
        case .itemDelta(let d):
            threads[d.threadId]?.apply(event)
        case .approvalRequested(let a), .approvalResolved(let a):
            threads[a.threadId]?.apply(event)
        case .deletedChanged:
            if deletedThings != nil { Task { await refreshDeleted() } }
            // A restored bot brings its background tasks back.
            Task { await refreshTasks() }
        case .loginUpdated(let flow):
            loginFlows[flow.id] = flow
        case .sideUpdated(let e):
            setSide(e.side, botId: e.botId)
        case .skillsChanged:
            Task { await refreshSkills() }
        case .botCommands(let e):
            agentCommands[e.botId] = e.commands
        case .computerRequest(let req):
            if req.action.hasPrefix("apple_") { handleAppleRequest(req) } else { handleComputerRequest(req) }
        case .computerCancel(let id):
            computerTasks[id]?.cancel()
            appleTasks[id]?.cancel()
        case .chiefUpdated(let bot):
            chiefChanged(bot)
        case .features(let s):
            take(s)
        case .backupsChanged:
            backupsChanged()
        case .serverDisk(let d):
            disk = d
            backups?.disk = d
        case .resync:
            Task { await resync() }
        case .usageLimits(let e):
            usageLimits = e.providers
        case .meetingUpdated, .meetingSegments, .meetingDeleted, .meetingSetup, .meetingsUpcoming:
            meetings.apply(event)
        case .turnCompleted:
            usageTick &+= 1
        case .botUpdated, .botDeleted, .botStatus, .botContext, .groupUpdated, .groupDeleted, .groupStatus,
             .routineUpdated, .routineDeleted, .routineRun, .taskUpdated, .taskDeleted, .notification, .notificationUpdated, .notificationDeleted,
             .chatListUpdated, .agentUpdated, .favoriteModelsUpdated, .connectionUpdated, .channelUpdated, .channelDeleted,
             .appleUpdated, .mailUpdated, .calendarsUpdated, .pageUpdated, .pageDeleted: // see applyToLists
            break
        case .turnStarted, .unknown, .pageData, .pageAction: // page data: see PageDataStore
            break
        }
        for listener in eventListeners.values { listener(event) }
        for listener in liveEventListeners.values { listener(event, replayed) }
    }

    /// Brings the lists up to date with an event. Twice does no harm (see `readList`).
    func applyToLists(_ event: ServerEvent) {
        switch event {
        case .botUpdated(let bot):
            upsertBot(bot)
        case .botDeleted(let id):
            bots.removeAll { $0.id == id }
            sides[id] = nil
            tasks.removeAll { $0.botId == id }
        case .botStatus(let s):
            bots.change(s.botId) { $0.status = s.status }
        case .botContext(let e):
            bots.change(e.botId) { $0.context = e.context }
        case .groupUpdated(let g):
            upsertGroup(g)
        case .groupDeleted(let id):
            groups.removeAll { $0.id == id }
            tasks.removeAll { $0.groupId == id }
        case .groupStatus(let s):
            groups.change(s.groupId) { $0.status = s.status }
        case .itemCreated(let item), .itemUpdated(let item):
            // Only news moves a chat up the list, as on the server: the steps
            // of a turn and a routine run that found nothing leave it where
            // it is. An update counts when it makes a newer item news (the
            // answer of a quiet run that did find something).
            guard Self.isNews(item) else { return }
            var isNew = false
            if case .itemCreated = event { isNew = true }
            Self.note(item, isNew: isNew, preview: Self.preview(for: item), in: &bots)
            Self.note(item, isNew: isNew, preview: Self.preview(for: item, inGroup: true), in: &groups)
        case .approvalRequested(let a), .approvalResolved(let a):
            if a.state == .pending {
                approvals.upsert(a)
                approvals.sort { $0.createdAt > $1.createdAt }
            } else {
                approvals.removeAll { $0.id == a.id }
            }
        case .routineUpdated(let r):
            routines.upsert(r)
        case .routineDeleted(let id):
            routines.removeAll { $0.id == id }
            routineRuns[id] = nil
        case .routineRun(let run):
            mergeRun(run)
        case .taskUpdated(let t):
            upsertTask(t)
        case .taskDeleted(let id):
            dropTask(id)
        case .notification(let n), .notificationUpdated(let n):
            replaceNotification(n)
        case .notificationDeleted(let id):
            notifications.removeAll { $0.id == id }
        case .chatListUpdated(let list):
            chatList = list
        case .agentUpdated(let a):
            agents.upsert(a)
            if a.ready { brains.agents.upsert(a) } else { brains.agents.removeAll { $0.id == a.id } }
        case .favoriteModelsUpdated(let list):
            brains.favorites = list
        case .connectionUpdated(let c):
            connections.upsert(c)
        case .channelUpdated(let c):
            channels.upsert(c)
        case .channelDeleted(let id):
            channels.removeAll { $0.id == id }
        case .skillsChanged(let e):
            if e.action == "deleted", let name = e.name { skills.removeAll { $0.name == name } }
        case .appleUpdated(let o):
            apple = o
        case .mailUpdated(let o):
            take(o)
        case .calendarsUpdated(let o):
            calendarAccounts = o
        case .pageUpdated(let p):
            upsertPage(p)
        case .pageDeleted(let e):
            pages.removeAll { $0.id == e.id }
            deletedPages.insert(e.id)
        default:
            break
        }
    }

    /// Notes a news item in the row of its chat, and moves the row up.
    private static func note<Chat: ChatRow>(_ item: Item, isNew: Bool, preview: String?, in chats: inout [Chat]) {
        guard let i = chats.firstIndex(where: { $0.threadId == item.threadId }) else { return }
        guard isNew || item.createdAt > chats[i].lastActivityAt ?? .distantPast else { return }
        if let preview { chats[i].lastItemPreview = preview }
        chats[i].lastActivityAt = item.createdAt
        chats.sort { $0.sortDate > $1.sortDate }
    }

    /// Whether an item moves its bot to the top of the list (see `IsNews` on the server).
    static func isNews(_ item: Item) -> Bool {
        switch item.kind {
        case .userMessage, .botMessage, .approval, .error, .files, .signIn, .routineSuggestion, .meeting: return true
        case .assistantMessage, .routineNotice: return item.data?["quiet"]?.boolValue != true
        default: return false
        }
    }

    /// The list preview for an item. In a group the bot's name leads, as on the server.
    static func preview(for item: Item, inGroup: Bool = false) -> String? {
        switch item.kind {
        case .userMessage:
            if case .userMessage(let d) = item.payload, let src = d.source, src.kind == .email {
                return String(localized: "Email:") + " " + (src.subject.flatMap { $0.isEmpty ? nil : $0 } ?? String(localized: "(no subject)"))
            }
            return item.text.map { String(localized: "You:") + " " + $0 }
        case .assistantMessage, .botMessage:
            // The answer of a routine run that found nothing: not news.
            if item.data?["quiet"]?.boolValue == true { return nil }
            guard let text = item.text, !text.isEmpty else { return nil }
            if inGroup, let name = item.author.name, !name.isEmpty { return "\(name): \(text)" }
            return text
        case .approval: return String(localized: "Needs your approval")
        case .routineRun:
            if case .routineRun(let r) = item.payload { return String(localized: "Routine: \(r.routineName)") }
            return nil
        case .signIn, .routineSuggestion: return item.text
        case .routineNotice: return item.data?["quiet"]?.boolValue == true ? nil : item.text
        case .meeting:
            guard case .meeting(let d) = item.payload else { return item.text }
            return String(localized: "Meeting:") + " " + (d.title.isEmpty ? d.detail : d.title)
        case .error: return item.text.map { "⚠︎ " + $0 }
        case .files:
            if let t = item.text, !t.isEmpty { return t }
            if case .files(let d) = item.payload, let f = d.files.first { return String(localized: "Sent") + " " + f.name }
            return nil
        default: return nil
        }
    }

    func upsertBot(_ bot: Bot) {
        bots.upsert(bot)
        bots.sort { $0.sortDate > $1.sortDate }
    }

    /// Sets the order of a bot's queue at once (the server's `bot.status`
    /// then confirms it).
    func setQueueOrder(botId: String, _ ids: [String]) {
        bots.change(botId) { $0.status.queue = ids }
    }

    /// Says "Stopping…" in the place of what a busy bot or group does. The
    /// server's next status replaces it. Returns what puts the old words back.
    func showStopping(ownerId: String) -> (() -> Void)? {
        let text = String(localized: "Stopping…")
        if let i = bots.firstIndex(where: { $0.id == ownerId }), bots[i].status.state.isBusy {
            let before = bots[i].status.detail
            bots[i].status.detail = text
            return { [weak self] in
                guard let self, let i = bots.firstIndex(where: { $0.id == ownerId }), bots[i].status.detail == text else { return }
                bots[i].status.detail = before
            }
        }
        if let i = groups.firstIndex(where: { $0.id == ownerId }), groups[i].status.state.isBusy {
            let before = groups[i].status.detail
            groups[i].status.detail = text
            return { [weak self] in
                guard let self, let i = groups.firstIndex(where: { $0.id == ownerId }), groups[i].status.detail == text else { return }
                groups[i].status.detail = before
            }
        }
        return nil
    }

    func upsertGroup(_ group: BotGroup) {
        groups.upsert(group)
        groups.sort { $0.sortDate > $1.sortDate }
    }

    /// Notes how far the chat with this id was read and what is still new.
    func setRead(botId: String, seq: Int, unread: Int) {
        func note(_ chat: inout some ChatRow) {
            chat.unreadCount = unread
            if let old = chat.lastReadSeq { chat.lastReadSeq = max(old, seq) }
        }
        bots.change(botId) { note(&$0) }
        groups.change(botId) { note(&$0) }
    }

    /// How far the server says a chat was read; nil for a task.
    func lastReadSeq(of id: String) -> Int? { bot(id)?.lastReadSeq ?? group(id)?.lastReadSeq }
}
