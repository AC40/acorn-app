import Foundation
import Observation

extension AcornStore {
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
        case .memoryChanged(let bot):
            memoryChanged(bot)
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
             .appleUpdated, .mailUpdated, .calendarsUpdated, .pageUpdated, .pageDeleted:
            break
        case .turnStarted, .unknown, .pageAction, .approvalReminder:
            break
        }
        for listener in eventListeners.values { listener(event) }
        for listener in liveEventListeners.values { listener(event, replayed) }
    }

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
            take(chatList: list)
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

    private static func note<Chat: ChatRow>(_ item: Item, isNew: Bool, preview: String?, in chats: inout [Chat]) {
        guard let i = chats.firstIndex(where: { $0.threadId == item.threadId }) else { return }
        guard isNew || item.createdAt > chats[i].lastActivityAt ?? .distantPast else { return }
        if let preview { chats[i].lastItemPreview = preview }
        chats[i].lastActivityAt = item.createdAt
        chats.sort { $0.sortDate > $1.sortDate }
    }

    static func isNews(_ item: Item) -> Bool {
        switch item.kind {
        case .userMessage, .botMessage, .approval, .error, .files, .signIn, .routineSuggestion, .meeting: return true
        case .assistantMessage, .routineNotice: return item.data?["quiet"]?.boolValue != true
        default: return false
        }
    }

    static func preview(for item: Item, inGroup: Bool = false) -> String? {
        switch item.kind {
        case .userMessage:
            if case .userMessage(let d) = item.payload, let src = d.source, src.kind == .email {
                return String(localized: "Email:") + " " + (src.subject.flatMap { $0.isEmpty ? nil : $0 } ?? String(localized: "(no subject)"))
            }
            return wordsOrAttachment(of: item).map { String(localized: "You:") + " " + $0 }
        case .assistantMessage, .botMessage:
            if item.data?["quiet"]?.boolValue == true { return nil }
            guard let text = item.text, !text.isEmpty else { return nil }
            if inGroup, let name = item.author.name, !name.isEmpty { return "\(name): \(text)" }
            return text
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
            if case .files(let d) = item.payload, let f = d.files.first { return String(localized: "Sent") + " " + firstName(f.name, of: d.files.count) }
            return nil
        default: return nil
        }
    }

    private static func wordsOrAttachment(of item: Item) -> String? {
        if let text = item.text, !text.isEmpty { return text }
        guard case .userMessage(let d) = item.payload else { return nil }
        if let comment = d.quotes.lazy.compactMap(\.comment).first(where: { !$0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }) { return comment }
        return d.attachments.first.map { firstName($0.name, of: d.attachments.count) }
    }

    private static func firstName(_ name: String, of count: Int) -> String {
        count > 1 ? "\(name) +\(count - 1)" : name
    }

    func upsertBot(_ bot: Bot) {
        bots.upsert(bot)
        bots.sort { $0.sortDate > $1.sortDate }
    }

    func setQueueOrder(botId: String, _ ids: [String]) {
        bots.change(botId) { $0.status.queue = ids }
    }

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

    func setRead(botId: String, seq: Int, unread: Int) {
        func note(_ chat: inout some ChatRow) {
            chat.unreadCount = unread
            if let old = chat.lastReadSeq { chat.lastReadSeq = max(old, seq) }
        }
        bots.change(botId) { note(&$0) }
        groups.change(botId) { note(&$0) }
    }

    func lastReadSeq(of id: String) -> Int? { bot(id)?.lastReadSeq ?? group(id)?.lastReadSeq }
}
