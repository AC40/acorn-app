import AcornBlob
import SwiftUI

/// The app's root: onboarding or the main UI for the platform.
public struct AcornRootView: View {
    @Environment(AppModel.self) private var app
    @Environment(\.scenePhase) private var scenePhase
    @AppStorage("appearance") private var appearance: AppearanceMode = .system

    public init() {}

    public var body: some View {
        Group {
            if app.isOnboarding || app.store == nil {
                OnboardingView()
                    #if os(macOS)
                    .frame(minWidth: 640, minHeight: 600)
                    #endif
            } else if let store = app.store {
                main(store)
                    .environment(store)
            }
        }
        .sheet(isPresented: Bindable(app).showsFeedback) { FeedbackSheet().environment(app) }
        .acornThemed()
        .preferredColorScheme(appearance.colorScheme)
        #if os(iOS)
        .onOpenURL { app.handle(url: $0) } // the Mac app takes links in its app delegate
        #endif
        .onChange(of: scenePhase) { _, phase in
            switch phase {
            case .active: app.store?.reconnectNow()
            case .background: app.saveCache()
            default: break
            }
        }
        #if os(macOS)
        // A Mac app that quits never goes to the background: save here too.
        .onReceive(NotificationCenter.default.publisher(for: NSApplication.willTerminateNotification)) { _ in app.saveCache() }
        #endif
    }

    @ViewBuilder
    private func main(_ store: AcornStore) -> some View {
        Group {
            #if os(macOS)
            MacMainView()
            #else
            PhoneMainView()
            #endif
        }
        .onChange(of: store.bots.map(\.id)) { old, new in app.botsChanged(from: old, to: new) }
        .onChange(of: store.groups.map(\.id)) { _, new in app.groupsChanged(to: new) }
    }
}

// MARK: - Shared chrome

/// Error toast + offline banner around the main content.
struct MainChrome<Content: View>: View {
    @Environment(AcornStore.self) private var store
    /// A page with a large title: its scroll view stays the topmost one, or
    /// the title lies over the banner.
    var underTitle = false
    @ViewBuilder var content: Content

    private var banner: some View { ConnectionBanner(state: store.streamState) { store.reconnectNow() } }

    var body: some View {
        @Bindable var store = store
        Group {
            if underTitle {
                content.safeAreaInset(edge: .top, spacing: 0) { banner }
            } else {
                VStack(spacing: 0) {
                    banner
                    #if os(macOS)
                    MeetingStrips()
                    #endif
                    content
                }
                // With a bar on top the page no longer reaches under the title bar.
                .background(AcornColor.canvas.ignoresSafeArea())
            }
        }
        .overlay(alignment: .top) {
            // The transition sets its own curves; this only makes it run.
            ErrorToast(error: $store.lastError).animation(Motion.enter, value: store.lastError)
        }
        // The offline banner opens in place and pushes the content down.
        .animation(Motion.gentle(Motion.standard), value: store.streamState)
    }
}

#if os(macOS)
// MARK: - Mac

/// Sidebar · thread · inspector.
public struct MacMainView: View {
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @State private var columns = NavigationSplitViewVisibility.all
    /// The inspector needs room next to the sidebar and a readable thread.
    /// In a narrower window it would push both out of the window.
    @State private var windowSize = CGSize(width: 1240, height: 820)
    private var windowWidth: CGFloat { windowSize.width }
    private var inspectorFits: Bool { windowWidth >= 1040 }
    /// For the title of a chat: the window without the sidebar and the buttons beside it.
    private var titleRoom: CGFloat { max(120, windowWidth - 400) }
    /// The faces of a group stand beside its title: not where they would reach the panel or the buttons.
    private func facesFit(_ count: Int) -> Bool { windowWidth - 270 - (showsPanel ? 370 : 120) >= 400 + CGFloat(count) * 18 }
    /// A task's thread is wider than the details.
    private var taskFits: Bool { windowWidth >= 1140 }
    /// Below this the sidebar hides itself, so that a page keeps a readable
    /// width in a window tiled to half a screen. It comes back when there is
    /// room again, unless the reader hid it.
    private static let sidebarFitsFrom: CGFloat = 900
    /// The reader can still open the sidebar in a narrower window. Both columns
    /// then share it: the two minimums together are never more than the
    /// smallest window (640), or the split view slides out of it at both sides.
    nonisolated static let sidebarMinWidth: CGFloat = 220
    nonisolated static let pageMinWidth: CGFloat = 400
    /// The system's distance around the sidebar's glass, on top of its width.
    nonisolated static let sidebarMargin: CGFloat = 8
    /// The widest sidebar that leaves the page its minimum.
    nonisolated static func sidebarMaxWidth(window: CGFloat) -> CGFloat { min(340, max(sidebarMinWidth, window - pageMinWidth - sidebarMargin)) }
    private var showsPanel: Bool { app.panel != nil ? taskFits : app.showsInspector && hasDetails && inspectorFits }
    @State private var panelEcho = PanelEcho()
    @State private var sidebarAutoHidden = false

