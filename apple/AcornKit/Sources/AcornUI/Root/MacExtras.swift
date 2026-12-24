import SwiftUI
#if os(macOS)
import AppKit
#endif

// MARK: - Command palette

struct PaletteCommand: Identifiable {
    var id: String
    var title: String
    var subtitle: String?
    var icon: PaletteIcon
    var shortcut: String?
    var keywords: String = ""
    /// A message found by search (drawn as a two-line row).
    var hit: SearchHit?
    /// A place in Settings, found by search.
    var isSetting = false
    var run: () -> Void

    /// What VoiceOver says when the arrow keys reach it.
    var spoken: String {
        if let hit { return title + ", " + hit.snippet }
        return [title, subtitle].compactMap { $0 }.joined(separator: ", ")
    }

    enum PaletteIcon {
        case symbol(String, Color)
        case blob(Avatar)
        case group(BotGroup)
    }
}

/// ⌘K: jump to bots and run actions, keyboard only.
struct CommandPalette: View {
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @State private var query = ""
    @State private var index = 0
    @FocusState private var focused: Bool
    /// Messages that match the query, from the server.
    @State private var hits: [SearchHit] = []
    @State private var searching = false

    private var messagesOnly: Bool { app.paletteMessagesOnly }

    var commands: [PaletteCommand] {
        var list: [PaletteCommand] = []
        // In the order of the list, with its numbers; hidden and folded ones after them.
        let layout = app.chatLayout
        let numbers = Dictionary(uniqueKeysWithValues: layout.visible.prefix(9).enumerated().map { ($1.id, "⌘\($0 + 1)") })
        let shown = Set(layout.visible.map(\.id))
        for chat in layout.visible + store.chats.filter({ !shown.contains($0.id) }) {
            switch chat {
            case .bot(let bot):
                list.append(PaletteCommand(id: "bot-\(bot.id)", title: bot.name, subtitle: bot.role.isEmpty ? "@\(bot.handle)" : bot.role, icon: .blob(bot.avatar),
                                           shortcut: numbers[bot.id], keywords: bot.handle) { app.open(bot: bot.id) })
            case .group(let g):
                list.append(PaletteCommand(id: "group-\(g.id)", title: g.name, subtitle: store.members(of: g).map(\.name).formatted(.list(type: .and)),
                                           icon: .group(g),
                                           shortcut: numbers[g.id], keywords: "group") { app.open(group: g.id) })
            }
        }
        for a in store.pendingApprovals.prefix(5) {
            list.append(PaletteCommand(id: "appr-\(a.id)", title: a.isPermission ? a.wish.prefix(1).uppercased() + a.wish.dropFirst() : a.title, subtitle: "\(store.bot(a.botId)?.name ?? "Bot") \(a.isQuestion ? "asks you" : a.isSecretRequest ? "needs a secret" : "needs your OK")",
                                       icon: .symbol("hand.raised.fill", AcornColor.amber)) { app.open(approval: a) })
        }
        for t in store.openTasks.prefix(8) {
            list.append(PaletteCommand(id: "task-\(t.id)", title: t.title, subtitle: "\(store.bot(t.botId)?.name ?? "Bot") · \(t.line)",
                                       icon: .symbol("square.stack.3d.up.fill", t.state.tint), keywords: "background task") { app.open(task: t) })
        }
        for m in store.meetings.now.prefix(5) {
            list.append(PaletteCommand(id: "meeting-\(m.id)", title: m.shownTitle, subtitle: m.stateWords, icon: .symbol("person.wave.2.fill", m.state.tint),
                                       keywords: "meeting call live") { app.open(meeting: m.id) })
        }
        for action in AppAction.allCases where action != .palette && app.canPerform(action) {
            list.append(PaletteCommand(id: action.rawValue, title: Self.title(action, app: app), icon: .symbol(action.symbol, Self.tint(action)),
                                       shortcut: action.combo?.display, keywords: action.keywords) { app.perform(action) })
        }
        return list
    }

    /// Commands, then the "Messages" section.
    var filtered: [PaletteCommand] {
        let settings = settingHits
        let messages = hits.map { hit in
            PaletteCommand(id: "hit-\(hit.itemId)", title: SearchHitTitle.title(hit, store: store), icon: .blob(store.bot(hit.botId)?.avatar ?? Avatar(colors: ["#A4988B", "#75695D", "#C9BBA9"], seed: 1)),
                           hit: hit) { [query] in app.open(hit: hit, query: query) }
        }
        if messagesOnly { return messages }
        return matchingCommands + settings + messages
    }

