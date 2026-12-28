#if os(macOS)
import AppKit
import SwiftUI

/// The Mac Settings window (⌘,), built as System Settings is: the pages on the
/// left with a search field over them, the page on the right, its title and
/// the way back in the toolbar. It opens on the page that was shown last.
public struct MacSettingsView: View {
    @Environment(AppModel.self) private var app
    @AppStorage("settings.section") private var stored: SettingsSection = .general
    @AppStorage("appearance") private var appearance: AppearanceMode = .system

    public init() {}

    static let minSize = CGSize(width: 760, height: 420)
    /// The groups fill the window, so that they always start under the arrows
    /// of the toolbar. A wider window would only pull the switches away from
    /// their names.
    static var maxWidth: CGFloat { min(textScaled(960), 1300) }

    public var body: some View {
        Group {
            if let store = app.store {
                SettingsWindowContent(section: $stored).environment(store)
            } else {
                EmptyStateView(symbol: "server.rack", title: String(localized: "Not connected"), message: String(localized: "Connect to an Acorn server first."))
            }
        }
        .frame(minWidth: Self.minSize.width, idealWidth: 920, maxWidth: Self.maxWidth, minHeight: Self.minSize.height, idealHeight: 640, maxHeight: .infinity)
        .background(ResizableWindow(minSize: Self.minSize, maxWidth: Self.maxWidth))
        .overlay(alignment: .top) { if let store = app.store { SettingsErrorToast(store: store) } }
        .overlay(alignment: .bottom) { NoticeToast() }
        .undoToasts()
        .acornThemed(window: true)
        // The app's light or dark choice holds here too, not only in the main window.
        .preferredColorScheme(appearance.colorScheme)
    }
}

/// What went wrong with a switch in this window.
private struct SettingsErrorToast: View {
    var store: AcornStore
    var body: some View { ErrorToast(store.lastError, clear: store.clearError).padding(.top, 44).animation(Motion.enter, value: store.lastError) }
}

/// The Settings scene makes a window of one size; this one can be
/// resized, up to a width.
private struct ResizableWindow: NSViewRepresentable {
    var minSize: CGSize
    var maxWidth: CGFloat

    final class Reader: NSView {
        var minSize = CGSize.zero
        var maxWidth = CGFloat.infinity { didSet { if maxWidth != oldValue { limit() } } }

        func limit() {
            guard let window else { return }
            window.contentMaxSize = CGSize(width: maxWidth, height: .greatestFiniteMagnitude)
            // A window that was wider before, or on a day with larger text.
            let size = window.contentLayoutRect.size
            if window.frame.width > maxWidth { window.setContentSize(CGSize(width: maxWidth, height: size.height)) }
        }

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            guard let window else { return }
            window.styleMask.insert([.resizable, .fullSizeContentView])
            // The Settings scene would put the title over the toolbar.
            window.toolbarStyle = .unified
            window.contentMinSize = minSize
            window.collectionBehavior.insert(.fullScreenNone)
            limit()
        }
    }

    func makeNSView(context: Context) -> Reader {
        let v = Reader()
        v.minSize = minSize
        v.maxWidth = maxWidth
        return v
    }
    func updateNSView(_ v: Reader, context: Context) { v.maxWidth = maxWidth }
}

/// The pages that were open, for the arrows in the toolbar.
struct SettingsHistory: Equatable {
    private(set) var back: [SettingsSection] = []
    private(set) var forward: [SettingsSection] = []

    /// Leaves `page` for another one.
    mutating func leave(_ page: SettingsSection) {
        back.append(page)
        forward = []
    }
    mutating func goBack(from page: SettingsSection) -> SettingsSection? {
        guard let to = back.popLast() else { return nil }
        forward.append(page)
        return to
    }
    mutating func goForward(from page: SettingsSection) -> SettingsSection? {
        guard let to = forward.popLast() else { return nil }
        back.append(page)
        return to
    }
}

private struct SettingsWindowContent: View {
    @Binding var section: SettingsSection
    @Environment(AppModel.self) private var app
    @State private var query = ""
    @State private var chosen: String?
    @State private var target: SettingsTarget?
    @State private var token = 0
    @State private var history = SettingsHistory()
    /// The large title of the page has left the window: the toolbar names it.
    @State private var isPastHero = false
    @FocusState private var focus: Field?

    private enum Field { case search, list }
    private static var sidebarWidth: CGFloat { min(textScaled(220), 300) }

