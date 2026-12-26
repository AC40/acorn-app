import SwiftUI

// What the app does with the arranged list of bots: the order on screen,
// pin, section, hide, mute, unread, rename, copy, delete with undo.

/// Whether the hidden chats show is kept on the device. "Unread only"
/// is not: at the next start the whole list is there.
public struct ChatListPrefs: Equatable, Sendable {
    public var unreadOnly = false
    public var showsHidden = false

    static func load(_ d: UserDefaults = .standard) -> ChatListPrefs {
        ChatListPrefs(showsHidden: d.bool(forKey: "chatList.hidden"))
    }

    func save(_ d: UserDefaults = .standard) {
        d.set(showsHidden, forKey: "chatList.hidden")
    }
}

/// What a snooze sheet is for: one entry of the inbox, a note or the runs of one routine.
public struct SnoozeTarget: Identifiable, Hashable, Sendable {
    public var notes: [String]
    public init(notes: [String]) { self.notes = notes }
    public var id: String { notes.joined(separator: ".") }
}

public struct BotRef: Identifiable, Hashable, Sendable {
    public var id: String
    public init(id: String) { self.id = id }
}

/// A new section (with a chat in it, or empty) or a new name for one.
public enum SectionNaming: Hashable, Sendable {
    case new(chatId: String?)
    case rename(ChatSection)
}

/// Something to delete. All but a busy chat goes at once, with an undo.
public enum Deletion: Hashable, Sendable {
    case bot(Bot), group(BotGroup), routine(Routine), memory(Memory), rule(ApprovalRule), secret(Secret), notes([AcornNotification]), meeting(Meeting)

    static func chat(_ chat: ChatEntry) -> Deletion {
        switch chat {
        case .bot(let b): .bot(b)
        case .group(let g): .group(g)
        }
    }

    var kind: DeletedKind {
        switch self {
        case .bot: .bot
        case .group: .group
        case .routine: .routine
        case .memory: .memory
        case .rule: .rule
        case .secret: .secret
        case .notes: .notification
        case .meeting: .meeting
        }
    }

    var id: String {
        switch self {
        case .bot(let x): x.id
        case .group(let x): x.id
        case .routine(let x): x.id
        case .memory(let x): x.id
        case .rule(let x): x.id
        case .secret(let x): x.id
        case .notes(let x): x.first?.id ?? ""
        case .meeting(let x): x.id
        }
    }

    /// "Deleted Ada", "Forgot a memory".
    var doneText: String {
        switch self {
        case .bot(let b): String(localized: "Deleted \(b.name)")
        case .group(let g): String(localized: "Deleted \(g.name)")
        case .routine(let r): String(localized: "Deleted \(r.name)")
        case .memory: String(localized: "Forgot the memory")
        case .rule: String(localized: "Deleted the rule")
        case .secret(let s): String(localized: "Deleted \(s.name)")
        case .notes(let n): n.count == 1 ? String(localized: "Deleted the note") : String(localized: "Deleted \(n.count) notes")
        case .meeting(let m): String(localized: "Deleted \(m.shownTitle)")
        }
    }
}

/// Back and forward through the pages of the main window.
struct NavHistory: Equatable {
    private(set) var back: [SidebarItem] = []
    private(set) var forward: [SidebarItem] = []
    private var since = Date.distantPast
    /// Set while Back or Forward changes the page.
    var isMoving = false

    /// A page passed in less than this (arrow keys down the list) is no place to go back to.
    static let shortest: TimeInterval = 0.7

    mutating func visit(from old: SidebarItem?, to new: SidebarItem?, at now: Date = Date()) {
        defer { since = now }
        guard !isMoving, let old, old != new else { return }
        if now.timeIntervalSince(since) >= Self.shortest, back.last != old {
            back.append(old)
            if back.count > 50 { back.removeFirst() }
        }
        forward = []
    }

    /// The page to show, or nil. Pages that are gone are skipped.
    mutating func step(back goesBack: Bool, from current: SidebarItem?, exists: (SidebarItem) -> Bool) -> SidebarItem? {
        while let next = goesBack ? back.popLast() : forward.popLast() {
            guard next != current, exists(next) else { continue }
            if let current { if goesBack { forward.append(current) } else { back.append(current) } }
            return next
        }
        return nil
    }

    func canStep(back goesBack: Bool, from current: SidebarItem?, exists: (SidebarItem) -> Bool) -> Bool {
        (goesBack ? back : forward).contains { $0 != current && exists($0) }
    }
}

extension AppModel {

    // MARK: Order

    /// The list as it is on screen.
    public var chatLayout: ChatLayout {
        guard let store else { return ChatLayout() }
        var keep: Set<String> = []
        if let id = isWide ? currentChat?.id : phonePath.last?.id { keep.insert(id) }
        let layout = ChatLayout(chats: store.chats, list: store.chatList, needsUser: store.chatsWithApprovals, unreadOnly: chatPrefs.unreadOnly, keep: keep,
                                showsHidden: chatPrefs.showsHidden)
        return heldLayout.map(layout.ordered(like:)) ?? layout
    }

