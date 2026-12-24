#if os(iOS)
import SwiftUI

// MARK: - iPad

/// Sidebar · chat · details, as on the Mac. In a narrow window the iPhone's
/// tabs take over (see `PadNavigation`).
struct PadMainView: View {
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @State private var columns = NavigationSplitViewVisibility.all

    /// Sidebar, details, and still a readable chat between them.
    static let panelFitsFrom: CGFloat = 1080
    static let panelWidth: CGFloat = 340

    var body: some View {
        // The details are no `.inspector`: a system column reports its state
        // back, and two owners of one switch chase each other.
        HStack(spacing: 0) {
            NavigationSplitView(columnVisibility: $columns) {
                PhoneBotList().navigationSplitViewColumnWidth(min: 270, ideal: 310, max: 360)
            } detail: {
                // One stack for each page: what was pushed on one is not on the next.
                NavigationStack(path: pushed) {
                    detail.navigationDestination(for: TaskRoute.self) { PhoneTask(taskId: $0.id) }
                }
                .id(app.selection)
            }
            .navigationSplitViewStyle(.balanced)
            if app.hasPanel, let content = panel {
                HStack(spacing: 0) {
                    Rectangle().fill(AcornColor.hairline).frame(width: 1).ignoresSafeArea()
                    PadPanel(content: content)
                }
                .frame(width: content.isWide ? 400 : Self.panelWidth)
                .transition(.opacity)
            }
        }
        .background(AcornColor.canvas.ignoresSafeArea())
        .onGeometryChange(for: Bool.self) { $0.size.width >= Self.panelFitsFrom } action: { app.panelFits = $0 }
        .onChange(of: columns, initial: true) { app.showsPadSidebar = columns != .detailOnly }
        .onChange(of: app.sidebarToggleToken) { withAnimation(Motion.gentle(Motion.standard)) { columns = columns == .detailOnly ? .all : .detailOnly } }
    }

    private var panel: PadPanel.Content? {
        if let p = app.panel { return .work(p) }
        guard app.showsInspector else { return nil }
        return app.selectedBot.map { .bot($0.id) } ?? app.selectedGroup.map { .group($0.id) }
    }

    /// A task that has no place beside the chat is a page over it.
    private var pushed: Binding<[TaskRoute]> {
        Binding { !app.hasPanel ? app.openTask.map { [TaskRoute(id: $0)] } ?? [] : [] } set: { path in
            if path.isEmpty, !app.hasPanel { app.openTask = nil }
        }
    }

    @ViewBuilder private var detail: some View {
        switch app.selection {
        case .bot(let id):
            if let bot = store.bot(id) { PhoneThread(bot: bot) } else { EmptyStateView(symbol: "questionmark", title: "Bot not found", message: "It may have been deleted.") }
        case .group(let id):
            if let group = store.group(id) { PhoneGroupThread(group: group) } else { EmptyStateView(symbol: "questionmark", title: "Group not found", message: "It may have been deleted.") }
        case .inbox, nil: MainChrome(underTitle: true) { InboxView() }
        case .routines: LibraryPageView(page: .routines)
        case .tasks: LibraryPageView(page: .tasks)
        case .meetings: LibraryPageView(page: .meetings)
        case .meeting(let id): MainChrome { MeetingView(meetingId: id).id(id) }
        case .files: LibraryPageView(page: .files)
        case .connections: LibraryPageView(page: .connections)
        case .secrets: LibraryPageView(page: .secrets)
        case .skills: LibraryPageView(page: .skills)
        case .usage: LibraryPageView(page: .usage)
        case .pages, .page: LibraryPageView(page: .pages)
        }
    }
}

/// The column beside the chat: its details, a background task or a side question.
struct PadPanel: View {
    enum Content: Hashable {
        case bot(String), group(String), work(PanelContent)
        /// A thread needs more room than the details.
        var isWide: Bool { if case .work = self { true } else { false } }
    }

    var content: Content
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store

    var body: some View {
        Group {
            switch content {
            case .work(let p): PanelView(content: p)
            case .bot(let id): details { if let bot = store.bot(id) { BotInspector(bot: bot) } }
            case .group(let id): details { if let group = store.group(id) { GroupInspector(group: group) } }
            }
        }
        .environment(\.horizontalSizeClass, .compact)
        .background(AcornColor.canvas.ignoresSafeArea())
        .id(content)
    }

    private func details(@ViewBuilder _ inner: () -> some View) -> some View {
        NavigationStack {
            inner()
                .navigationTitle("Details")
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .topBarTrailing) {
                        Button { Motion.toggle(opening: false) { app.showsSidePanel = false } } label: { Image(systemName: "xmark") }
                            .accessibilityLabel("Hide details")
                            .accessibilityIdentifier("details.close")
                    }
                }
        }
    }
}

// MARK: - Rows of the sidebar

/// The mark of the open page in the iPad's sidebar.
struct PadRowBackground: ViewModifier {
    var isOpen: Bool

