import SwiftUI

// The menus of Acorn, in one place. What stands in which menu, what an item is
// called and which symbol it has is said once, here; the menu bar, the menu of
// a chat, the command palette and the list of shortcuts all read it. An item
// can run when `AppModel.canPerform` says so, and only that decides what is
// grey. `MenuTests` fails when an action has no place or two of them.

// MARK: - Which action stands where

/// The menus of the menu bar, top to bottom; each inner list is one group.
public enum AppMenu: String, CaseIterable, Sendable {
    case app = "Acorn", file = "File", find = "Find", view = "View", go = "Go", message = "Message", bot = "Bot", approvals = "Approvals"

    public var groups: [[AppAction]] {
        switch self {
        case .app: [[.settings, .lock], [.whatsNew, .shortcuts, .feedback]]
        case .file: [[.newBot, .newGroup, .importBot, .quickMessage], [.joinCall, .recordCall], [.openWindow]]
        case .find: [[.find, .findNext, .findPrevious], [.searchMessages]]
        case .view: [[.sidebar, .details, .unreadOnly], [.toolCalls, .theme], [.textLarger, .textSmaller, .textNormal], [.reconnect]]
        case .go: [[.back, .forward], [.palette], [.inbox, .routines, .meetings, .tasks, .files, .pages, .skills, .usage], [.connections, .secrets],
                   [.nextBot, .previousBot, .nextUnread]]
        case .message: [[.focusMessage, .reply], [.attach, .captureWindow, .captureArea], [.dictate, .voice],
                        [.previousQuestion, .nextQuestion], [.copyAnswer, .readAloud], [.editQueued, .steerQueued, .sendQueuedNow]]
        case .bot: [[.botSettings, .memory, .openWork], [.brain, .moreEffort, .lessEffort], [.sideQuestion, .compact, .freshSession, .stop],
                    [.markUnread, .pinChat, .muteChat, .hideChat], [.renameChat, .duplicateBot, .shareBot, .exportChat]]
        // The buttons on an approval card. They are keys, not menu items.
        case .approvals: [[.approve, .allowAlways, .deny, .denyWithNote]]
        }
    }

    public var actions: [AppAction] { groups.flatMap { $0 } }

    /// Actions with a key but no menu item: done once in a while, and found by
    /// name with the command palette and on their own page.
    static let paletteOnly: [AppAction] = [.addMail]

    /// Everything of this menu with its key, for the list of shortcuts.
    public var shortcuts: [AppAction] { self == .app ? actions + Self.paletteOnly : actions }
}

// MARK: - Names and symbols

/// What the menu items of a chat depend on.
public struct ChatFacts: Equatable, Sendable {
    public var id: String
    public var name: String
    public var isGroup = false
    public var isPinned = false
    public var isMuted = false
    public var isHidden = false
    public var isUnread = false

    @MainActor init(_ chat: ChatEntry, in store: AcornStore) {
        id = chat.id
        name = chat.name
        if case .group = chat { isGroup = true }
        isPinned = store.chatList.isPinned(chat.id)
        isMuted = store.isMuted(chat.id)
        isHidden = store.chatList.place(chat.id).hidden
        isUnread = chat.unreadCount > 0 || store.keepsUnread(thread: chat.threadId)
    }
}

extension AppAction {
    /// The name of the action as a menu item: what a click will do to this chat now.
    public func title(for chat: ChatFacts?) -> String {
        switch self {
        case .pinChat: chat?.isPinned == true ? String(localized: "Unpin") : String(localized: "Pin")
        case .muteChat: chat?.isMuted == true ? String(localized: "Unmute") : String(localized: "Mute")
        case .hideChat: chat?.isHidden == true ? String(localized: "Show in List") : String(localized: "Hide")
        case .markUnread: chat?.isUnread == true ? String(localized: "Mark as Read") : String(localized: "Mark as Unread")
        case .botSettings where chat?.isGroup == true: String(localized: "Edit Group…")
        default: title
        }
    }

