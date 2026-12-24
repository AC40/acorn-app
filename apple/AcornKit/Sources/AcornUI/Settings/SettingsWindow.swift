#if os(macOS)
import AppKit
import SwiftUI

/// The Mac Settings window (⌘,): the pages in groups on the left with a
/// search field over them, the page on the right. It opens on the page that
/// was shown last.
public struct MacSettingsView: View {
    @Environment(AppModel.self) private var app
    @AppStorage("settings.section") private var stored: SettingsSection = .overview
    @AppStorage("appearance") private var appearance: AppearanceMode = .system

    /// `initial`: open there instead of on the last page.
    public init(initial: SettingsSection? = nil) {
        if let initial { UserDefaults.standard.set(initial.rawValue, forKey: "settings.section") }
    }

    static let minSize = CGSize(width: 640, height: 420)

    public var body: some View {
        Group {
            if let store = app.store {
                SettingsWindowContent(section: $stored).environment(store)
            } else {
                EmptyStateView(symbol: "server.rack", title: "Not connected", message: "Connect to an Acorn server first.")
            }
        }
        .frame(minWidth: Self.minSize.width, idealWidth: 860, maxWidth: .infinity, minHeight: Self.minSize.height, idealHeight: 640, maxHeight: .infinity)
        .background(ResizableWindow(minSize: Self.minSize))
        .overlay(alignment: .top) { if let store = app.store { SettingsErrorToast(store: store) } }
        .overlay(alignment: .bottom) { NoticeToast().animation(Motion.exit, value: app.notice) }
        .undoToasts()
        // The sidebar and the page go up to the window's top edge.
        .ignoresSafeArea(.container, edges: .top)
        .acornThemed(window: true)
        // The app's light or dark choice holds here too, not only in the main window.
        .preferredColorScheme(appearance.colorScheme)
    }
}

/// What went wrong with a switch in this window.
private struct SettingsErrorToast: View {
    @Bindable var store: AcornStore
    var body: some View { ErrorToast(error: $store.lastError).padding(.top, 44).animation(Motion.enter, value: store.lastError) }
}

/// The Settings scene makes a window of one size; this one can be resized.
private struct ResizableWindow: NSViewRepresentable {
    var minSize: CGSize

    final class Reader: NSView {
        var minSize = CGSize.zero
        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            guard let window else { return }
            window.styleMask.insert([.resizable, .fullSizeContentView])
            window.titlebarAppearsTransparent = true
            window.titleVisibility = .hidden
            window.isMovableByWindowBackground = true
            window.contentMinSize = minSize
        }
    }

    func makeNSView(context: Context) -> Reader {
        let v = Reader()
        v.minSize = minSize
        return v
    }
    func updateNSView(_ v: Reader, context: Context) {}
}

/// A text of a row in the sidebar.
private struct SidebarText: View {
    var text: Text
    var font: Font
    var color: Color
    var isSelected: Bool

    init(_ text: Text, _ font: Font, _ color: Color, selected: Bool) {
        self.text = text
        self.font = font
        self.color = color
        isSelected = selected
    }
    init(_ text: String, _ font: Font, _ color: Color, selected: Bool) { self.init(Text(text), font, color, selected: selected) }

    var body: some View { text.font(font).foregroundStyle(color.inRow(selected: isSelected)) }
}

private struct SettingsWindowContent: View {
    @Binding var section: SettingsSection
    @Environment(AppModel.self) private var app
    @State private var query = ""
    @State private var chosen: String?
    @State private var target: SettingsTarget?
    @State private var token = 0
    @FocusState private var focus: Field?

    private enum Field { case search, list }
    private enum Choice: Hashable { case page(SettingsSection), hit(String) }

    var body: some View {
        HStack(spacing: 0) {
            sidebar
                .frame(width: min(textScaled(224), 300))
                .background(AcornColor.pane)
            Divider()
            page
        }
        .onAppear {
            take()
            if focus == nil { focus = .list }
        }
        .onChange(of: app.settingsToken) { take() }
        // ⌘F: the search field, as in System Settings.
        .background { Button("Search Settings") { focus = .search }.keyboardShortcut("f").opacity(0).accessibilityHidden(true) }
    }

    /// A page or a row that something else asked for.
    private func take() {
        guard let t = app.settingsTarget else { return }
        app.settingsTarget = nil
        query = ""
        show(t)
    }

    private func show(_ t: SettingsTarget) {
        if SettingsSection.visible.contains(t.section) { section = t.section }
        target = t
        token += 1
    }

    // MARK: Sidebar

    private var results: [SettingsEntry] { SettingsCatalog.search(query) }
    /// The row that is marked: a page under another one marks that.
    private var current: SettingsSection { section.parent ?? section }
    private var searching: Bool { !query.trimmingCharacters(in: .whitespaces).isEmpty }