    /// Settings that match: a hit opens the page and shows the row.
    private var settingHits: [PaletteCommand] {
        SettingsCatalog.search(query, limit: 6).map { e in
            PaletteCommand(id: "setting-" + e.id, title: e.title, subtitle: e.path == e.title ? "Settings" : e.path, icon: .symbol(e.symbol, AcornColor.inkSecondary),
                           isSetting: true) { app.open(setting: e) }
        }
    }

    var matchingCommands: [PaletteCommand] {
        let q = query.trimmingCharacters(in: .whitespaces).lowercased()
        guard !q.isEmpty else { return commands }
        return commands
            .map { c -> (PaletteCommand, Int) in (c, Self.score(q, in: (c.title + " " + (c.subtitle ?? "") + " " + c.keywords).lowercased())) }
            .filter { $0.1 > 0 }
            .sorted { $0.1 > $1.1 }
            .map(\.0)
    }

    /// The action's name in the palette: as in the menus, with the chat it acts on.
    static func title(_ action: AppAction, app: AppModel) -> String {
        let chat = app.store.flatMap { store in app.currentChat.map { ChatFacts($0, in: store) } }
        let plain = action == .details ? (app.detailsShow ? "Hide Details" : "Show Details")
            : action == .recordCall && app.root.recordings.isRecording ? "Stop Recording"
            : action == .unreadOnly ? (app.root.chatPrefs.unreadOnly ? "Show All Bots" : "Show Unread Only") : action.title(for: chat)
        guard let name = chat?.name else { return plain }
        switch action {
        case .botSettings: return chat?.isGroup == true ? "Edit \(name)…" : "\(name) Settings…"
        case .hideChat where chat?.isHidden == true: return "Show \(name) in List"
        case .markUnread: return chat?.isUnread == true ? "Mark \(name) as Read" : "Mark \(name) as Unread"
        case .brain: return "Change Brain of \(name)…"
        case .openWindow: return "Open \(name) in New Window"
        case .sideQuestion: return "Ask \(name) on the Side…"
        case .compact: return "Compact \(name)'s Session"
        case .freshSession: return "Start a Fresh Session With \(name)"
        case .focusMessage: return "Write a Message to \(name)"
        // "Pin Ada", "Snooze Ada…"
        case .pinChat, .muteChat, .hideChat, .snoozeChat, .renameChat, .duplicateBot, .stop:
            return plain.hasSuffix("…") ? "\(plain.dropLast()) \(name)…" : "\(plain) \(name)"
        default: return plain
        }
    }

    static func tint(_ action: AppAction) -> Color {
        switch action {
        case .inbox, .files, .usage, .newBot: AcornColor.accent
        case .addMail: AcornColor.sky
        case .routines, .reconnect, .lock, .pages, .sideQuestion: AcornColor.sky
        case .tasks, .background, .freshSession: AcornColor.accent
        case .connections, .brain, .theme, .meetings, .joinCall: AcornColor.plum
        case .recordCall: AcornColor.rust
        case .secrets, .nextUnread: AcornColor.amber
        case .stop: AcornColor.rust
        case .voice, .dictate, .readAloud, .moreEffort, .lessEffort: AcornColor.moss
        default: AcornColor.inkSecondary
        }
    }

    /// Prefix and word matches beat fuzzy subsequence matches.
    static func score(_ q: String, in text: String) -> Int {
        if text.hasPrefix(q) { return 100 }
        if text.contains(" " + q) { return 80 }
        if text.contains(q) { return 60 }
        var i = text.startIndex
        for ch in q {
            guard let found = text[i...].firstIndex(of: ch) else { return 0 }
            i = text.index(after: found)
        }
        return 20
    }