    /// Its symbol there: an outline, and the one for the way back.
    public func symbol(for chat: ChatFacts?) -> String {
        switch self {
        case .pinChat where chat?.isPinned == true: "pin.slash"
        case .muteChat where chat?.isMuted == true: "bell"
        case .hideChat where chat?.isHidden == true: "eye"
        case .markUnread where chat?.isUnread == true: "envelope.open"
        case .botSettings where chat?.isGroup == true: "person.2.badge.gearshape"
        default: outline
        }
    }

    /// The symbol as menus draw it. The palette has the filled ones.
    public var outline: String { symbol.hasSuffix(".fill") ? String(symbol.dropLast(5)) : symbol }
}

// MARK: - What the menu bar needs to know

/// The state of the front window, for the menu bar. The window publishes it
/// as a focused scene value: that is the channel SwiftUI updates menus from.
/// Reading the app model inside `Commands` left a stale bot list and stale
/// grey items.
public struct MenuState: Equatable, Sendable {
    public struct BotEntry: Equatable, Identifiable, Sendable {
        public var id: String
        public var name: String
    }
    public var bots: [BotEntry] = []
    /// The open chat.
    public var chat: ChatFacts?
    /// What can run now: the same answer the keys and the palette get.
    public var enabled: Set<AppAction> = []
    /// Parts of Acorn that are turned off.
    public var off: Set<Feature> = []
    public var showsDetails = true
    public var showsSidebar = true
    public var unreadOnly = false
    public var isRecording = false

    public init() {}

    @MainActor init(app: AppModel) {
        let list = app.root
        bots = list.visibleChats.prefix(9).map { .init(id: $0.id, name: $0.name) }
        chat = app.store.flatMap { store in app.currentChat.map { ChatFacts($0, in: store) } }
        enabled = Set(AppAction.allCases.filter(app.canPerform))
        off = Set(Feature.allCases.filter { app.store?.has($0) == false })
        showsDetails = app.detailsShow
        showsSidebar = list.showsSidebar
        unreadOnly = list.chatPrefs.unreadOnly
        isRecording = list.recordings.isRecording
    }

    public func title(_ action: AppAction) -> String {
        switch action {
        case .details: showsDetails ? String(localized: "Hide Details") : String(localized: "Show Details")
        case .sidebar: showsSidebar ? String(localized: "Hide Sidebar") : String(localized: "Show Sidebar")
        case .unreadOnly: unreadOnly ? String(localized: "Show All Bots") : String(localized: "Show Unread Only")
        case .recordCall where isRecording: String(localized: "Stop Recording")
        default: action.title(for: chat)
        }
    }
}

extension AppModel {
    /// There is a sidebar and room for the details beside the chat.
    var hasPanel: Bool { isWide && panelFits }

    /// The details stand beside the chat now.
    var detailsShow: Bool { hasPanel && showsSidePanel }

    /// An item of the menu bar can run. When no window of the app is in
    /// front, only what needs none.
    func allowsInMenu(_ action: AppAction, _ menu: MenuState?) -> Bool {
        // Behind the lock screen nothing works, and no menu says more than its name.
        if isLocked { return false }
        if let menu { return menu.enabled.contains(action) }
        return [.settings, .feedback, .whatsNew, .lock].contains(action) && canPerform(action)
    }
}

extension MenuState {
    /// The iPad's menu bar gets no focused values from a window without a
    /// focused view (seen on iPadOS 26.5: every item stayed grey), so there
    /// the app model brings the state.
    @MainActor static func current(_ focused: MenuState?, app: AppModel) -> MenuState? {
        #if os(iOS)
        focused ?? app.menuState
        #else
        focused
        #endif
    }
}

extension FocusedValues {
    @Entry public var acornMenu: MenuState?
}

extension View {
    /// Tells the menu bar about this window. A view of its own, so that what
    /// the menus depend on (a bot starts to work, a message waits) does not
    /// draw the window again.
    func publishesMenuState(_ app: AppModel) -> some View {
        modifier(PublishesMenuState(app: app))
    }
}

private struct PublishesMenuState: ViewModifier {
    var app: AppModel