    public init() {}

    @Environment(\.acornFlatChrome) private var flatChrome
    @Environment(\.openSettings) private var openSettings
    @Environment(\.openWindow) private var openWindow

    public var body: some View {
        @Bindable var app = app
        Group {
            if flatChrome {
                flatLayout
            } else {
                NavigationSplitView(columnVisibility: $columns) {
                    Sidebar()
                        .navigationSplitViewColumnWidth(min: Self.sidebarMinWidth, ideal: min(260, Self.sidebarMaxWidth(window: windowWidth)),
                                                        max: Self.sidebarMaxWidth(window: windowWidth))
                } detail: {
                    MainChrome {
                        detail
                    }
                    // The column's own minimum, whatever a page asks for: a
                    // page that wants more would push the sidebar out of the
                    // window. The same for the height: the whole window, with
                    // its sidebar, slid up under the title bar.
                    .frame(minWidth: Self.pageMinWidth, maxWidth: .infinity, maxHeight: .infinity)
                }
            }
        }
        // The window is the canvas colour all the way up: without this the
        // toolbar band is the system window colour, which takes a tint from
        // the desktop picture and does not match the pages below it.
        .acornWindowBackground()
        // The width of the window itself: a split view that does not fit
        // reports its own, too wide, size to SwiftUI.
        .background { WindowSizeReader { size in if abs(size.width - windowSize.width) > 0.5 || abs(size.height - windowSize.height) > 0.5 { windowSize = size } } }
        .onChange(of: windowWidth < Self.sidebarFitsFrom, initial: true) { _, narrow in
            // At once, while the window is being resized. Only here: the
            // reader's own switch below is animated.
            var atOnce = Transaction(animation: nil)
            atOnce.disablesAnimations = true
            withTransaction(atOnce) {
                if narrow, columns != .detailOnly {
                    sidebarAutoHidden = true
                    columns = .detailOnly
                } else if !narrow, sidebarAutoHidden {
                    sidebarAutoHidden = false
                    columns = .all
                }
            }
        }
        // Slides as with the button in the title bar.
        .onChange(of: app.sidebarToggleToken) {
            sidebarAutoHidden = false
            withAnimation(Motion.gentle(Motion.standard)) { columns = columns == .detailOnly ? .all : .detailOnly }
        }
        .onAppear {
            app.openSettingsWindow = { [openSettings] in openSettings() }
            // Set already in tests, which have no window scenes.
            if app.openChatWindow == nil { app.openChatWindow = { [openWindow] id in openWindow(id: ChatWindow.id, value: id) } }
            if app.showMainWindow == nil { app.showMainWindow = { [openWindow] in openWindow(id: "main") } }
        }
        .publishesMenuState(app, showsSidebar: columns != .detailOnly)
        .sheet(item: $app.botSettings) { req in
            BotSettingsView(botId: req.botId, section: req.section).id(req.botId).environment(store).environment(app).environment(\.macWindowSize, windowSize)
        }
        .sheet(isPresented: $app.showsNewBot) { NewBotSheet().environment(store).environment(app).environment(\.macWindowSize, windowSize) }
        .sheet(isPresented: $app.showsNewGroup) { GroupEditor().environment(store).environment(app).environment(\.macWindowSize, windowSize) }
        .sheet(item: $app.editGroup) { req in GroupEditor(groupId: req.groupId).environment(store).environment(app).environment(\.macWindowSize, windowSize) }
        .routineSheets(app, store: store)
        .meetingSheets(app, store: store)
        .sheet(isPresented: $app.showsShortcuts) { ShortcutsSheet().environment(\.macWindowSize, windowSize) }
        .overlay(alignment: .bottom) { NoticeToast().animation(Motion.exit, value: app.notice) }
        .chatSheets()
        // Over the message field in a thread, near the edge on a page.
        .undoToasts(isRoot: true, bottom: hasDetails ? 92 : 20)
        // Opened with ⌘K many times a day: it appears and goes at once, as
        // Raycast and Spotlight do. A fade would make every use feel slow.
        .overlay {
            if app.showsCommandPalette {
                CommandPalette().environment(store).transition(.identity)
            }
        }
        // For the sheets of the pages too, such as a routine from the list.
        .environment(\.macWindowSize, windowSize)
    }