    var body: some View {
        NavigationSplitView(columnVisibility: .constant(.all)) {
            sidebar
                .toolbar(removing: .sidebarToggle)
                .navigationSplitViewColumnWidth(min: Self.sidebarWidth, ideal: Self.sidebarWidth, max: Self.sidebarWidth)
        } detail: {
            page
        }
        .acornWindowBackground()
        .onAppear {
            take()
            if focus == nil { focus = .list }
        }
        .onChange(of: app.settingsToken) { take() }
        .onChange(of: app.store?.deviceRights, initial: true) { if app.store?.shows(section) == false { section = .general } }
        // ⌘F: the search field, as in System Settings.
        .background { Button("Search Settings") { focus = .search }.keyboardShortcut("f").opacity(0).accessibilityHidden(true) }
        .task { await app.store?.loadTroubles() }
    }

    /// A page or a row that something else asked for.
    private func take() {
        guard let t = app.settingsTarget else { return }
        app.settingsTarget = nil
        query = ""
        show(t)
    }

    private func show(_ t: SettingsTarget) {
        if SettingsSection.visible.contains(t.section), t.section != section {
            history.leave(section)
            section = t.section
        }
        target = t
        token += 1
    }

    private func go(_ to: SettingsSection?) {
        guard let to else { return }
        section = to
        target = nil
        token += 1
    }

    // MARK: Sidebar

    /// The row that is marked: a page under another one marks that.
    private var current: SettingsSection { section.parent ?? section }
    private var searching: Bool { !query.trimmingCharacters(in: .whitespaces).isEmpty }

    private var sidebar: some View {
        let groups = searching ? SettingsHits.groups(app.searchSettings(query)) : []
        let hits = groups.flatMap(\.rows)
        return ScrollViewReader { proxy in
            ScrollView {
                VStack(alignment: .leading, spacing: 14) {
                    if searching { results(groups) } else { pages }
                }
                .padding(.horizontal, 10).padding(.bottom, 12)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .onChange(of: chosen) { if let chosen { proxy.scrollTo(chosen) } }
        }
        .focusable()
        .focusEffectDisabled()
        .focused($focus, equals: .list)
        .onKeyPress(.downArrow) { move(1, in: hits); return .handled }
        .onKeyPress(.upArrow) { move(-1, in: hits); return .handled }
        .accessibilityIdentifier("settings.sidebar")
        .safeAreaBar(edge: .top) {
            SearchField(String(localized: "Search"), text: $query)
                .focused($focus, equals: .search)
                .accessibilityLabel("Search settings")
                .accessibilityIdentifier("settings.search")
                .onKeyPress(.downArrow) { move(1, in: hits); return .handled }
                .onKeyPress(.upArrow) { move(-1, in: hits); return .handled }
                .onSubmit { if let hit = hits.first(where: { $0.id == chosen }) ?? hits.first { open(hit) } }
                .padding(.horizontal, 10).padding(.bottom, 8)
        }
        // No hit is marked while typing: ↩ opens the first one, ↓ goes into them.
        .onChange(of: query) { chosen = nil }
    }

    private var pages: some View {
        ForEach(app.settingsCategories) { category in
            VStack(alignment: .leading, spacing: 1) {
                if let title = category.title {
                    // Starts where the tiles of the rows start.
                    Text(title).acornSectionLabel().accessibilityAddTraits(.isHeader)
                        .padding(.horizontal, 7).padding(.bottom, 3)
                }
                ForEach(app.pages(category)) { s in
                    SettingsSidebarRow(isSelected: s == current) { show(.init(s)) } label: {
                        IconTile(symbol: s.symbol, tint: s.tint, size: 21)
                        Text(s.title).font(.acornBody).foregroundStyle(AcornColor.ink).lineLimit(1)
                        Spacer(minLength: 0)
                        if s == .agents { AgentUpdatesBadge() }
                        if app.store?.troubledPages.contains(s) == true { SettingsTroubleDot() }
                    }
                    .accessibilityIdentifier("settings.page.\(s.rawValue)")
                }
            }
        }
    }

    /// The hits below the page they are on.
    @ViewBuilder private func results(_ groups: [SettingsHits]) -> some View {
        if groups.isEmpty {
            Text("No results").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).padding(.horizontal, 8)
        }
        ForEach(groups) { group in
            VStack(spacing: 1) {
                SettingsSidebarRow(isSelected: chosen == group.page.id) { open(group.page) } label: {
                    IconTile(symbol: group.page.symbol, tint: group.page.tint, size: 21)
                    Text(SettingsCatalog.marked(group.page.title, query)).font(.acornBody).foregroundStyle(AcornColor.ink)
                    Spacer(minLength: 0)
                }
                .id(group.page.id)
                ForEach(group.hits) { hit in
                    SettingsSidebarRow(isSelected: chosen == hit.id) { open(hit) } label: {
                        Text(SettingsCatalog.marked(hit.title, query)).font(.acornCallout).foregroundStyle(AcornColor.ink)
                            .lineLimit(2).multilineTextAlignment(.leading)
                            .padding(.leading, textScaled(21) + 7)
                        Spacer(minLength: 0)
                    }
                    .id(hit.id)
                    .accessibilityLabel("\(hit.title), \(hit.path)")
                }
            }
        }
    }