    var body: some View {
        let items = filtered
        ZStack(alignment: .top) {
            Color.black.opacity(0.18).ignoresSafeArea().onTapGesture { close() }
            VStack(spacing: 0) {
                HStack(spacing: 10) {
                    Image(systemName: "magnifyingglass").font(.system(size: 16)).foregroundStyle(AcornColor.inkTertiary)
                    TextField(messagesOnly ? "Search all messages" : "Search bots, actions and messages", text: $query)
                        .textFieldStyle(.plain)
                        .font(.system(size: 17))
                        .focused($focused)
                        .onSubmit { run(items) }
                        .onKeyPress(.downArrow) { index = min(index + 1, max(0, items.count - 1)); return .handled }
                        .onKeyPress(.upArrow) { index = max(index - 1, 0); return .handled }
                        .onKeyPress(.escape) { close(); return .handled }
                }
                .padding(.horizontal, 16).padding(.vertical, 14)
                Divider()
                ScrollViewReader { proxy in
                    ScrollView {
                        LazyVStack(spacing: 2) {
                            ForEach(Array(items.enumerated()), id: \.element.id) { i, c in
                                if c.hit != nil, i == 0 || items[i - 1].hit == nil {
                                    sectionHeader("Messages")
                                }
                                if c.isSetting, i == 0 || !items[i - 1].isSetting {
                                    sectionHeader("Settings")
                                }
                                Group {
                                    if let hit = c.hit { hitRow(c, hit: hit, selected: i == index) } else { row(c, selected: i == index) }
                                }
                                .id(c.id)
                                .onTapGesture { index = i; run(items) }
                                .readsAsButton { index = i; run(items) }
                                .accessibilityAddTraits(i == index ? .isSelected : [])
                            }
                            if items.isEmpty {
                                Text(emptyText).font(.acornCallout).foregroundStyle(AcornColor.inkTertiary).padding(20)
                            }
                        }
                        .padding(6)
                    }
                    .frame(maxHeight: 380)
                    .onChange(of: index) { _, i in if items.indices.contains(i) { proxy.scrollTo(items[i].id); Speak.now(items[i].spoken) } }
                }
                Divider()
                HStack(spacing: 14) {
                    hint("↑↓", "Move"); hint("↩", "Open"); hint("esc", "Close")
                    Spacer()
                }
                .padding(.horizontal, 14).padding(.vertical, 8)
            }
            .frame(maxWidth: 600)
            .acornFloating(radius: Radius.panel)
            // In a small window the palette keeps a margin on every side; the
            // list gives up rows before the panel leaves the window.
            .padding(.horizontal, 32)
            .padding(.top, 90).padding(.bottom, 32)
        }
        .onAppear {
            index = 0
            // The composer usually holds the keyboard; it must let go first.
            #if os(macOS)
            NSApp.keyWindow?.makeFirstResponder(nil)
            #else
            UIApplication.shared.sendAction(#selector(UIResponder.resignFirstResponder), to: nil, from: nil, for: nil)
            #endif
            DispatchQueue.main.async { focused = true }
        }
        #if os(macOS)
        .onExitCommand { close() }
        #endif
        .onChange(of: query) { index = 0 }
        .task(id: query) { await searchMessages() }
    }

    private var emptyText: String {
        if messagesOnly {
            if SearchQuery(query).isEmpty { return "Type to search the messages of all bots" }
            return searching ? "Searching…" : "No messages found"
        }
        return searching ? "Searching…" : "No results"
    }

    /// Asks the server for messages after a short pause in typing.
    private func searchMessages() async {
        let text = query
        guard !SearchQuery(text).isEmpty else {
            hits = []
            return
        }
        try? await Task.sleep(for: .milliseconds(200))
        guard !Task.isCancelled else { return }
        searching = true
        defer { searching = false }
        if let page = try? await store.api.search(text, limit: messagesOnly ? 40 : 8), text == query {
            hits = page.hits
        }
    }

    private func sectionHeader(_ title: String) -> some View {
        Text(title).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, 10).padding(.top, 8).padding(.bottom, 2)
    }