    func body(content: Content) -> some View {
        let state = MenuState(app: app)
        #if os(iOS)
        content.onChange(of: state, initial: true) { app.menuState = $1 }
        #else
        content.focusedSceneValue(\.acornMenu, state)
        #endif
    }
}

// MARK: - The menu bar

/// Menu bar commands and keyboard shortcuts for the Mac and the iPad.
public struct AcornCommands: Commands {
    var app: AppModel

    public init(app: AppModel) { self.app = app }

    public var body: some Commands {
        CommandGroup(replacing: .appSettings) { LockableItems(app: app) }
        CommandGroup(replacing: .newItem) { MenuGroups(app: app, menu: .file) }
        CommandGroup(after: .pasteboard) {
            Divider()
            Menu("Find") { MenuGroups(app: app, menu: .find) }
        }
        CommandGroup(replacing: .sidebar) { ViewItems(app: app) }
        CommandMenu(AppMenu.go.title) {
            MenuGroups(app: app, menu: .go)
            BotList(app: app)
        }
        CommandMenu(AppMenu.message.title) { MessageItems(app: app) }
        CommandMenu(AppMenu.bot.title) {
            MenuGroups(app: app, menu: .bot)
            Divider()
            DeleteChatItem(app: app)
        }
        #if os(macOS)
        CommandGroup(replacing: .help) { MenuItems(app: app, actions: [.whatsNew, .shortcuts, .feedback]) }
        #endif
    }
}

/// The groups of a menu, with a line between them.
private struct MenuGroups: View {
    @FocusedValue(\.acornMenu) private var focused
    var app: AppModel
    var menu: AppMenu

    var body: some View {
        let state = MenuState.current(focused, app: app)
        ForEach(Array(menu.groups.filter { $0.contains { $0.isInMenus(state) } }.enumerated()), id: \.offset) { i, actions in
            if i > 0 { Divider() }
            MenuItems(app: app, actions: actions)
        }
    }
}

private extension AppAction {
    /// An action of a feature that is off is no gray item: it is not there.
    func isInMenus(_ menu: MenuState?) -> Bool {
        guard worksHere else { return false }
        guard let feature, let menu, menu.off.contains(feature) else { return true }
        return menu.enabled.contains(self)
    }
}

/// Menu items for actions. The menu state decides what is enabled; the
/// action itself checks again when it runs.
private struct MenuItems: View {
    var app: AppModel
    var actions: [AppAction]
    @FocusedValue(\.acornMenu) private var focused
    @AppStorage(CustomShortcuts.key) private var custom = CustomShortcuts()

    var body: some View {
        let menu = MenuState.current(focused, app: app)
        ForEach(actions.filter { $0.isInMenus(menu) }) { action in
            Button(menu?.title(action) ?? action.title(for: nil)) { app.performFromMenu(action) }
                .keyboardShortcut(custom.combo(for: action)?.keyboardShortcut)
                .disabled(!app.allowsInMenu(action, menu))
        }
    }
}

/// Settings, and the lock for who uses it.
private struct LockableItems: View {
    var app: AppModel
    var body: some View {
        MenuItems(app: app, actions: [.settings])
        if app.system?.lock.settings.isOn == true { MenuItems(app: app, actions: [.lock]) }
    }
}

/// Things with more than two states show what they are, not "change it".
private struct ViewItems: View {
    var app: AppModel
    @AppStorage(AcornTheme.key) private var theme: AcornTheme = .acorn
    @AppStorage(ThreadDisplay.key) private var display = ThreadDisplay()

    var body: some View {
        ForEach(Array(AppMenu.view.groups.enumerated()), id: \.offset) { i, actions in
            if i > 0 { Divider() }
            if actions.contains(.theme) {
                Menu("Tool Calls") {
                    Picker("Tool Calls", selection: $display.toolCalls) {
                        ForEach(ThreadDisplay.ToolCalls.allCases) { Text($0.title).tag($0) }
                    }
                    .pickerStyle(.inline).labelsHidden()
                    Divider()
                    MenuItems(app: app, actions: [.toolCalls])
                }
                Menu("Theme") {
                    Picker("Theme", selection: $theme) {
                        ForEach(AcornTheme.allCases) { Text($0.title).tag($0) }
                    }
                    .pickerStyle(.inline).labelsHidden()
                    Divider()
                    MenuItems(app: app, actions: [.theme])
                }
            } else {
                MenuItems(app: app, actions: actions)
            }
        }
    }
}