    private func move(_ by: Int, in hits: [SettingsEntry]) {
        if searching {
            guard !hits.isEmpty else { return }
            let i = hits.firstIndex { $0.id == chosen } ?? -1
            let hit = hits[max(0, min(hits.count - 1, i + by))]
            chosen = hit.id
            // A bot's settings open in the main window: only with a click or ↩.
            if case .settings(let t) = hit.place { show(t) }
            Speak.now(hit.path == hit.title ? hit.title : "\(hit.title), \(hit.path)")
        } else {
            focus = .list
            let all = SettingsCategory.allCases.flatMap(app.pages)
            guard let i = all.firstIndex(of: current), all.indices.contains(i + by) else { return }
            show(.init(all[i + by]))
            Speak.now(all[i + by].title)
        }
    }

    private func open(_ hit: SettingsEntry) {
        chosen = hit.id
        switch hit.place {
        case .settings(let t): show(t)
        case .bot: app.open(setting: hit)
        }
    }

    // MARK: Page

    /// From the edge of the column to the arrows in the toolbar: the groups start there too.
    private static let inset: CGFloat = 10
    /// The same for the last thing in the toolbar, as the search field of Shortcuts.
    private static let trailingInset: CGFloat = 8
    private var showsHero: Bool { section.purpose != nil && !isPastHero }

    private var page: some View {
        SettingsPageScroll(target: target?.section == section ? target?.spot : nil, token: token, isPastHero: $isPastHero) {
            VStack(alignment: .leading, spacing: 26) {
                SettingsHero(section: section)
                SettingsSectionView(section)
            }
            .padding(.leading, Self.inset).padding(.trailing, Self.trailingInset).padding(.top, 8).padding(.bottom, 28)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        // Each page starts at its top.
        .id(section)
        .modifier(FadesUnderToolbar())
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        // By itself the column has the color of the system's windows.
        .background { if !AcornTheme.current.isTranslucent { AcornColor.canvas.ignoresSafeArea() } }
        .navigationTitle(section.title)
        .toolbar(removing: showsHero ? .title : nil)
        .toolbar {
            ToolbarItemGroup(placement: .navigation) {
                Button("Back", systemImage: "chevron.left") { go(history.goBack(from: section) ?? section.parent) }
                    .disabled(history.back.isEmpty && section.parent == nil).keyboardShortcut("[")
                    .accessibilityIdentifier("settings.back")
                Button("Forward", systemImage: "chevron.right") { go(history.goForward(from: section)) }
                    .disabled(history.forward.isEmpty).keyboardShortcut("]")
                    .accessibilityIdentifier("settings.forward")
            }
        }
    }
}

/// No band and no line under the toolbar: the page itself fades out before it
/// reaches the arrows and the title. A mask, not a layer of the window's color
/// over the page: that one is seen as a rectangle in a see-through theme.
private struct FadesUnderToolbar: ViewModifier {
    func body(content: Content) -> some View {
        content
            .scrollEdgeEffectHidden(true, for: .top)
            .mask {
                GeometryReader { g in
                    let bar = g.safeAreaInsets.top
                    VStack(spacing: 0) {
                        // Nothing shows behind the title; the fade ends where a page starts.
                        Color.clear.frame(height: bar * 0.7)
                        LinearGradient(colors: [.clear, .black], startPoint: .top, endPoint: .bottom).frame(height: bar * 0.3 + 8)
                        Color.black
                    }
                    .ignoresSafeArea()
                }
            }
            .toolbarBackgroundVisibility(.hidden, for: .windowToolbar)
    }
}

/// A row of the list of pages. Gray when it is selected, as in System Settings:
/// a `List` would paint it in the accent color of the Mac.
private struct SettingsSidebarRow<Label: View>: View {
    var isSelected: Bool
    var action: () -> Void
    @ViewBuilder var label: Label

    var body: some View {
        Button(action: action) {
            HStack(spacing: 8) { label }
                .padding(.horizontal, 7).padding(.vertical, 5)
                .frame(maxWidth: .infinity, alignment: .leading)
                .acornSurface(isSelected ? AcornColor.control : .clear, radius: Radius.s, stroke: .clear)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(isSelected ? .isSelected : [])
    }
}
#endif