    private var sidebar: some View {
        let hits = results
        return VStack(spacing: 0) {
            SearchField("Search", text: $query)
                .focused($focus, equals: .search)
                .accessibilityLabel("Search settings")
                .accessibilityIdentifier("settings.search")
                .onKeyPress(.downArrow) { move(1, in: hits); return .handled }
                .onKeyPress(.upArrow) { move(-1, in: hits); return .handled }
                .onKeyPress(.escape) {
                    guard !query.isEmpty else { return .ignored }
                    query = ""
                    return .handled
                }
                .onSubmit { if let hit = hits.first(where: { $0.id == chosen }) ?? hits.first { open(hit) } }
                .padding(.horizontal, 12).padding(.top, 44).padding(.bottom, 8)
            list(hits)
        }
        // No hit is marked while typing: the list reports a click only when
        // it changes the selection, so a marked first hit could not be
        // opened with a click. ↩ opens the first hit, ↓ goes into the hits.
        .onChange(of: query) { chosen = nil }
    }

    private func pageRow(_ s: SettingsSection) -> some View {
        HStack(spacing: 7) {
            IconTile(symbol: s.symbol, tint: s.tint, size: 21)
            SidebarText(s.title, .acornBody, AcornColor.ink, selected: s == current)
            Spacer(minLength: 0)
            if s == .agents { AgentUpdatesBadge() }
        }
        .tag(Choice.page(s))
        .accessibilityIdentifier("settings.page.\(s.rawValue)")
    }

    private func list(_ hits: [SettingsEntry]) -> some View {
        let selection = Binding<Choice?>(get: { searching ? chosen.map(Choice.hit) : Choice.page(current) }, set: { select($0, hits) })
        return List(selection: selection) {
            if searching {
                if hits.isEmpty {
                    Text("No setting found. Try another word.").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                ForEach(hits) { hit in hitRow(hit).tag(Choice.hit(hit.id)) }
            } else {
                ForEach(SettingsCategory.allCases) { category in
                    Section {
                        ForEach(category.sections) { s in pageRow(s) }
                    } header: {
                        if let title = category.title { Text(title).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary) }
                    }
                }
            }
        }
        .listStyle(.sidebar)
        .scrollContentBackground(.hidden)
        .focused($focus, equals: .list)
        .accessibilityIdentifier("settings.sidebar")
    }

    private func hitRow(_ hit: SettingsEntry) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            SidebarText(Text(Image(systemName: hit.symbol)), .system(size: 11, weight: .semibold), AcornColor.inkSecondary, selected: hit.id == chosen)
                .frame(width: textScaled(16))
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 1) {
                SidebarText(hit.title, .acornBody, AcornColor.ink, selected: hit.id == chosen)
                if hit.path != hit.title { SidebarText(hit.path, .acornMicro, AcornColor.inkSecondary, selected: hit.id == chosen) }
            }
            .fixedSize(horizontal: false, vertical: true)
        }
        .padding(.vertical, 2)
        .frame(maxWidth: .infinity, alignment: .leading)
        .contentShape(Rectangle())
        // A click always opens the hit, also the one the search already
        // marked (the list does not report a click on its selected row).
        // A bot's settings open in the main window: only with a click or ↩.
        .simultaneousGesture(TapGesture().onEnded { open(hit) })
        .accessibilityElement(children: .combine)
    }

    private func select(_ choice: Choice?, _ hits: [SettingsEntry]) {
        switch choice {
        case .page(let s)?:
            section = s
            target = nil
            token += 1
        case .hit(let id)?:
            chosen = id
            if let hit = hits.first(where: { $0.id == id }), case .settings(let t) = hit.place { show(t) }
        case nil: break
        }
    }

    private func move(_ by: Int, in hits: [SettingsEntry]) {
        if searching {
            guard !hits.isEmpty else { return }
            let i = hits.firstIndex { $0.id == chosen } ?? -1
            let hit = hits[max(0, min(hits.count - 1, i + by))]
            select(.hit(hit.id), hits)
            Speak.now(hit.path == hit.title ? hit.title : "\(hit.title), \(hit.path)")
        } else {
            focus = .list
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

    private var header: some View {
        HStack(alignment: .center, spacing: 12) {
            IconTile(symbol: section.symbol, tint: section.tint, size: 36)
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 6) {
                    if let parent = section.parent {
                        Button(parent.title) { select(.page(parent), []) }.buttonStyle(.plain).foregroundStyle(AcornColor.inkSecondary)
                            .accessibilityHint("Goes back to it")
                        RowChevron()
                    }
                    Text(section.title).foregroundStyle(AcornColor.ink).accessibilityAddTraits(.isHeader)
                }
                .font(.acornTitle)
                SettingsPurpose(section: section)
            }
        }
    }

    /// The table of all bots takes the room there is; text and switches read better in a column.
    private var pageWidth: CGFloat { textScaled(section == .access ? 1100 : 680) }

    private var page: some View {
        VStack(spacing: 0) {
            header
                // In line with the page below it, also in a wide window.
                .padding(.horizontal, 24).frame(maxWidth: pageWidth, alignment: .leading).frame(maxWidth: .infinity)
                // Below the title bar, level with the search field.
                .padding(.top, 36).padding(.bottom, 14)
            Divider()
            SettingsPageScroll(target: target?.section == section ? target : nil, token: token) {
                SettingsSectionView(section).padding(24).frame(maxWidth: pageWidth, alignment: .leading).frame(maxWidth: .infinity)
            }
            // Each page starts at its top.
            .id(section)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(AcornColor.canvas)
    }
}
#endif