    /// The rows on screen, top to bottom: what ⌘1 to ⌘9 and "next bot" follow.
    public var visibleChats: [ChatEntry] { chatLayout.visible }

    /// The bot or group whose thread is open.
    public var currentChat: ChatEntry? {
        switch selection {
        case .bot(let id)?, .group(let id)?: store?.chat(id)
        default: nil
        }
    }

    /// ⌘ went down or up. The order stands still at once; the numbers come a
    /// moment later, so that ⌘C does not make them flash.
    func commandKey(isDown: Bool) {
        if isDown {
            if heldLayout == nil { heldLayout = chatLayout }
        } else {
            heldLayout = nil
            showsChatNumbers = false
        }
    }

    // MARK: Back and forward

    func pageExists(_ item: SidebarItem) -> Bool {
        switch item {
        case .bot(let id): store?.bot(id) != nil
        case .group(let id): store?.group(id) != nil
        case .page(let id): store?.deletedPages.contains(id) == false
        case .meeting(let id): store?.meetings.deleted.contains(id) == false
        default: true
        }
    }

    func canGo(back: Bool) -> Bool { history.canStep(back: back, from: selection, exists: pageExists) }

    @discardableResult
    func go(back: Bool) -> Bool {
        guard let next = history.step(back: back, from: selection, exists: pageExists) else { return false }
        history.isMoving = true
        selection = next
        history.isMoving = false
        return true
    }

    // MARK: Exact messages

    /// Opens an inbox note at its message, and marks it read.
    public func open(note: AcornNotification) {
        if !note.read { Task { await store?.markNotificationsRead([note.id]) } }
        guard let botId = note.botId, let bot = store?.bot(botId) else { return }
        open(bot: bot.id, item: note.itemId)
    }

    /// Asks the server where a message is that is not loaded here, then goes
    /// there. A bot may have written it in a group: that thread opens then.
    func locate(_ itemId: String, openedChat: String) {
        guard let store else { return }
        Task {
            do {
                let item = try await store.api.item(itemId)
                // The reader went elsewhere meanwhile: leave them there.
                guard (isWide ? currentChat?.id : phonePath.last?.id) == openedChat else { return }
                guard let chat = store.chats.first(where: { $0.threadId == item.threadId }) else { return }
                if chat.id != openedChat { open(chat: chat.id) }
                jumpTarget = JumpTarget(botId: chat.id, itemId: item.id, seq: item.seq)
            } catch {
                if AcornError.from(error).status == 404 {
                    notice = Notice(text: String(localized: "That message is no longer in the thread"), symbol: "questionmark.circle")
                } else { store.report(error) }
            }
        }
    }

    // MARK: Changes to one chat

    public func setPinned(_ id: String, _ pinned: Bool) {
        store?.attempt { try await $0.updateChat(id, ChatPlacePatch(pinned: pinned)) }
    }

    /// Moves a pinned chat up or down by one.
    public func movePin(_ id: String, by delta: Int) {
        guard let store, let i = store.chatList.pins.firstIndex(of: id) else { return }
        var pins = store.chatList.pins
        // Pins of chats that are hidden are not on screen: step over them.
        let shown = chatLayout.parts.first { $0.kind == .pinned }?.entries.map(\.id) ?? []
        guard let at = shown.firstIndex(of: id), shown.indices.contains(at + delta), let j = pins.firstIndex(of: shown[at + delta]) else { return }
        pins.swapAt(i, j)
        store.attempt { try await $0.setPins(pins) }
    }

    /// The new order after a drag among the pinned rows on screen.
    func movePins(shown: [String], from source: IndexSet, to target: Int) {
        guard let store else { return }
        var ids = shown
        ids.move(fromOffsets: source, toOffset: target)
        let others = store.chatList.pins.filter { !ids.contains($0) }
        store.attempt { try await $0.setPins(ids + others) }
    }

    public func move(_ id: String, toSection section: String?) {
        store?.attempt { try await $0.updateChat(id, ChatPlacePatch(sectionId: .some(section))) }
    }

    public func setMuted(_ id: String, _ muted: Bool) {
        notice = store?.chat(id).map { Notice(text: muted ? String(localized: "\($0.name) is muted") : String(localized: "\($0.name) can notify you again"), symbol: muted ? "bell.slash" : "bell") }
        store?.attempt { try await $0.setMuted(id, muted) }
    }

    public func setHidden(_ id: String, _ hidden: Bool) {
        store?.attempt { [weak self] store in
            try await store.updateChat(id, ChatPlacePatch(hidden: hidden))
            guard hidden, let self, let name = store.chat(id)?.name else { return }
            self.offerUndo(String(localized: "\(name) is hidden"), symbol: "eye.slash") { try await store.updateChat(id, ChatPlacePatch(hidden: false)) }
        }
    }

    public func markUnread(_ chat: ChatEntry) {
        store?.attempt { store in try await store.thread(for: chat).markUnread() }
    }

    public func markRead(_ chat: ChatEntry) {
        store?.attempt { store in try await store.thread(for: chat).markReadNow() }
    }