    func body(content: Content) -> some View {
        content
            .listRowBackground(ZStack {
                AcornColor.canvas
                if isOpen { RoundedRectangle(cornerRadius: Radius.l, style: .continuous).fill(AcornColor.accentSoft).padding(.horizontal, 6) }
            })
            .listRowSeparator(isOpen ? .hidden : .automatic)
            .accessibilityAddTraits(isOpen ? .isSelected : [])
    }
}

private struct PadPageRow: View {
    /// The page beside the sidebar. nil: Settings, a sheet over both.
    var item: SidebarItem?
    var title: String
    var symbol: String
    var tint: Color
    var badge = 0
    /// The count holds something that waits for an answer.
    var waiting = false
    @Environment(AppModel.self) private var app

    var body: some View {
        Button { if let item { app.selection = item } else { app.openSettings() } } label: {
            HStack(spacing: 12) {
                IconTile(symbol: symbol, tint: tint)
                Text(title).font(.acornBody).foregroundStyle(AcornColor.ink)
                Spacer(minLength: 8)
                CountBadge(badge, waiting ? .waiting : .news)
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .listRowInsets(EdgeInsets(top: 7, leading: 14, bottom: 7, trailing: 16))
        // First: of two of these, the inner one counts.
        .listRowSeparator(.hidden)
        .modifier(PadRowBackground(isOpen: item != nil && app.selection == item))
        .accessibilityIdentifier("sidebar.\(title.lowercased())")
    }
}

struct PadInboxRow: View {
    @Environment(AcornStore.self) private var store

    var body: some View {
        PadPageRow(item: .inbox, title: "Inbox", symbol: "tray.fill", tint: store.pendingApprovals.isEmpty ? AcornColor.accent : AcornColor.amber, badge: store.inboxCount, waiting: !store.pendingApprovals.isEmpty)
    }
}

struct PadLibraryRows: View {
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store

    var body: some View {
        Section {
            Text("Library").font(.acornCaption.weight(.semibold)).foregroundStyle(AcornColor.inkSecondary)
                .accessibilityAddTraits(.isHeader)
                .listRowInsets(EdgeInsets(top: 20, leading: 16, bottom: 4, trailing: 16))
                .listRowBackground(Color.clear)
                .listRowSeparator(.hidden)
            ForEach(PhoneLibrary.Page.allCases, id: \.self) { p in
                PadPageRow(item: p.sidebarItem, title: p.title, symbol: p.symbol, tint: p.tint, badge: p == .tasks ? store.openTasks.count : p == .meetings ? store.meetings.now.count : 0)
            }
            PadPageRow(item: nil, title: "Settings", symbol: "gearshape.fill", tint: AcornColor.inkSecondary)
        }
        .listSectionSeparator(.hidden)
    }
}

/// A page of the Library, pushed on the iPhone and beside the sidebar on the iPad.
struct LibraryPageView: View {
    var page: PhoneLibrary.Page

    var body: some View {
        MainChrome {
            switch page {
            case .routines: RoutinesView()
            case .tasks: TasksView()
            case .meetings: MeetingsView()
            case .files: FilesView()
            case .pages: PagesLibraryView()
            case .skills: SkillsView()
            case .usage: UsageView()
            case .connections: ConnectionsView()
            case .secrets: SecretsView()
            }
        }
    }
}

/// The banner and the errors, unless the page beside this one has them.
struct PadOptional<Content: View>: View {
    var plain: Bool
    @ViewBuilder var content: Content

    var body: some View {
        if plain { content } else { MainChrome { content } }
    }
}

// MARK: - The window

/// Follows the width of the window, and holds what the keyboard opens.
struct PadAdaptive: ViewModifier {
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @Environment(\.horizontalSizeClass) private var width
    @Environment(\.scenePhase) private var phase

    private var wants: Bool { UIDevice.current.userInterfaceIdiom == .pad && width == .regular }

    func body(content: Content) -> some View {
        @Bindable var app = app
        content
            // iOS takes pictures of an app it has put away, in every size and
            // both ways up. Those are no new width.
            .onChange(of: phase == .background ? app.isWide : wants, initial: true) { _, wide in app.setWide(wide) }
            .onAppear { app.openSettingsWindow = { [weak app] in app?.openSettings() } }
            .modifier(PadMenuState(app: app))
            .sheet(isPresented: $app.showsPadSettings) {
                NavigationStack(path: $app.phoneSettingsPath) {
                    SettingsList().toolbar { ToolbarItem(placement: .cancellationAction) { Button("Done") { app.showsPadSettings = false }.accessibilityIdentifier("settings.done") } }
                }
                .presentationSizing(.form)
                .environment(store).environment(app)
            }
            .overlay {
                if app.showsCommandPalette { CommandPalette().transition(.identity) }
            }
    }
}

/// The menu bar of the iPad; an iPhone has none and works nothing out for it.
private struct PadMenuState: ViewModifier {
    var app: AppModel
    func body(content: Content) -> some View {
        if UIDevice.current.userInterfaceIdiom == .pad { content.publishesMenuState(app, showsSidebar: app.showsPadSidebar) } else { content }
    }
}

extension AppModel {
    func openSettings() {
        if isWide { showsPadSettings = true } else { phoneTab = .settings }
    }
}
#endif