    func hitRow(_ c: PaletteCommand, hit: SearchHit, selected: Bool) -> some View {
        HStack(alignment: .top, spacing: 10) {
            if case .blob(let a) = c.icon { BlobView(avatar: a, animated: false).frame(width: 24, height: 24) }
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 6) {
                    Text(c.title).font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.ink)
                    Text(Self.who(hit)).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                    Spacer(minLength: 4)
                    Text(hit.createdAt, format: .relative(presentation: .named)).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
                }
                Text(SearchMarks.snippet(hit)).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).lineLimit(2)
            }
        }
        .padding(.horizontal, 10).padding(.vertical, 7)
        .background(selected ? AcornColor.accentSoft : .clear, in: RoundedRectangle(cornerRadius: Radius.s, style: .continuous))
        .contentShape(Rectangle())
    }

    /// Who wrote a found message, in a few words.
    static func who(_ hit: SearchHit) -> String {
        switch hit.kind {
        case .userMessage: "You"
        case .toolCall: "Tool call"
        case .routineRun: "Routine"
        case .botMessage: "Bot message"
        case .files: "Sent files"
        case .page: "Page"
        default: "Answer"
        }
    }

    func row(_ c: PaletteCommand, selected: Bool) -> some View {
        HStack(spacing: 10) {
            switch c.icon {
            case .blob(let a): BlobView(avatar: a, animated: false).frame(width: 24, height: 24)
            case .group(let g): GroupAvatar(group: g, size: 24)
            case .symbol(let s, let tint):
                SymbolTile(s, tint: tint, size: 24)
            }
            Text(c.title).font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink)
            if let s = c.subtitle { Text(s).font(.acornCallout).foregroundStyle(AcornColor.inkTertiary).lineLimit(1) }
            Spacer()
            if let k = c.shortcut { KeyCap(k) }
        }
        .padding(.horizontal, 10).padding(.vertical, 7)
        .background(selected ? AcornColor.accentSoft : .clear, in: RoundedRectangle(cornerRadius: Radius.s, style: .continuous))
        .contentShape(Rectangle())
    }

    func hint(_ key: String, _ label: String) -> some View {
        HStack(spacing: 4) { KeyCap(key); Text(label).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary) }
    }

    func run(_ items: [PaletteCommand]) {
        guard items.indices.contains(index) else { return }
        let c = items[index]
        close()
        c.run()
    }

    func close() {
        app.showsCommandPalette = false
        app.paletteMessagesOnly = false
        if app.selectedBot != nil { app.composerFocusToken += 1 }
    }
}

#if os(macOS)
// MARK: - Keyboard shortcuts

/// Runs the app's own shortcuts straight from the key press.
///
/// SwiftUI refreshes menu items lazily (seen on macOS 26: until the menu bar
/// was opened, the Bot menu stayed disabled after a bot was selected and a
/// new bot was missing from Go). A shortcut that goes through a stale menu
/// item does nothing. So the main window handles these keys itself, from the
/// live app model; the menu items stay for discovery and for the mouse.
@MainActor
public enum MacShortcuts {
    private static var monitor: Any?
    private static var typeAheadStarted = Date.distantPast

    private static var numbersTimer: Task<Void, Never>?

    public static func install(app: AppModel) {
        guard monitor == nil else { return }
        monitor = NSEvent.addLocalMonitorForEvents(matching: [.keyDown, .flagsChanged]) { event in
            MainActor.assumeIsolated {
                if event.type == .flagsChanged { flagsChanged(event.modifierFlags, app: app); return false }
                return handle(event, app: app)
            } ? nil : event
        }
        // ⌘⇥ to another app: the release of ⌘ goes there.
        NotificationCenter.default.addObserver(forName: NSApplication.didResignActiveNotification, object: nil, queue: .main) { _ in
            MainActor.assumeIsolated { flagsChanged([], app: app) }
        }
    }

    /// ⌘ alone is held: the order of the list stands still at once, and a
    /// moment later the rows show their numbers.
    public static func flagsChanged(_ flags: NSEvent.ModifierFlags, app: AppModel) {
        let mods = flags.intersection([.command, .shift, .option, .control])
        numbersTimer?.cancel()
        guard mods == .command, app.store != nil, !app.isOnboarding, !app.isLocked else { app.commandKey(isDown: false); return }
        app.commandKey(isDown: true)
        numbersTimer = Task {
            try? await Task.sleep(for: .milliseconds(250))
            if !Task.isCancelled { app.showsChatNumbers = true }
        }
    }