    public func snooze(_ target: SnoozeTarget, until: Date?) {
        store?.attempt { [weak self] store in
            try await Self.oneByOne(target.notes) { try await store.snoozeNotification($0, until: until) } done: { ids in
                guard let until else { return }
                let name = ids.count == 1 ? String(localized: "Note") : String(localized: "\(ids.count) notes")
                self?.offerUndo(String(localized: "\(name) snoozed until \(SnoozeText.end(until))"), symbol: "moon.zzz") {
                    for id in ids { try await store.snoozeNotification(id, until: nil) }
                }
            }
        }
    }

    /// Works through a list. When one fails it stops and throws, but `done`
    /// gets those before it: they can still be undone.
    private static func oneByOne<T: Sendable>(_ list: [T], _ work: (T) async throws -> Void, done: ([T]) -> Void) async throws {
        var ready: [T] = []
        defer { if !ready.isEmpty { done(ready) } }
        for x in list {
            try await work(x)
            ready.append(x)
        }
    }

    public func rename(_ chat: ChatEntry, to name: String) {
        let name = name.trimmingCharacters(in: .whitespacesAndNewlines)
        renamingChat = nil
        guard !name.isEmpty, name != chat.name else { return }
        store?.attempt { store in
            switch chat {
            case .bot(let b): try await store.updateBot(b.id, BotPatch(name: name))
            case .group(let g): try await store.updateGroup(g.id, GroupInput(name: name))
            }
        }
    }

    // MARK: Delete and undo

    /// A bot at work loses its work, so that asks first. All else is deleted
    /// at once, with an undo.
    public func mustConfirm(_ chat: ChatEntry) -> Bool {
        guard let store else { return true }
        return store.isBusy(ownerId: chat.id) || !store.openTasks(chat: chat.id).isEmpty
    }

    /// From a menu: asks when it must, else deletes.
    public func requestDelete(_ chat: ChatEntry) {
        if mustConfirm(chat) { confirmingDelete = chat } else { deleteAtOnce(.chat(chat)) }
    }

    /// For what can always be brought back.
    public func deleteAtOnce(_ d: Deletion) {
        store?.attempt { [weak self] _ in try await self?.delete(d) }
    }

    /// Deletes and offers an undo. `host`: where the toast shows (see `undoHost`).
    public func delete(_ d: Deletion, host: UUID? = nil) async throws {
        guard let store else { return }
        let wasOpen = currentChat?.id == d.id
        switch d {
        case .bot(let b): try await store.deleteBot(b.id)
        case .group(let g): try await store.deleteGroup(g.id)
        case .routine(let r): try await store.deleteRoutine(r.id)
        case .memory(let m): try await store.api.deleteMemory(m.id)
        case .rule(let r): try await store.deleteRule(r.id)
        case .secret(let s): try await store.deleteSecret(s.id)
        case .notes(let list):
            return try await Self.oneByOne(list) { try await store.deleteNotification($0.id) } done: { gone in
                offerUndo(Deletion.notes(gone).doneText, host: host) { for n in gone { _ = try await store.restore(d.kind, id: n.id) } }
            }
        case .meeting(let m): try await store.meetings.delete(m.id)
        }
        let root = root
        root.offerUndo(d.doneText, host: host) { [weak root] in
            let result = try await store.restore(d.kind, id: d.id)
            if !result.note.isEmpty { root?.notice = Notice(text: result.note, symbol: "arrow.uturn.backward") }
            if wasOpen { root?.open(chat: d.id) }
        }
    }

    public func offerUndo(_ text: String, symbol: String = "trash", host: UUID? = nil, _ run: @escaping @MainActor () async throws -> Void) {
        root.undo = UndoOffer(text: text, symbol: symbol, host: host, run: run)
    }

    /// Undoes what the toast offers. A failure shows in the same place.
    public func runUndo() {
        let root = root
        guard let offer = root.undo, let work = offer.run else { return }
        root.undo = nil
        Task {
            do { try await work(); Haptics.success() } catch {
                let e = AcornError.from(error)
                root.undo = UndoOffer(text: [e.message, e.hint].compactMap { $0 }.joined(separator: " "), symbol: "exclamationmark.circle", host: offer.host, run: nil)
            }
        }
    }
}

/// "18:00", "tomorrow 9:00", "Monday 9:00", "12 Jan 9:00".
enum SnoozeText {
    static func end(_ date: Date, now: Date = Date(), calendar: Calendar = .current) -> String {
        let time = date.formatted(date: .omitted, time: .shortened)
        if calendar.isDate(date, inSameDayAs: now) { return time }
        if let tomorrow = calendar.date(byAdding: .day, value: 1, to: now), calendar.isDate(date, inSameDayAs: tomorrow) { return String(localized: "tomorrow \(time)") }
        if date.timeIntervalSince(now) < 6 * 86400 { return "\(date.formatted(.dateTime.weekday(.wide))) \(time)" }
        return "\(date.formatted(.dateTime.day().month(.abbreviated))) \(time)"
    }
}