    /// Shows or hides the details, drawn as the system draws the sidebar's switch.
    private var detailsSwitch: some View {
        @Bindable var app = app
        return Button { app.showsSidePanel.toggle() } label: {
            Image(systemName: "sidebar.trailing").font(.system(size: 15)).foregroundStyle(AcornColor.inkSecondary)
                .frame(width: 32, height: 28).contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help(AppAction.details.hint(app.showsSidePanel ? "Hide details" : "Show details"))
        .accessibilityLabel(app.showsSidePanel ? "Hide details" : "Show details")
        .accessibilityAddTraits(app.showsSidePanel ? .isSelected : [])
        .accessibilityIdentifier("thread.details")
    }

    private var flatDetailsSwitch: some View {
        Image(systemName: "sidebar.trailing")
            .foregroundStyle(app.showsSidePanel ? AcornColor.accent : AcornColor.inkSecondary)
            .frame(width: 32, height: 28)
            .background(app.showsSidePanel ? AcornColor.accentSoft : .clear, in: Capsule())
    }

    /// Larger text needs a wider side panel; not as much wider as the text.
    private static func panel(_ width: CGFloat) -> CGFloat { (width + textScaled(width)) / 2 }

    /// A bot or a group is open: it has a side panel.
    private var hasDetails: Bool { app.selectedBot != nil || app.selectedGroup != nil }

    private func groupTitleClicked(_ group: BotGroup) {
        if inspectorFits { app.showsSidePanel.toggle() } else { app.editGroup = .init(groupId: group.id) }
    }

    private func titleClicked(_ bot: Bot) {
        if inspectorFits { app.showsSidePanel.toggle() } else { app.botSettings = .init(botId: bot.id) }
    }

    /// The same panes without window materials, for offscreen snapshot tests
    /// (AppKit's sidebar and inspector glass does not render outside a window on screen).
    private var flatLayout: some View {
        HStack(spacing: 0) {
            Sidebar().frame(width: 260).background(AcornColor.pane)
            Divider()
            VStack(spacing: 0) {
                if case .bot(let id) = app.selection, let bot = store.bot(id) {
                    // As in the window: the title centred over the thread, the
                    // panel switch at the top of the panel.
                    HStack(spacing: 0) {
                        VStack(spacing: 0) {
                            MacThreadTitle(bot: bot)
                                .padding(.horizontal, 10).padding(.vertical, 5)
                                .acornPill(AcornColor.raised)
                                .frame(maxWidth: .infinity).frame(height: 52)
                                .overlay(alignment: .trailing) { if !app.showsSidePanel { flatDetailsSwitch.padding(.trailing, 16) } }
                            Divider()
                            MainChrome { ThreadView(bot: bot).id(bot.id) }
                        }
                        if let panel = app.panel {
                            Divider()
                            PanelView(content: panel).frame(width: 400)
                        } else if app.showsInspector {
                            Divider()
                            VStack(spacing: 0) {
                                flatDetailsSwitch.frame(maxWidth: .infinity, alignment: .trailing).padding(.trailing, 16).frame(height: 52)
                                BotInspector(bot: bot)
                            }
                            .frame(width: 300).background(AcornColor.pane)
                        }
                    }
                } else if case .group(let id) = app.selection, let group = store.group(id) {
                    HStack(spacing: 0) {
                        VStack(spacing: 0) {
                            HStack(spacing: 10) {
                                MacGroupTitle(group: group)
                                    .padding(.horizontal, 10).padding(.vertical, 5)
                                    .acornPill(AcornColor.raised)
                                MemberFaces(group: group)
                            }
                            .frame(maxWidth: .infinity).frame(height: 52)
                            .overlay(alignment: .trailing) { if !app.showsSidePanel { flatDetailsSwitch.padding(.trailing, 16) } }
                            Divider()
                            MainChrome { ThreadView(group: group, standIn: store.standIn(for: group)).id(group.id) }
                        }
                        if let panel = app.panel {
                            Divider()
                            PanelView(content: panel).frame(width: 400)
                        } else if app.showsInspector {
                            Divider()
                            VStack(spacing: 0) {
                                flatDetailsSwitch.frame(maxWidth: .infinity, alignment: .trailing).padding(.trailing, 16).frame(height: 52)
                                GroupInspector(group: group)
                            }
                            .frame(width: 300).background(AcornColor.pane)
                        }
                    }
                } else {
                    Color.clear.frame(height: 52)
                    MainChrome { detail }
                }
            }
        }
        .background { if AcornTheme.current.isTranslucent { GlassStandIn() } }
    }

    @ViewBuilder private var detail: some View {
        @Bindable var app = app
        Group {
            if let panel = app.panel, !taskFits, !flatChrome {
                PanelView(content: panel, takesPage: true)
                    .toolbar { ToolbarItem(placement: .principal) { Text(PanelView(content: panel).title).font(.acornHeadline).foregroundStyle(AcornColor.inkSecondary).padding(.horizontal, 12) } }
            } else { switch app.selection {
            case .bot(let id):
                if let bot = store.bot(id) {
                    ThreadView(bot: bot)
                        .id(bot.id)
                        .navigationTitle(bot.name)
                        .toolbar {
                            // The conversation's name in the middle, as in Messages: a
                            // click shows or hides its details. In a window too narrow
                            // for the side panel the same details open as a sheet.
                            ToolbarItem(placement: .principal) {
                                Button { titleClicked(bot) } label: { MacThreadTitle(bot: bot, room: titleRoom) }
                                    .help(inspectorFits ? AppAction.details.hint(app.showsSidePanel ? "Hide details" : "Show details") : AppAction.botSettings.hint("Bot settings"))
                                    .contextMenu { ChatMenuItems(chat: .bot(bot)) }
                                    .accessibilityIdentifier("thread.title")
                            }
                            // One switch for the side panel, lit while it shows. Where the
                            // panel does not fit there is nothing to switch.
                            if inspectorFits {
                                ToolbarItem(placement: .primaryAction) { detailsSwitch }
                                    // As the sidebar's own switch: a plain symbol, no glass.
                                    .sharedBackgroundVisibility(.hidden)
                            }
                        }
                        // No toolbar band over the thread: the items float.
                        .toolbarBackgroundVisibility(.hidden, for: .windowToolbar)
                } else {
                    EmptyStateView(symbol: "questionmark", title: "Bot not found", message: "It may have been deleted.")
                }
            case .group(let id):
                if let group = store.group(id) {
                    ThreadView(group: group, standIn: store.standIn(for: group))
                        .id(group.id)
                        .navigationTitle(group.name)
                        .toolbar {
                            ToolbarItem(placement: .principal) {
                                HStack(spacing: 10) {
                                    Button { groupTitleClicked(group) } label: { MacGroupTitle(group: group, room: titleRoom) }
                                        .help(inspectorFits ? AppAction.details.hint(app.showsSidePanel ? "Hide details" : "Show details") : "Edit group")
                                        .contextMenu { ChatMenuItems(chat: .group(group)) }
                                        .accessibilityIdentifier("thread.title")
                                    // Each face opens that bot's own chat.
                                    if facesFit(store.members(of: group).count) { MemberFaces(group: group) }
                                }
                            }
                            if inspectorFits {
                                ToolbarItem(placement: .primaryAction) { detailsSwitch }
                                    // As the sidebar's own switch: a plain symbol, no glass.
                                    .sharedBackgroundVisibility(.hidden)
                            }
                        }
                        .toolbarBackgroundVisibility(.hidden, for: .windowToolbar)
                } else {
                    EmptyStateView(symbol: "questionmark", title: "Group not found", message: "It may have been deleted.")
                }
            case .inbox, nil: InboxView()
            case .routines: FeatureGate(item: .routines) { RoutinesView() }
            case .tasks: FeatureGate(item: .tasks) { TasksView() }
            case .files: FilesView()
            case .skills: FeatureGate(item: .skills) { SkillsView() }
            case .usage: UsageView()
            case .pages: FeatureGate(item: .pages) { PagesLibraryView() }
            case .page(let id): PageView(pageId: id).id(id)
            case .meetings: FeatureGate(item: .meetings) { MeetingsView() }
            case .meeting(let id): MeetingView(meetingId: id).id(id)
            } }
        }
        // Each page has its own large title; the same name again in the
        // toolbar was noise. The window keeps it for the Window menu.
        .toolbar(removing: .title)
        // The page takes the room there is. The inspector's split view adds
        // the sidebar's width to a page's own minimum; in a narrow window that
        // was more than the column, and the page stood off its middle.
        .frame(minWidth: 0, maxWidth: .infinity)
        // One inspector for the window, not one per bot: its width and state
        // stay put when you move between bots.
        // A background task opens in its place.
        .inspector(isPresented: Binding(get: { showsPanel },
                                         set: { if panelEcho.isByHand, app.panel != nil ? taskFits : inspectorFits && hasDetails { app.showsSidePanel = $0 } })) {
            if let panel = app.panel {
                PanelView(content: panel).inspectorColumnWidth(min: 340, ideal: 420, max: 680)
            } else if let bot = app.selectedBot {
                BotInspector(bot: bot).acornSidePane().inspectorColumnWidth(min: Self.panel(280), ideal: Self.panel(300), max: Self.panel(380))
            } else if let group = app.selectedGroup {
                GroupInspector(group: group).acornSidePane().inspectorColumnWidth(min: Self.panel(280), ideal: Self.panel(300), max: Self.panel(380))
            }
        }
        // Going from a page to a bot shows the inspector at once; sliding it
        // in would reflow the thread while it opens.
        .onChange(of: showsPanel, initial: true) { panelEcho.changed = .now }
        .background { PanelKeeper(shows: showsPanel) }
        .transaction(value: hasDetails) { $0.animation = nil; $0.disablesAnimations = true }
        .transaction(value: inspectorFits) { $0.animation = nil; $0.disablesAnimations = true }
    }
}

/// Tells a panel that was dragged shut from SwiftUI's own reports.
///
/// The split view reports each opening and closing of the panel back through
/// the binding, one step late. Written into the model, every report caused the
/// next one: the panel opened and closed without end, each time with a new
/// layout of the whole thread, and a core was busy for good (2026-12-22, seen
/// on a busy Mac). So only the hand of the user counts; the app's own switch
/// sets the model itself.
@MainActor final class PanelEcho {
    var changed = Date.now