/// What is done with waiting messages stands in a menu of its own: most of
/// the time none waits.
private struct MessageItems: View {
    var app: AppModel
    var body: some View {
        ForEach(Array(AppMenu.message.groups.enumerated()), id: \.offset) { i, actions in
            if i > 0 { Divider() }
            if actions.contains(.editQueued) {
                Menu("Queued Messages") { MenuItems(app: app, actions: actions) }
            } else {
                MenuItems(app: app, actions: actions)
            }
        }
    }
}

private struct BotList: View {
    var app: AppModel
    @FocusedValue(\.acornMenu) private var focused

    var body: some View {
        let bots = app.isLocked ? [] : MenuState.current(focused, app: app)?.bots ?? []
        if !bots.isEmpty { Divider() }
        ForEach(Array(bots.prefix(9).enumerated()), id: \.element.id) { i, bot in
            Button(bot.name) { app.openFromMenu(chat: bot.id) }.keyboardShortcut(KeyEquivalent(Character("\(i + 1)")), modifiers: .command)
        }
    }
}

/// Without a key: ⌘⌫ denies an approval.
private struct DeleteChatItem: View {
    var app: AppModel
    @FocusedValue(\.acornMenu) private var focused

    var body: some View {
        let chat = app.isLocked ? nil : MenuState.current(focused, app: app)?.chat
        Button(chat?.isGroup == true ? "Delete Group" : "Delete Bot", role: .destructive) {
            if let chat = app.store?.chat(chat?.id) { app.requestDelete(chat) }
        }
        .disabled(chat == nil || app.store?.maySetUp == false)
    }
}

// MARK: - The menu of one chat

/// What can be done with a chat: for its row on the Mac and the iPhone and
/// for its title. From what it is, over its place in the list, to its end.
struct ChatMenuItems: View {
    var chat: ChatEntry
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store

    var body: some View {
        #if os(macOS)
        if app.windowChat == nil { item(.openWindow) }
        #endif
        if store.maySetUp {
            item(.botSettings)
            Divider()
        }
        item(.markUnread)
        item(.pinChat)
        item(.muteChat)
        Divider()
        MoveChatMenu(chat: chat)
        item(.hideChat)
        Divider()
        if case .bot = chat {
            item(.freshSession)
            if store.maySetUp {
                item(.duplicateBot)
                item(.shareBot)
            }
        }
        item(.exportChat)
        if store.maySetUp {
            Divider()
            Button("Delete", systemImage: "trash", role: .destructive) { app.requestDelete(chat) }
        }
    }

    private func item(_ action: AppAction) -> some View {
        let facts = ChatFacts(chat, in: store)
        return Button(action.title(for: facts), systemImage: action.symbol(for: facts)) { app.perform(action, on: chat) }
    }
}

/// Where the chat stands in the list: among the pins, or in a section.
private struct MoveChatMenu: View {
    var chat: ChatEntry
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store

    var body: some View {
        let list = store.chatList
        let pinned = list.isPinned(chat.id), section = list.place(chat.id).sectionId
        Menu("Move", systemImage: "folder") {
            if pinned, list.pins.count > 1 {
                Button("Move Left", systemImage: "arrow.left") { app.movePin(chat.id, by: -1) }.disabled(list.pins.first == chat.id)
                Button("Move Right", systemImage: "arrow.right") { app.movePin(chat.id, by: 1) }.disabled(list.pins.last == chat.id)
                Divider()
            }
            ForEach(list.sections) { s in
                Toggle(s.name, isOn: Binding(get: { section == s.id && !pinned }, set: { on in app.move(chat.id, toSection: on ? s.id : nil) }))
            }
            if section != nil { Button("No Section") { app.move(chat.id, toSection: nil) } }
            Divider()
            Button("New Section…", systemImage: "folder.badge.plus") { app.namingSection = .new(chatId: chat.id) }
        }
    }
}
