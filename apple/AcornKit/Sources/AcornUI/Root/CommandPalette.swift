import SwiftUI
#if os(macOS)
import AppKit
#endif

struct PaletteCommand: Identifiable {
    var id: String
    var title: String
    var subtitle: String?
    var icon: PaletteIcon
    var shortcut: String?
    var keywords: String = ""
    /// A message found by search (drawn as a two-line row).
    var hit: SearchHit?
    /// "Show More": the palette stays.
    var staysOpen = false
    var run: () -> Void

    /// What VoiceOver says when the arrow keys reach it.
    var spoken: String {
        if let hit { return title + ", " + hit.snippet }
        return [title, subtitle].compactMap { $0 }.joined(separator: ", ")
    }

    /// All the words it is found by.
    var words: String { [title, subtitle ?? "", keywords].joined(separator: " ") }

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
    /// The row the keyboard is on; nil is the first one. Kept by its id: what
    /// the server finds later must not move the selection.
    @State private var selected: String?
    @State private var search = AppSearch()
    @FocusState private var focused: Bool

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
                list.append(PaletteCommand(id: "group-\(g.id)", title: g.name, subtitle: store.members(of: g).map(\.name).allOf,
                                           icon: .group(g),
                                           shortcut: numbers[g.id], keywords: ("group" as LocalizedStringResource).searchWords) { app.open(group: g.id) })
            }
        }
        for a in store.pendingApprovals.prefix(5) {
            list.append(PaletteCommand(id: "appr-\(a.id)", title: a.isPermission ? a.wish.prefix(1).uppercased() + a.wish.dropFirst() : a.title, subtitle: a.isQuestion ? String(localized: "\(store.bot(a.botId)?.name ?? String(localized: "Bot")) asks you")
                                           : a.isSecretRequest ? String(localized: "\(store.bot(a.botId)?.name ?? String(localized: "Bot")) needs a secret") : String(localized: "\(store.bot(a.botId)?.name ?? String(localized: "Bot")) needs your OK"),
                                       icon: .symbol("hand.raised.fill", AcornColor.amber)) { app.open(approval: a) })
        }
        for t in store.openTasks.prefix(8) {
            list.append(PaletteCommand(id: "task-\(t.id)", title: t.title, subtitle: "\(store.bot(t.botId)?.name ?? String(localized: "Bot")) · \(t.line)",
                                       icon: .symbol("square.stack.3d.up.fill", t.state.tint), keywords: ("background task" as LocalizedStringResource).searchWords) { app.open(task: t) })
        }
        for m in store.meetings.now.prefix(5) {
            list.append(PaletteCommand(id: "meeting-\(m.id)", title: m.shownTitle, subtitle: m.stateWords, icon: .symbol("person.wave.2.fill", m.state.tint),
                                       keywords: ("meeting call live" as LocalizedStringResource).searchWords) { app.open(meeting: m.id) })
        }
        let menu = MenuState(app: app)
        for action in AppAction.allCases where action != .palette && menu.enabled.contains(action) {
            list.append(PaletteCommand(id: action.rawValue, title: Self.title(action, menu), icon: .symbol(action.symbol, Self.tint(action)),
                                       shortcut: action.combo?.display, keywords: action.keywords) { app.perform(action) })
        }
        return list
    }

    /// The rows in one list, as the arrow keys walk through them.
    private var items: [PaletteCommand] {
        search.groups.flatMap { g -> [PaletteCommand] in
            guard g.hasMore else { return g.rows }
            return g.rows + [PaletteCommand(id: "more-" + g.kind.rawValue, title: String(localized: "Show More \(g.kind.title)"), icon: .symbol("ellipsis", AcornColor.inkSecondary), staysOpen: true) { narrow(to: g.kind) }]
        }
    }

    private func narrow(to kind: SearchKind?) {
        search.show(only: kind)
        selected = nil
        find()
    }

    private func find() { search.find(query, app: app, store: store, commands: commands) }

    /// The commands that match what is typed, the best one first. A match in
    /// the title counts more than one in the words around it.
    static func matching(_ query: String, in commands: [PaletteCommand]) -> [PaletteCommand] {
        let q = query.trimmingCharacters(in: .whitespaces)
        guard !q.isEmpty else { return commands }
        return commands
            .compactMap { c -> (command: PaletteCommand, score: Int)? in
                let title = FuzzyMatch.score(q, c.title).map { $0 + 20 }
                let words = FuzzyMatch.score(q, c.words)
                return [title, words].compactMap { $0 }.max().map { (c, $0) }
            }
            .sorted { $0.score > $1.score }
            .map(\.command)
    }

    /// The action's name in the palette: as in the menus, with the chat it acts on.
    static func title(_ action: AppAction, _ menu: MenuState) -> String {
        let chat = menu.chat, plain = menu.title(action)
        guard let name = chat?.name else { return plain }
        switch action {
        case .botSettings: return chat?.isGroup == true ? String(localized: "Edit \(name)…") : String(localized: "\(name) Settings…")
        case .hideChat where chat?.isHidden == true: return String(localized: "Show \(name) in List")
        case .markUnread: return chat?.isUnread == true ? String(localized: "Mark \(name) as Read") : String(localized: "Mark \(name) as Unread")
        case .brain: return String(localized: "Change Brain of \(name)…")
        case .openWindow: return String(localized: "Open \(name) in New Window")
        case .sideQuestion: return String(localized: "Ask \(name) on the Side…")
        case .compact: return String(localized: "Compact \(name)'s Session")
        case .freshSession: return String(localized: "Start a Fresh Session With \(name)")
        case .focusMessage: return String(localized: "Write a Message to \(name)")
        case .shareBot: return String(localized: "Share \(name) as a File…")
        // "Pin Ada", "Rename Ada…"
        case .pinChat, .muteChat, .hideChat, .renameChat, .duplicateBot, .exportChat, .stop:
            return plain.hasSuffix("…") ? "\(plain.dropLast()) \(name)…" : "\(plain) \(name)"
        default: return plain
        }
    }

    static func tint(_ action: AppAction) -> Color {
        switch action {
        case .inbox, .newBot, .freshSession: AcornColor.accent
        case .addMail, .reconnect, .lock, .sideQuestion: AcornColor.sky
        case .connections, .brain, .theme, .joinCall: AcornColor.plum
        case .secrets, .nextUnread: AcornColor.amber
        case .stop, .recordCall: AcornColor.rust
        case .voice, .dictate, .readAloud, .moreEffort, .lessEffort: AcornColor.moss
        default: action.page?.tint ?? AcornColor.inkSecondary
        }
    }

    var body: some View {
        let items = items
        let index = items.firstIndex { $0.id == selected } ?? 0
        // The heading of a group stands over its first row.
        let heads = Dictionary(search.groups.enumerated().compactMap { i, g in
            g.rows.first.flatMap { i == 0 && g.kind == .top ? nil : ($0.id, g.kind.title) }
        }, uniquingKeysWith: { a, _ in a })
        ZStack(alignment: .top) {
            Color.black.opacity(0.18).ignoresSafeArea().onTapGesture { close() }
            VStack(spacing: 0) {
                HStack(spacing: 10) {
                    Image(systemName: "magnifyingglass").font(.system(size: 16)).foregroundStyle(AcornColor.inkTertiary)
                    if let only = search.only, !app.paletteMessagesOnly {
                        Button { narrow(to: nil) } label: { Chip(only.title, icon: "xmark", isOn: true) }
                            .buttonStyle(.plain)
                            .accessibilityLabel("Search everything again")
                    }
                    TextField(search.only?.prompt ?? String(localized: "Search bots, pages, files, messages…"), text: $query)
                        .textFieldStyle(.plain)
                        .font(.system(size: 17))
                        .focused($focused)
                        .onSubmit { run(items, at: index) }
                        .onKeyPress(.downArrow) { move(to: index + 1, in: items) }
                        .onKeyPress(.upArrow) { move(to: index - 1, in: items) }
                        .onKeyPress(.escape) {
                            if search.only != nil, !app.paletteMessagesOnly { narrow(to: nil) } else { close() }
                            return .handled
                        }
                }
                .padding(.horizontal, 16).padding(.vertical, 14)
                Divider()
                ScrollViewReader { proxy in
                    ScrollView {
                        LazyVStack(spacing: 2) {
                            ForEach(Array(items.enumerated()), id: \.element.id) { i, c in
                                if let head = heads[c.id] { sectionHeader(head) }
                                Group {
                                    if let hit = c.hit { hitRow(c, hit: hit, selected: i == index) } else { row(c, selected: i == index) }
                                }
                                .id(c.id)
                                .onTapGesture { run(items, at: i) }
                                .readsAsButton { run(items, at: i) }
                                .accessibilityAddTraits(i == index ? .isSelected : [])
                            }
                            if let error = search.error {
                                ErrorMessageView(error).frame(maxWidth: .infinity, alignment: .leading).padding(10)
                            } else if items.isEmpty {
                                Text(emptyText).font(.acornCallout).foregroundStyle(AcornColor.inkTertiary).padding(20)
                            }
                            if let cut = search.groups.first(where: \.isCut) { SearchCutNote(count: cut.rows.count).padding(10) }
                            if search.isOffline { SearchOfflineNote().padding(10) }
                        }
                        .padding(6)
                    }
                    .frame(maxHeight: 380)
                    .onChange(of: selected) { _, id in
                        guard let c = items.first(where: { $0.id == id }) else { return }
                        proxy.scrollTo(c.id)
                        Speak.now(c.spoken)
                    }
                }
                Divider()
                HStack(spacing: 14) {
                    hint("↑↓", String(localized: "Move")); hint("↩", String(localized: "Open")); hint("esc", search.only != nil && !app.paletteMessagesOnly ? String(localized: "Back") : String(localized: "Close"))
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
            if app.paletteMessagesOnly { search.show(only: .messages) }
            find()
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
        .onChange(of: query) { selected = nil; find() }
        .task(id: [query, search.only?.rawValue]) { await search.ask(app: app, store: store) { commands } }
    }

    private var emptyText: String {
        if let only = search.only, SearchQuery(query).isEmpty { return only == .messages ? String(localized: "Type to search the messages of all bots") : String(localized: "Type to search") }
        return search.searching ? String(localized: "Searching…") : search.only == .messages ? String(localized: "No messages found") : String(localized: "No results")
    }

    private func move(to i: Int, in items: [PaletteCommand]) -> KeyPress.Result {
        if !items.isEmpty { selected = items[min(max(i, 0), items.count - 1)].id }
        return .handled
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
        case .userMessage: String(localized: "You")
        case .toolCall: String(localized: "Tool call")
        case .routineRun: String(localized: "Routine")
        case .botMessage: String(localized: "Bot message")
        case .files: String(localized: "Sent files")
        case .page: String(localized: "Page")
        default: String(localized: "Answer")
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
            Text(c.title).font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink).lineLimit(2).layoutPriority(1)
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

    func run(_ items: [PaletteCommand], at index: Int) {
        guard items.indices.contains(index) else { return }
        let c = items[index]
        if !c.staysOpen { close() }
        c.run()
    }

    func close() {
        app.showsCommandPalette = false
        app.paletteMessagesOnly = false
        if app.currentChat != nil { app.composerFocusToken += 1 }
    }
}