    var isByHand: Bool {
        let last = NSApp.currentEvent?.type
        return Self.isByHand(pressed: NSEvent.pressedMouseButtons & 1 == 1, afterMouse: last == .leftMouseUp || last == .leftMouseDragged,
                             sinceChange: Date.now.timeIntervalSince(changed))
    }

    /// While the edge is dragged, or just after it was let go. Not right after
    /// a change: a click on the app's switch ends with the mouse as well.
    nonisolated static func isByHand(pressed: Bool, afterMouse: Bool, sinceChange: TimeInterval) -> Bool {
        sinceChange > 1 && (pressed || afterMouse)
    }
}

/// What a chat does, behind its name in the toolbar: words or nothing. A long
/// name must not leave one letter of it.
struct TitleStatus: View {
    var text: String
    var tint: Color

    var body: some View {
        ViewThatFits(in: .horizontal) {
            Text(text)
            Text(text).frame(minWidth: textScaled(72), idealWidth: textScaled(72), alignment: .leading)
            Color.clear.frame(width: 0, height: 0)
        }
        .font(.acornCaption).foregroundStyle(tint).lineLimit(1)
    }
}

/// The thread's title in the toolbar: the bot's face and name, and what it
/// is doing when that is more than waiting for you.
struct MacThreadTitle: View {
    var bot: Bot
    /// Room in the toolbar. An item that does not fit there goes into the ">>" menu.
    var room: CGFloat = 360