    /// True when the key was one of ours and has been handled.
    @discardableResult
    public static func handle(_ event: NSEvent, app: AppModel, in keyWindow: NSWindow? = NSApp.keyWindow) -> Bool {
        guard app.store != nil, !app.isOnboarding, !app.isLocked, let window = keyWindow else { return false }
        let mods = event.modifierFlags.intersection([.command, .shift, .option, .control])
        let combo = combo(keyCode: event.keyCode, characters: event.charactersIgnoringModifiers, flags: mods)
        // Also in a sheet and in Settings: ⌘Z takes back what the toast
        // offers, unless the text being typed has something to undo.
        if combo == KeyCombo("z", .command), app.undo?.run != nil, (window.firstResponder as? NSTextView)?.undoManager?.canUndo != true {
            app.runUndo()
            return true
        }
        // The text size also in Settings and in a page's window. Not over a
        // sheet: the window is drawn again, and what was typed there would go.
        if window.sheetParent == nil, window.attachedSheet == nil, let combo, let action = AppAction.matching(combo),
           [.textLarger, .textSmaller, .textNormal].contains(action) {
            return (ChatWindow.model(for: window) ?? app).perform(action)
        }
        // Only in the main window and in a chat's own window; a sheet or the
        // Settings window keeps its keys.
        guard window.sheetParent == nil, window.attachedSheet == nil else { return false }
        let own = ChatWindow.model(for: window)
        guard own != nil || window.identifier?.rawValue.hasPrefix("main") == true else { return false }
        let model = own ?? app
        if sendsMessage(event, window: window, app: model) || escapes(event, mods: mods, window: window, app: model) { return true }
        if typeAhead(event, mods: mods, window: window, app: model) { return true }
        guard let combo else { return false }
        if combo.mods == .command, combo.key.count == 1, let i = Int(combo.key), i > 0 {
            let chats = app.visibleChats
            guard chats.indices.contains(i - 1) else { return false }
            app.open(chat: chats[i - 1].id)
            if own != nil { app.showMainWindow?() }
            return true
        }
        // ⌘C and the like: the numbers are not what the reader wants.
        numbersTimer?.cancel()
        app.showsChatNumbers = false
        guard let action = AppAction.matching(combo) else { return false }
        return model.perform(action)
    }

    /// The key press as a combination, or nil when it is plain typing.
    static func combo(keyCode: UInt16, characters: String?, flags: NSEvent.ModifierFlags) -> KeyCombo? {
        var mods: KeyCombo.Mods = []
        if flags.contains(.command) { mods.insert(.command) }
        if flags.contains(.shift) { mods.insert(.shift) }
        if flags.contains(.option) { mods.insert(.option) }
        if flags.contains(.control) { mods.insert(.control) }
        guard mods.contains(.command) || mods.contains(.control) else { return nil }
        switch keyCode {
        case 126: return KeyCombo("up", mods)
        case 125: return KeyCombo("down", mods)
        case 123: return KeyCombo("left", mods)
        case 124: return KeyCombo("right", mods)
        case 48: return KeyCombo("tab", mods)
        case 36, 76: return KeyCombo("return", mods)   // return and the keypad's enter
        case 51: return KeyCombo("delete", mods)
        case 49: return KeyCombo("space", mods)
        default:
            guard let key = characters?.lowercased(), !key.isEmpty else { return nil }
            return KeyCombo(key, mods)
        }
    }
}

extension MacShortcuts {
    /// With "⌘Return sends" the key belongs to the message while one is
    /// being written, also when an approval card in the thread has a button
    /// with the same key: a message must never allow something.
    static func sendsMessage(_ event: NSEvent, window: NSWindow, app: AppModel) -> Bool {
        let mods = event.modifierFlags.intersection([.command, .shift, .option, .control])
        guard SendKey.stored == .commandReturn, event.keyCode == 36 || event.keyCode == 76,
              mods == .command || mods == [.command, .option],
              app.composerHasDraft?() == true else { return false }
        guard let field = window.firstResponder as? ComposerNSTextView else { return app.composerSendFromComment?() ?? false }
        guard !field.hasMarkedText() else { return false }
        field.keyDown(with: event)
        return true
    }

    /// Esc with the keyboard somewhere else in the window (on the sidebar, on
    /// a message): the same as in the message field.
    static func escapes(_ event: NSEvent, mods: NSEvent.ModifierFlags, window: NSWindow, app: AppModel) -> Bool {
        guard event.keyCode == 53, mods.isEmpty, app.selectedBot != nil || app.selectedGroup != nil, !app.showsCommandPalette,
              (window.firstResponder as? NSText)?.isEditable != true, app.botSettings == nil else { return false }
        return app.composerEscape?() ?? false
    }

