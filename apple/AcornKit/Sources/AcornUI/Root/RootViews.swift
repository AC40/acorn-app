import AcornBlob
import SwiftUI

public struct AcornRootView: View {
    @Environment(AppModel.self) private var app
    @Environment(\.scenePhase) private var scenePhase
    @AppStorage("appearance") private var appearance: AppearanceMode = .system

    public init() {}

    public var body: some View {
        Group {
            if let problem = app.signInProblem {
                EmptyStateView(symbol: "lock", title: String(localized: "Can't Read Your Sign-In"),
                               message: problem.message + " " + String(localized: "Your servers are still saved.") + (problem.hint.map { "\n" + $0 } ?? "")) {
                    Button("Try Again") { app.readSignIn() }.buttonStyle(.acornPrimary)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(AcornColor.canvas.ignoresSafeArea())
                #if os(macOS)
                .frame(minWidth: 640, minHeight: 600)
                #endif
            } else if app.isOnboarding || app.store == nil {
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
        .sheet(isPresented: Bindable(app).showsWhatsNew) { WhatsNewSheet() }
        .task { await app.offerWhatsNew() }
        .task(id: app.store.map { "\($0.account.serverURL) \($0.serverInfo?.nightlies as Any)" }) {
            if !Demo.isOn, let store = app.store, let nightlies = store.serverInfo?.nightlies {
                AppUpdate.shared.serverChose(nightlies: nightlies, server: store.account.serverURL.absoluteString)
            }
        }
        .acornThemed()
        .preferredColorScheme(appearance.colorScheme)
        #if os(iOS)
        .onOpenURL { app.handle(url: $0) }
        #endif
        .onChange(of: scenePhase) { _, phase in
            switch phase {
            case .active:
                if app.signInProblem != nil { app.readSignIn() }
                app.store?.reconnectNow()
                #if os(iOS)
                Task { await AppUpdate.shared.lookIfDue() }
                #endif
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
            MacMainView().rebuiltPerServer(store)
            #else
            VStack(spacing: 0) {
                DemoBar()
                PhoneMainView()
            }
            #endif
        }
        .followsChatsAcrossServers(store, app: app)
        .task(id: ObjectIdentifier(store)) {
            #if os(macOS)
            UpdateNotice.shared.isBusyHere = { [weak app] in app?.workInThisApp.isEmpty == false }
            #else
            UpdateNotice.shared.isBusyHere = { [weak app] in app?.recordings.isRecording == true }
            #endif
            await UpdateNotice.shared.watch(store)
        }
        .onChange(of: store.streamState) { old, new in ConnectionBanner.announcement(from: old, to: new).map(Speak.now) }
    }
}

extension View {
    func rebuiltPerServer(_ store: AcornStore) -> some View { id(ObjectIdentifier(store)) }

    fileprivate func followsChatsAcrossServers(_ store: AcornStore, app: AppModel) -> some View {
        onChange(of: store.bots.map(\.id)) { old, new in app.botsChanged(from: old, to: new) }
            .onChange(of: store.groups.map(\.id)) { _, new in app.groupsChanged(to: new) }
    }
}

struct ErrorsOnTop: ViewModifier {
    @Environment(AcornStore.self) private var store
    func body(content: Content) -> some View {
        content.overlay(alignment: .top) { ErrorToast(store.lastError, reports: store.errorReports, clear: store.clearError).animation(Motion.enter, value: store.lastError) }
    }
}

struct MainChrome<Content: View>: View {
    @Environment(AcornStore.self) private var store
    @ViewBuilder var content: Content

    @ViewBuilder private var banner: some View {
        #if os(macOS)
        DemoBar()
        #endif
        ConnectionBanner(state: store.streamState) { store.reconnectNow() }.zIndex(1)
    }

    private var page: some View {
        let shown = ErrorBesideBanner(store.lastError, isLostLoad: store.lastErrorIsLostLoad, store.streamState)
        return content.overlay(alignment: .top) {
            ErrorToast(shown.error, reports: store.errorReports, isSaidElsewhere: shown.isSaidByBanner, clear: store.clearError).animation(Motion.enter, value: shown)
        }
    }

    var body: some View {
        Group {
            #if os(iOS)
            // The page's scroll view stays the topmost one: the title in the
            // bar follows it, and what scrolls fades out under the bar.
            page.safeAreaInset(edge: .top, spacing: 0) { banner }
            #else
            VStack(spacing: 0) {
                banner
                MeetingStrips()
                page
            }
            .background(AcornColor.canvas.ignoresSafeArea())
            #endif
        }
        .animation(Motion.standard, value: store.streamState)
    }
}

struct PaletteHost: View {
    @Environment(AppModel.self) private var app

    var body: some View {
        if app.showsCommandPalette { CommandPalette().transition(.identity) }
    }
}

#if os(macOS)

public struct MacMainView: View {
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @State private var columns = NavigationSplitViewVisibility.all
    @State private var windowSize = CGSize(width: 1240, height: 820)
    private var windowWidth: CGFloat { windowSize.width }
    private var inspectorFits: Bool { windowWidth >= 1040 }
    private var titleRoom: CGFloat { max(120, windowWidth - 400) }
    private var facesRoom: CGFloat { windowWidth - 270 - (showsPanel ? 370 : 120) - 400 }
    private static let sidebarFitsFrom: CGFloat = 900
    private var sidebarFits: Bool { windowWidth >= Self.sidebarFitsFrom }
    nonisolated static let sidebarMinWidth: CGFloat = 220
    nonisolated static let pageMinWidth: CGFloat = 400
    nonisolated static let sidebarMargin: CGFloat = 8
    nonisolated static func sidebarMaxWidth(window: CGFloat) -> CGFloat { min(340, max(sidebarMinWidth, window - pageMinWidth - sidebarMargin)) }
    private var showsPanel: Bool { inspectorFits && (app.panel != nil || app.showsInspector && hasDetails) }
    @State private var panelEcho = PanelEcho()
    @State private var sidebarAutoHidden = false
    @State private var keeper = PageKeeper()
    @State private var sidebarSlide = SidebarSlide()

    public init() {}

    @Environment(\.openSettings) private var openSettings
    @Environment(\.openWindow) private var openWindow

    public var body: some View {
        @Bindable var app = app
        NavigationSplitView(columnVisibility: askedColumns) {
            Sidebar()
                .navigationSplitViewColumnWidth(min: Self.sidebarMinWidth, ideal: min(260, Self.sidebarMaxWidth(window: windowWidth)),
                                                max: Self.sidebarMaxWidth(window: windowWidth))
        } detail: {
            MainChrome {
                detail
            }
            .floatingDetails()
            .floatingSidebar()
            .environment(\.pageKeeper, keeper)
            // The column's own minimum, whatever a page asks for: a
            // page that wants more would push the sidebar out of the
            // window. The same for the height: the whole window, with
            // its sidebar, slid up under the title bar.
            .frame(minWidth: Self.pageMinWidth, maxWidth: .infinity, maxHeight: .infinity)
        }
        // The window is the canvas colour all the way up: without this the
        // toolbar band is the system window colour, which takes a tint from
        // the desktop picture and does not match the pages below it.
        .acornWindowBackground()
        .background { SidebarSlideWatch(slide: sidebarSlide) }
        // The width of the window itself: a split view that does not fit
        // reports its own, too wide, size to SwiftUI.
        .background { WindowSizeReader { size in if abs(size.width - windowSize.width) > 0.5 || abs(size.height - windowSize.height) > 0.5 { windowSize = size } } }
        .onChange(of: sidebarFits, initial: true) { _, fits in
            var atOnce = Transaction(animation: nil)
            atOnce.disablesAnimations = true
            withTransaction(atOnce) {
                if !fits, columns != .detailOnly {
                    sidebarAutoHidden = true
                    columns = .detailOnly
                } else if fits, sidebarAutoHidden || app.floatsSidebar {
                    sidebarAutoHidden = false
                    app.floatsSidebar = false
                    columns = .all
                }
            }
        }
        .onChange(of: inspectorFits, initial: true) { app.panelFits = inspectorFits }
        .onChange(of: app.sidebarToggleToken) {
            guard sidebarFits else { return app.floatsSidebar.toggle() }
            sidebarAutoHidden = false
            withAnimation(Motion.standard) { columns = columns == .detailOnly ? .all : .detailOnly }
        }
        .onAppear {
            app.openSettingsWindow = { [openSettings] in openSettings() }
            if app.openChatWindow == nil { app.openChatWindow = { [openWindow] id in openWindow(id: ChatWindow.id, value: id) } }
            if app.openPageWindow == nil { app.openPageWindow = { [openWindow] id in openWindow(id: PageWindow.id, value: id) } }
            if app.showMainWindow == nil { app.showMainWindow = { [openWindow] in openWindow(id: "main") } }
        }
        .onChange(of: columns != .detailOnly || app.floatsSidebar, initial: true) { _, shows in app.showsSidebar = shows }
        .publishesMenuState(app)
        .sheet(item: $app.botSettings) { req in
            BotSettingsView(botId: req.botId, section: req.section).id(req.botId).environment(store).environment(app).environment(\.macWindowSize, windowSize)
        }
        .sheet(isPresented: $app.showsNewBot) { NewBotSheet().environment(store).environment(app).environment(\.macWindowSize, windowSize) }
        .sheet(isPresented: $app.showsNewGroup) { GroupEditor().environment(store).environment(app).environment(\.macWindowSize, windowSize) }
        .sheet(item: $app.editGroup) { req in GroupEditor(groupId: req.groupId).environment(store).environment(app).environment(\.macWindowSize, windowSize) }
        .routineSheets(app, store: store)
        .meetingSheets(app, store: store)
        .sheet(isPresented: $app.showsShortcuts) { ShortcutsSheet().environment(\.macWindowSize, windowSize) }
        .overlay(alignment: .bottom) { NoticeToast() }
        .chatSheets()
        .undoToasts(isRoot: true, bottom: hasDetails ? 92 : 20)
        .overlay { PaletteHost() }
        .environment(\.macWindowSize, windowSize)
        .environment(\.sidebarSlide, sidebarSlide)
    }

    static func panel(_ width: CGFloat) -> CGFloat { (width + textScaled(width)) / 2 }

    private var askedColumns: Binding<NavigationSplitViewVisibility> {
        Binding(get: { columns }, set: { asked in
            if !sidebarFits, asked != .detailOnly { app.floatsSidebar.toggle() } else { columns = asked }
        })
    }

    private var hasDetails: Bool { app.currentChat != nil }

    private func kept(_ page: LibraryPage) -> some View {
        KeptPage(id: page.rawValue) { LibraryPageView(page: page) }.navigationTitle(page.title)
    }

    @ViewBuilder private var detail: some View {
        // A container, not a `Group`: what follows below would belong to each
        // page by itself, and SwiftUI would build the whole column with its
        // side panel anew each time the page changes.
        ZStack {
            if let panel = app.panel, !inspectorFits {
                PanelView(content: panel, takesPage: true)
                    .toolbar { ToolbarItem(placement: .navigation) { ToolbarBackButton(label: String(localized: "Back")) { app.panel = nil }.accessibilityIdentifier("panel.back") } }
            } else { switch app.selection {
            case .bot(let id), .group(let id):
                if let chat = store.chat(id) { MacChatPage(chat: chat, titleRoom: titleRoom, facesRoom: facesRoom, besideDetails: showsPanel) } else { ChatNotFound() }
            case .inbox, nil: KeptPage(id: "inbox") { InboxView() }.navigationTitle("Inbox")
            case .library(let page) where page == .routines || page == .tasks: kept(page)
            case .library(.files): kept(.files)
            case .library(let page): LibraryPageView(page: page)
            case .page(let id): PageView(pageId: id).id(id)
            case .meeting(let id): MeetingView(meetingId: id).id(id)
            } }
        }
        .noToolbarBand(fades: !hasDetails)
        .background { PageStage(keeper: keeper).ignoresSafeArea() }
        .background { PagesAhead(details: app.showsInspector && inspectorFits) }
        .toolbar(removing: .title)
        // The page takes the room there is. The inspector's split view adds
        // the sidebar's width to a page's own minimum; in a narrow window that
        // was more than the column, and the page stood off its middle.
        .frame(minWidth: 0, maxWidth: .infinity)
        .inspector(isPresented: Binding(get: { showsPanel },
                                         set: { if panelEcho.isByHand, inspectorFits, app.panel != nil || hasDetails { app.showsSidePanel = $0 } })) {
            PanePages().environment(\.sidebarSlide, nil).acornSidePane().inspectorColumnWidth(min: Self.panel(300), ideal: Self.panel(340), max: 680)
        }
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
/// layout of the whole thread, and a core was busy for good, as seen
/// on a busy Mac. So only the hand of the user counts; the app's own switch
/// sets the model itself.
@MainActor final class PanelEcho {
    var changed = Date.now

    var isByHand: Bool {
        let last = NSApp.currentEvent?.type
        return Self.isByHand(pressed: NSEvent.pressedMouseButtons & 1 == 1, afterMouse: last == .leftMouseUp || last == .leftMouseDragged,
                             sinceChange: Date.now.timeIntervalSince(changed))
    }

    nonisolated static func isByHand(pressed: Bool, afterMouse: Bool, sinceChange: TimeInterval) -> Bool {
        sinceChange > 1 && (pressed || afterMouse)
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
    @Entry var macWindowSize = CGSize(width: 1240, height: 820)
}

extension View {
    func macSheetFrame(width: CGFloat, height: CGFloat, minWidth: CGFloat, minHeight: CGFloat) -> some View {
        modifier(MacSheetFrame(width: width, height: height, minWidth: minWidth, minHeight: minHeight))
    }
}

private struct MacSheetFrame: ViewModifier {
    var width, height, minWidth, minHeight: CGFloat
    @Environment(\.macWindowSize) private var window

    func body(content: Content) -> some View {
        let grow = max(1, 1 + (TextScale.current - 1) * 0.6)
        content.frame(width: max(minWidth, min(width * grow, window.width - 40)),
                      height: max(minHeight, min(height * grow, window.height - 52 - 24)))
    }
}

extension View {
    @ViewBuilder func sidebarText() -> some View {
        if TextScale.current == 1 { self } else { frame(height: textScaled(24)) }
    }
}

extension Color {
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
    @State private var closing: LibraryPrefs?
    @State private var pinColumns = 3

    private enum Part { case top, library }

    var body: some View {
        // Not a safe-area inset: in a short window the rows scrolled under
        // the footer and showed through it.
        VStack(spacing: 0) {
            topList
            Divider().padding(.horizontal, 12).padding(.bottom, 4)
            libraryList
            footer
        }
        .background { SidebarPointer(app: app).accessibilityHidden(true) }
    }

    private var topItems: [SidebarItem] { [.inbox] + app.visibleChats.map(\.sidebarItem) }

    private var topList: some View {
        List(selection: Binding(get: { app.selection }, set: { if let item = $0 { app.selection = item } })) {
            Section {
                sidebarRow(.inbox, String(localized: "Inbox"), "tray.fill", badge: store.inboxCount, waiting: !store.pendingApprovals.isEmpty, tint: store.pendingApprovals.isEmpty ? AcornColor.accent : AcornColor.amber)
            }
            SidebarChats(pinColumns: $pinColumns)
        }
        .modifier(BotFileDrop())
        .listStyle(.sidebar)
        .focused($focus, equals: .top)
        .onKeyPress(.upArrow) { stepPins(.up) }
        .onKeyPress(.leftArrow) { stepPins(.left) }
        .onKeyPress(.rightArrow) { stepPins(.right) }
        .onKeyPress(.downArrow) {
            if stepPins(.down) == .handled { return .handled }
            let onPin = pinSteps.below == nil && app.selection.map(pinSteps.pins.contains) == true
            guard onPin || app.selection == topItems.last, let first = app.library.visible.first else { return .ignored }
            app.selection = .library(first)
            focus = .library
            return .handled
        }
    }

    private var pinSteps: PinSteps {
        let layout = app.chatLayout
        let pins = layout.parts.first { $0.kind == .pinned }?.visible ?? []
        return PinSteps(above: .inbox, pins: pins.map(\.sidebarItem), below: layout.visible.dropFirst(pins.count).first?.sidebarItem, columns: pinColumns)
    }

    private func stepPins(_ key: PinSteps.Key) -> KeyPress.Result {
        guard app.renamingChat == nil, let next = pinSteps.step(key, from: app.selection) else { return .ignored }
        app.selection = next
        return .handled
    }

    private var libraryList: some View {
        let prefs = app.library
        let target = closing ?? prefs
        return List(selection: Binding(get: { app.selection }, set: { if let item = $0 { app.selection = item } })) {
            Section {
                if !prefs.folded {
                    ForEach(prefs.pinned, id: \.self) { libraryRow($0) }
                }
            } header: {
                SidebarFoldHeader(title: String(localized: "Library"), folded: target.folded, news: prefs.shown.news(store), identifier: "section.Library",
                                  toggle: { change { $0.folded.toggle() } }) { CountBadge(prefs.shown.count(store)) }
            }
            if !prefs.folded, !prefs.more.isEmpty {
                Section {
                    if prefs.showsMore {
                        ForEach(prefs.more, id: \.self) { libraryRow($0) }
                    }
                } header: {
                    SidebarFoldHeader(title: String(localized: "More"), folded: !target.showsMore, news: prefs.more.news(store), identifier: "section.More",
                                      toggle: { change { $0.showsMore.toggle() } }) { CountBadge(prefs.more.count(store)) }
                }
            }
        }
        .listStyle(.sidebar)
        .scrollDisabled(Self.libraryHeight(target) <= libraryRoom)
        .frame(height: min(Self.libraryHeight(target), libraryRoom), alignment: .top)
        .focused($focus, equals: .library)
        .onKeyPress(.upArrow) {
            guard app.selection == prefs.visible.first.map(SidebarItem.library), let last = topItems.last else { return .ignored }
            app.selection = last
            focus = .top
            return .handled
        }
    }

    private var libraryRoom: CGFloat { TextScale.current == 1 ? .infinity : max(160, windowSize.height * 0.38) }

    private static func libraryHeight(_ prefs: LibraryPrefs) -> CGFloat {
        let row = 8 + textScaled(24), title = 12 + max(textScaled(14), CountBadge.Size.small.height)
        var height = title
        guard !prefs.folded else { return height }
        height += CGFloat(prefs.pinned.count) * row
        if !prefs.more.isEmpty {
            height += title + 10 + (prefs.showsMore ? CGFloat(prefs.more.count) * row : 0)
        }
        return height
    }

    private func change(_ edit: (inout LibraryPrefs) -> Void) {
        var next = closing ?? app.library
        edit(&next)
        let now = Self.libraryHeight(closing ?? app.library)
        if Self.libraryHeight(next) >= now {
            closing = nil
            withAnimation(Motion.expand) { app.libraryPrefs = next }
        } else {
            withAnimation(Motion.collapse, completionCriteria: .logicallyComplete) {
                closing = next
            } completion: {
                guard closing == next else { return }
                app.libraryPrefs = next
                closing = nil
            }
        }
    }

    private func libraryRow(_ page: LibraryPage) -> some View {
        let pinned = app.libraryPrefs.pins.contains(page)
        return sidebarRow(.library(page), page.title, page.symbol, badge: page.count(store), tint: page.tint)
        .steadyMenu {
            Button(pinned ? "Move to More" : "Pin to Library", systemImage: pinned ? "pin.slash" : "pin") {
                change { $0.setPinned(page, !pinned) }
            }
        }
    }

    private var footer: some View {
            VStack(spacing: 0) {
                LiveCallSlot()
                UpdateNoticeButton()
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
                        .help(String(localized: "Settings") + (AppAction.settings.combo.map { " (\($0.display))" } ?? ""))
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