    var body: some View {
        HStack(spacing: 7) {
            BlobView(avatar: bot.avatar, mood: BlobMood(bot.status))
                .frame(width: textScaled(22), height: textScaled(22))
            Text(bot.name).font(.acornHeadline).foregroundStyle(AcornColor.ink).lineLimit(1).layoutPriority(1)
            if let status {
                TitleStatus(text: status, tint: statusTint)
            }
        }
        .frame(maxWidth: min(360, room))
        .fixedSize()
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
    }

    /// Nothing while the bot is idle: that is the normal state and needs no words.
    private var status: String? {
        let s = bot.status
        guard s.state != .idle || s.queueLength > 0 else { return nil }
        var text = s.detail ?? s.state.label
        if s.queueLength > 0 { text += " · \(s.queueLength) queued" }
        return text
    }

    private var statusTint: Color {
        switch bot.status.state {
        case .waitingApproval: AcornColor.amber
        case .error: AcornColor.rust
        default: AcornColor.inkSecondary
        }
    }
}

/// Puts the side panel right when the system lost a change.
///
/// Going to a bot and on to a page within a few frames, as with a held arrow
/// key in the sidebar, asks the split view to close a panel that it is still
/// opening. It drops the second request: an empty panel stayed beside the
/// page, or a bot came without its panel, until the next change.
struct PanelKeeper: NSViewRepresentable {
    var shows: Bool