    /// A letter typed while a thread is open but the message field does not
    /// have the keyboard (after a click in the sidebar, or after a sheet
    /// closed) starts a message, as in a chat app. Without this the key is lost.
    static func typeAhead(_ event: NSEvent, mods: NSEvent.ModifierFlags, window: NSWindow, app: AppModel) -> Bool {
        guard mods.subtracting(.shift).isEmpty, app.selectedBot != nil, !app.showsCommandPalette,
              // A message whose text was clicked has the keyboard, but takes no letters.
              (window.firstResponder as? NSText)?.isEditable != true,
              let chars = event.characters, chars.count == 1, let scalar = chars.unicodeScalars.first,
              !CharacterSet.controlCharacters.contains(scalar), !CharacterSet.newlines.contains(scalar),
              !(0xF700...0xF8FF).contains(scalar.value)   // arrows and function keys
        else { return false }
        // A space on its own belongs to the list or button that has the keyboard.
        // Right after a letter it is part of the message: the field takes a moment to get the keyboard.
        let started = Date().timeIntervalSince(typeAheadStarted) < 1
        if chars == " " && !started { return false }
        typeAheadStarted = Date()
        app.composerTypeAhead += chars
        app.composerFocusToken += 1
        return true
    }
}

// MARK: - Menu bar extra

/// Menu bar: what waits for you, what runs, and the way to a quick message.
public struct MenuBarContent: View {
    @Environment(AppModel.self) private var app
    @Environment(\.openWindow) private var openWindow

    public init() {}

    public var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(spacing: 8) {
                AcornMark().frame(width: 22, height: 22)
                Text("Acorn").font(.acornHeadline)
                Spacer()
                if let store = app.store { ServerStatusBadge().environment(store) }
            }
            if let lock = app.system?.lock, lock.isLocked {
                AppLockScreen(lock: lock, isSmall: true).frame(height: 180)
            } else if let store = app.store {
                content(store).environment(store)
            } else {
                Text("Not connected to a server.").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
            }
            Divider()
            HStack {
                Button("Open Acorn") {
                    NSApp.activate()
                    openWindow(id: "main")
                }
                Spacer()
                Button("Quit") { NSApp.terminate(nil) }
            }
            .buttonStyle(.acornLink(.acornCallout, tint: AcornColor.inkSecondary))
        }
        .padding(14)
        .frame(width: 360)
        .background(AcornColor.canvas)
        .acornThemed()
    }

    @ViewBuilder
    func content(_ store: AcornStore) -> some View {
        let approvals = store.pendingApprovals
        if !approvals.isEmpty {
            Text("Needs you").acornSectionLabel()
            ScrollView {
                VStack(spacing: 8) {
                    ApprovalList(approvals: approvals, showsBot: true)
                }
            }
            .frame(maxHeight: 360)
        }
        let tasks = store.openTasks
        if !tasks.isEmpty {
            Text("Running").acornSectionLabel()
            VStack(spacing: 0) {
                ForEach(Array(tasks.prefix(4).enumerated()), id: \.element.id) { i, task in
                    if i > 0 { RowDivider(inset: 54) }
                    TaskRow(task: task, showsBot: true)
                        .simultaneousGesture(TapGesture().onEnded {
                            NSApp.activate()
                            openWindow(id: "main")
                        })
                }
            }
            .acornSurface()
            if tasks.count > 4 { Text("and \(tasks.count - 4) more").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary) }
        }
        MeetingMenuBarRows {
            NSApp.activate()
            openWindow(id: "main")
        }
        // The panel shows the answer too; a second field here did not.
        Button { QuickMessageCenter.shared.open(app) } label: {
            HStack(spacing: 8) {
                Image(systemName: AppAction.quickMessage.symbol).font(.system(size: 11, weight: .semibold)).foregroundStyle(AcornColor.accent)
                Text(AppAction.quickMessage.title).foregroundStyle(AcornColor.ink)
                Spacer(minLength: 8)
                if quickKey.setting.isOn { KeyCap(quickKey.setting.combo.display) }
            }
            .font(.acornCallout)
            .padding(.horizontal, 10).padding(.vertical, 8)
            .acornSurface(radius: Radius.m)
            .contentShape(Rectangle())
        }
        .buttonStyle(.acornTile(Radius.m))
        .disabled(store.bots.isEmpty)
        .accessibilityIdentifier("menubar.quick")
    }

    private var quickKey: QuickKey { QuickMessageCenter.shared.key }
}

/// The menu bar icon: a leaf, filled when something needs you.
public struct MenuBarLabel: View {
    @Environment(AppModel.self) private var app
    public init() {}
    public var body: some View {
        let hides = app.isLocked && app.system?.lock.hidesOutside == true
        let count = hides ? 0 : app.store?.pendingApprovals.count ?? 0
        Image(systemName: count > 0 ? "leaf.circle.fill" : "leaf")
            .symbolRenderingMode(.hierarchical)
            .accessibilityLabel(count > 0 ? "Acorn, \(count) approvals" : "Acorn")
    }
}
#endif