    func makeNSView(context: Context) -> Probe { Probe() }
    func updateNSView(_ view: Probe, context: Context) { view.shows = shows }

    final class Probe: NSView {
        private var check: Task<Void, Never>?
        var shows: Bool? {
            didSet {
                guard shows != oldValue else { return }
                check?.cancel()
                check = Task { [weak self] in
                    // After the panel's own animation, and once more on a busy Mac.
                    for pause in [500, 1000] {
                        try? await Task.sleep(for: .milliseconds(pause))
                        guard !Task.isCancelled else { return }
                        self?.settle()
                    }
                }
            }
        }

        private func settle() {
            guard let shows, NSEvent.pressedMouseButtons == 0, let root = window?.contentView, let item = Self.inspector(in: root), item.isCollapsed == shows else { return }
            item.isCollapsed = !shows
        }

        static func inspector(in view: NSView) -> NSSplitViewItem? {
            if let split = view as? NSSplitView, let owner = split.delegate as? NSSplitViewController,
               let item = owner.splitViewItems.first(where: { $0.behavior == .inspector }) { return item }
            for v in view.subviews { if let item = inspector(in: v) { return item } }
            return nil
        }
    }
}

/// Reports the size of the window a view is in, also while it is resized.
struct WindowSizeReader: NSViewRepresentable {
    var onChange: (CGSize) -> Void

    func makeNSView(context: Context) -> Probe {
        let view = Probe()
        view.onChange = onChange
        return view
    }

    func updateNSView(_ view: Probe, context: Context) { view.onChange = onChange }

    final class Probe: NSView {
        var onChange: ((CGSize) -> Void)?

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            NotificationCenter.default.removeObserver(self)
            guard let window else { return }
            onChange?(window.frame.size)
            NotificationCenter.default.addObserver(self, selector: #selector(resized), name: NSWindow.didResizeNotification, object: window)
        }

        @objc private func resized() {
            if let window { onChange?(window.frame.size) }
        }
    }
}

extension EnvironmentValues {
    /// The size of the main window, for sheets that must fit inside it.
    @Entry var macWindowSize = CGSize(width: 1240, height: 820)
}

extension View {
    /// A sheet at the size it was made for, smaller in a small window: a
    /// sheet larger than its window hangs out of it. Never below the minimum.
    func macSheetFrame(width: CGFloat, height: CGFloat, minWidth: CGFloat, minHeight: CGFloat) -> some View {
        modifier(MacSheetFrame(width: width, height: height, minWidth: minWidth, minHeight: minHeight))
    }
}

private struct MacSheetFrame: ViewModifier {
    var width, height, minWidth, minHeight: CGFloat
    @Environment(\.macWindowSize) private var window

    func body(content: Content) -> some View {
        // Larger text gets a larger sheet, where the window has the room.
        let grow = max(1, 1 + (TextScale.current - 1) * 0.6)
        // The sheet hangs below the toolbar (52 points) and keeps a margin.
        content.frame(width: max(minWidth, min(width * grow, window.width - 40)),
                      height: max(minHeight, min(height * grow, window.height - 52 - 24)))
    }
}

extension View {
    /// The system sets the font of sidebar rows itself; with another text
    /// size the app does, and the row gets the height for it.
    @ViewBuilder func sidebarText() -> some View {
        if TextScale.current == 1 { self } else { frame(height: textScaled(24)) }
    }
}

extension Color {
    /// This color, or on the selected row of a list the system's label color.
    /// That one turns light when the list is focused and the row has the Mac's
    /// accent color behind it, where the app's own colors cannot be read.
    func inRow(selected: Bool) -> AnyShapeStyle { selected ? AnyShapeStyle(.primary) : AnyShapeStyle(self) }
}

/// The name and symbol of a sidebar row. The list gives its rows a font of
/// its own; only one that stands on the text itself wins over it.
struct SidebarLabel: View {
    var title: String
    var symbol: String
    var tint: Color
    var isSelected = false

    private var font: Font? { TextScale.current == 1 ? nil : .system(size: 13) }

    var body: some View {
        Label {
            Text(title).font(font).foregroundStyle(AcornColor.ink.inRow(selected: isSelected))
        } icon: {
            Image(systemName: symbol).font(font).foregroundStyle(tint.inRow(selected: isSelected))
        }
    }
}

struct Sidebar: View {
    @Environment(\.macWindowSize) private var windowSize
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @FocusState private var focus: Part?
    /// The Library as it is about to be while it closes: the titles and the
    /// height follow it at once, the rows stay until the space has closed
    /// (else they vanish and an empty gap shrinks).
    @State private var closing: LibraryPrefs?

    /// The bots fill the top and scroll on their own; the library sits at
    /// the bottom, above the search button and the server line. Two lists
    /// that share one selection; the arrow keys go from one to the other.
    private enum Part { case top, library }

    var body: some View {
        // Not a safe-area inset: in a short window the rows scrolled under
        // the footer and showed through it.
        VStack(spacing: 0) {
            topList
            Divider().padding(.horizontal, 12)
            libraryList
            footer
        }
    }

    /// Inbox, then the bots and groups, top to bottom: the order the arrow keys follow.
    private var topItems: [SidebarItem] { [.inbox] + app.visibleChats.map(\.sidebarItem) }

    private var topList: some View {
        // A row that folds away leaves its page open.
        List(selection: Binding(get: { app.selection }, set: { if let item = $0 { app.selection = item } })) {
            Section {
                sidebarRow(.inbox, "Inbox", "tray.fill", badge: store.inboxCount, waiting: !store.pendingApprovals.isEmpty, tint: store.pendingApprovals.isEmpty ? AcornColor.accent : AcornColor.amber)
            }
            SidebarChats()
        }
        .listStyle(.sidebar)
        .focused($focus, equals: .top)
        .onKeyPress(.downArrow) {
            guard app.selection == topItems.last, let first = app.library.visible.first else { return .ignored }
            app.selection = first
            focus = .library
            return .handled
        }
    }

    /// Pinned pages under "Library", the others under "More" at the end.
    /// Both fold with a click on their title; a page that folds away stays open.
    private var libraryList: some View {
        // Rows from what is shown; titles and height from where it is going.
        let prefs = app.library
        let target = closing ?? prefs
        return List(selection: Binding(get: { app.selection }, set: { if let item = $0 { app.selection = item } })) {
            Section {
                if !prefs.folded {
                    ForEach(prefs.pinned, id: \.self) { libraryRow($0) }
                }
            } header: {
                SidebarFoldHeader(title: "Library", folded: target.folded, news: tasksNews(prefs.shown), identifier: "section.Library",
                                  toggle: { change { $0.folded.toggle() } }) { tasksBadge(prefs.shown) }
            }
            if !prefs.folded, !prefs.more.isEmpty {
                Section {
                    if prefs.showsMore {
                        ForEach(prefs.more, id: \.self) { libraryRow($0) }
                    }
                } header: {
                    SidebarFoldHeader(title: "More", folded: !target.showsMore, news: tasksNews(prefs.more), identifier: "section.More",
                                      toggle: { change { $0.showsMore.toggle() } }) { tasksBadge(prefs.more) }
                }
            }
        }
        .listStyle(.sidebar)
        .scrollDisabled(Self.libraryHeight(target) <= libraryRoom)
        .frame(height: min(Self.libraryHeight(target), libraryRoom), alignment: .top)
        .focused($focus, equals: .library)
        .onKeyPress(.upArrow) {
            guard app.selection == prefs.visible.first, let last = topItems.last else { return .ignored }
            app.selection = last
            focus = .top
            return .handled
        }
    }

    /// The bots keep the larger part of the sidebar; what is left out of the library scrolls.
    private var libraryRoom: CGFloat { TextScale.current == 1 ? .infinity : max(160, windowSize.height * 0.38) }

    /// Rows and section titles at the standard sidebar size: a row is 32
    /// points, the first title 26, a later title 36 (it keeps a gap above).
    private static func libraryHeight(_ prefs: LibraryPrefs) -> CGFloat {
        // Larger text makes them higher.
        let row = 8 + textScaled(24), title = 12 + textScaled(14)
        var height = title
        guard !prefs.folded else { return height }
        height += CGFloat(prefs.pinned.count) * row
        if !prefs.more.isEmpty {
            height += title + 10 + (prefs.showsMore ? CGFloat(prefs.more.count) * row : 0)
        }
        return height
    }

    /// Folds, opens, pins or unpins with the list's fold motion. Growing: the
    /// rows are there at once and are uncovered as the list grows. Shrinking:
    /// the rows slide under the footer first and go when the space has closed.
    private func change(_ edit: (inout LibraryPrefs) -> Void) {
        var next = closing ?? app.library
        edit(&next)
        let now = Self.libraryHeight(closing ?? app.library)
        if Self.libraryHeight(next) >= now {
            closing = nil
            withAnimation(Motion.gentle(Motion.expand)) { app.libraryPrefs = next }
        } else {
            withAnimation(Motion.gentle(Motion.collapse), completionCriteria: .logicallyComplete) {
                closing = next
            } completion: {
                // A later click has taken over.
                guard closing == next else { return }
                app.libraryPrefs = next
                closing = nil
            }
        }
    }

    /// The open tasks, on a folded title that hides the Tasks row.
    private func tasksBadge(_ hidden: [SidebarItem]) -> some View {
        CountBadge(hidden.contains(.tasks) ? store.openTasks.count : 0)
    }

    private func tasksNews(_ hidden: [SidebarItem]) -> String {
        let n = store.openTasks.count
        return hidden.contains(.tasks) && n > 0 ? ", \(n) open tasks" : ""
    }

    @ViewBuilder private func libraryRow(_ item: SidebarItem) -> some View {
        let pinned = app.libraryPrefs.pins.contains(item)
        Group {
            switch item {
            case .routines: sidebarRow(item, "Routines", "clock.arrow.circlepath", tint: AcornColor.sky)
            case .tasks: sidebarRow(item, "Tasks", "square.stack.3d.up.fill", badge: store.openTasks.count, tint: AcornColor.accent)
            case .files: sidebarRow(item, "Files", "folder.fill", tint: AcornColor.accent)
            case .pages: sidebarRow(item, "Pages", "doc.richtext.fill", tint: AcornColor.sky)
            case .skills: sidebarRow(item, "Skills", "sparkles", tint: AcornColor.moss)
            case .usage: sidebarRow(item, "Usage", "chart.bar.fill", tint: AcornColor.accent)
            case .meetings: sidebarRow(item, "Meetings", "person.wave.2.fill", badge: store.meetings.now.count, tint: AcornColor.plum)
            case .inbox, .bot, .group, .page, .meeting: EmptyView()
            }
        }
        .contextMenu {
            Button(pinned ? "Move to More" : "Pin to Library", systemImage: pinned ? "pin.slash" : "pin") {
                change { $0.setPinned(item, !pinned) }
            }
        }
    }

    private var footer: some View {
            VStack(spacing: 0) {
                Button { app.showsCommandPalette = true } label: {
                    HStack(spacing: 8) {
                        Image(systemName: "magnifyingglass").foregroundStyle(AcornColor.inkTertiary)
                        Text("Jump to…").foregroundStyle(AcornColor.inkTertiary)
                        Spacer()
                        if let combo = AppAction.palette.combo { KeyCap(combo.display) }
                    }
                    .font(.acornCallout)
                    .padding(.horizontal, 10).padding(.vertical, 7)
                    .background(AcornColor.control, in: RoundedRectangle(cornerRadius: Radius.s, style: .continuous))
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .padding(.horizontal, 10).padding(.top, 4)
                HStack(spacing: 6) {
                    ServerStatusLabel()
                    Spacer(minLength: 0)
                    Button { _ = app.perform(.settings) } label: { Image(systemName: "gearshape") }
                        .buttonStyle(.acornIcon(size: 26))
                        .help("Settings" + (AppAction.settings.combo.map { " (\($0.display))" } ?? ""))
                        .accessibilityLabel("Settings")
                        .accessibilityIdentifier("sidebar.settings")
                }
                .padding(.leading, 14).padding(.trailing, 10).padding(.vertical, 6)
            }
    }

    func sidebarRow(_ item: SidebarItem, _ title: String, _ icon: String, badge: Int = 0, waiting: Bool = false, tint: Color) -> some View {
        HStack {
            SidebarLabel(title: title, symbol: icon, tint: tint, isSelected: app.selection == item)
            Spacer()
            CountBadge(badge, waiting ? .waiting : .news)
        }
        .sidebarText()
        .tag(item)
    }
}
#endif
