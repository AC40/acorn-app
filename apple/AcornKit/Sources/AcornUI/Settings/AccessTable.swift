import SwiftUI

/// How many rows of a group show before "Show more": with 80 secrets, the
/// page must still show what else there is.
private let firstRows = 8

/// What the user looks for on the page: by name, and by who has it.
struct AccessFilter: Equatable {
    enum Show: String, CaseIterable, Identifiable {
        case everything, some, none
        var id: String { rawValue }
        var title: String {
            switch self {
            case .everything: String(localized: "Everything")
            case .some: String(localized: "Only for some bots")
            case .none: String(localized: "For no bot")
            }
        }
    }

    var query = ""
    var show = Show.everything
    var isOn: Bool { !query.trimmed.isEmpty || show != .everything }

    @MainActor func matches(_ item: AccessItem, _ store: AcornStore) -> Bool {
        switch show {
        case .everything: break
        case .some: if store.share(of: item) != .some { return false }
        case .none: if store.share(of: item) != .none { return false }
        }
        let words = query.lowercased().split(whereSeparator: \.isWhitespace)
        guard !words.isEmpty else { return true }
        var text = store.title(of: item)
        if case .secret(let id) = item, let label = store.secrets.first(where: { $0.id == id })?.label { text += " " + label }
        text = text.lowercased()
        return words.allSatisfy { text.contains($0) }
    }
}

/// A group of the page as it shows now.
struct AccessPart: Identifiable, Equatable {
    var group: AccessGroup
    var items: [AccessItem]
    /// Behind "Show more".
    var rest: [AccessItem]
    /// It has a last row to show more or fewer.
    var folds: Bool
    var id: AccessGroup { group }

    init?(_ group: AccessGroup, all: [AccessItem], open: Bool) {
        guard !all.isEmpty else { return nil }
        self.group = group
        // One or two more rows are not worth a click.
        folds = all.count > firstRows + 2
        items = folds && !open ? Array(all.prefix(firstRows)) : all
        rest = folds && !open ? Array(all.dropFirst(firstRows)) : []
    }

    var foldTitle: String { rest.isEmpty ? String(localized: "Show Fewer") : String(localized: "Show \(rest.count) More") }
}

/// Settings › Access: every bot and everything it may use, in one table.
struct AccessView: View {
    @Environment(AcornStore.self) private var store
    @State private var opened: AccessItem?
    @State private var filter = AccessFilter()
    @State private var unfolded: Set<AccessGroup> = []
    /// The room, not the size class: a sheet on the iPad counts as compact.
    @State private var width: CGFloat?
    private var isWide: Bool { width.map { $0 >= 480 } ?? Self.startsWide }
    #if os(iOS)
    private static let startsWide = false
    #else
    private static let startsWide = true
    #endif

    var body: some View {
        let all = AccessGroup.allCases.map { ($0, $0.items(store)) }
        let parts = all.compactMap { group, items in
            AccessPart(group, all: filter.isOn ? items.filter { filter.matches($0, store) } : items, open: unfolded.contains(group))
        }
        VStack(alignment: .leading, spacing: 16) {
            if store.bots.isEmpty, !store.hasLoaded {
                SkeletonRows(count: 6)
            } else if store.bots.isEmpty {
                EmptyStateView(symbol: "person.2", title: String(localized: "No bots yet"), message: String(localized: "Make a bot, and this page shows what it may use."))
            } else {
                #if os(macOS)
                if filter.isOn || all.reduce(0, { $0 + $1.1.count }) > 12 { search }
                #endif
                if parts.isEmpty {
                    EmptyStateView(symbol: "magnifyingglass", title: String(localized: "Nothing found"), message: String(localized: "Try another name, or show everything.")) {
                        Button("Show Everything") { filter = AccessFilter() }.buttonStyle(.acornSecondary(small: true))
                    }
                } else if isWide {
                    AccessTable(parts: parts, open: { opened = $0 }, fold: fold)
                } else {
                    ForEach(parts) { part in
                        SettingsGroup(part.group.title) {
                            ForEach(Array(part.items.enumerated()), id: \.element) { i, item in
                                if i > 0 { RowDivider(inset: 54) }
                                Button { opened = item } label: { AccessRow(item: item) }.buttonStyle(.acornRow)
                            }
                            if part.folds {
                                RowDivider(inset: 54)
                                FoldRow(title: part.foldTitle, inset: 54) { fold(part.group) }
                            }
                        }
                    }
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width = $0 }
        #if os(iOS)
        .modifier(PageSearch(isOn: filter.isOn || all.reduce(0) { $0 + $1.1.count } > 12, text: $filter.query, prompt: String(localized: "Find a service or a secret")))
        .toolbar {
            ToolbarItem(placement: .topBarTrailing) {
                Menu("Show", systemImage: "line.3.horizontal.decrease") {
                    Picker("Show", selection: $filter.show) { ForEach(AccessFilter.Show.allCases) { Text($0.title).tag($0) } }.pickerStyle(.inline)
                }
                .tint(filter.show == .everything ? nil : AcornColor.accent)
                .accessibilityValue(filter.show.title)
                .accessibilityIdentifier("access.show")
            }
        }
        #endif
        .task(id: store.hasLoaded) { await store.refreshAccess() }
        .sheet(item: $opened) { AccessSheet(item: $0) }
    }

    #if os(macOS)
    private var search: some View {
        HStack(spacing: Space.s) {
            SearchField(String(localized: "Find a service or a secret"), text: $filter.query).accessibilityIdentifier("access.search")
            PopUpPicker(String(localized: "Show"), selection: $filter.show) { ForEach(AccessFilter.Show.allCases) { Text($0.title).tag($0) } }
                .environment(\.popUpsAreDrawn, true).fixedSize()
                .accessibilityIdentifier("access.show")
        }
    }
    #endif

    private func fold(_ group: AccessGroup) {
        Motion.toggle(opening: !unfolded.contains(group)) { unfolded.formSymmetricDifference([group]) }
    }
}

/// Things down, bots across. The names and "All" stay while the bots scroll
/// sideways, and the bots stay on top while the page scrolls down.
private struct AccessTable: View {
    var parts: [AccessPart]
    var open: (AccessItem) -> Void
    var fold: (AccessGroup) -> Void
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @State private var hovered: String?
    @State private var room: CGFloat = 0

    /// The rows of both halves, which must agree on every height.
    private enum Row: Identifiable {
        case title(AccessGroup), item(AccessItem), fold(AccessPart)
        var id: String {
            switch self {
            case .title(let g): "title." + g.rawValue
            case .item(let i): i.id
            case .fold(let p): "fold." + p.group.rawValue
            }
        }
    }
    /// More bots follow at the right edge.
    @State private var hasMore = false
    private var rows: [Row] { parts.flatMap { [.title($0.group)] + $0.items.map(Row.item) + ($0.folds ? [.fold($0)] : []) } }

    private func height(_ r: Row) -> CGFloat { if case .title = r { 24 + textScaled(16) } else { 14 + textScaled(24) } }
    private var head: CGFloat { 44 + textScaled(32) }
    private var allWidth: CGFloat { max(44, textScaled(46)) }

    /// The narrowest a bot may be. Many bots stand closer.
    /// Ten fit in the window as it opens.
    private var least: CGFloat { store.bots.count > 6 ? max(43, textScaled(43)) : max(58, textScaled(64)) }
    /// The width of a bot. When not all fit, half of one shows at the edge: a
    /// clean cut there would hide that more bots follow.
    private var column: CGFloat {
        guard room > 0, CGFloat(store.bots.count) * least > room + 1 else { return least }
        return max(least, room / (max(1, (room / least - 0.5).rounded(.down)) + 0.5))
    }
    private var overflows: Bool { room > 0 && CGFloat(store.bots.count) * column > room + 1 }

    var body: some View {
        let rows = rows
        // How far the head can go down: to the last row.
        let travel = rows.reduce(0) { $0 + height($1) } - 2 * height(.title(.abilities))
        SettingsGroup(footer: String(localized: "Choose a name for more. A new connection and a new secret start open for all bots, unless you choose the bots when you add them.")) {
            HStack(alignment: .top, spacing: 0) {
                VStack(alignment: .leading, spacing: 0) {
                    HStack(alignment: .bottom, spacing: 0) {
                        Spacer(minLength: 0)
                        if store.bots.count > 1 {
                            VStack(spacing: 4) {
                                Image(systemName: "person.2").font(.system(size: 14, weight: .medium)).foregroundStyle(AcornColor.inkSecondary).frame(height: 28)
                                Text("All").font(.acornMicro).foregroundStyle(AcornColor.inkSecondary).lineLimit(2, reservesSpace: true)
                            }
                            .frame(width: allWidth)
                            .accessibilityHidden(true)
                        }
                    }
                    .padding(.bottom, 6)
                    .frame(height: head, alignment: .bottom)
                    .staysOnTop(travel: travel)
                    ForEach(rows) { r in
                        HStack(spacing: 0) {
                            name(r)
                            if store.bots.count > 1 { all(r).frame(width: allWidth) }
                        }
                        .modifier(TableRow(height: height(r), line: line(r), lit: hovered == r.id, hover: { hover(r, $0) }))
                    }
                }
                .frame(minWidth: 184 + (store.bots.count > 1 ? allWidth : 0), maxWidth: .infinity, alignment: .leading)
                ScrollView(.horizontal, showsIndicators: overflows) {
                    VStack(alignment: .leading, spacing: 0) {
                        HStack(spacing: 0) { ForEach(store.bots) { header($0).frame(width: column) } }
                            .padding(.bottom, 6)
                            .frame(height: head, alignment: .bottom)
                            .staysOnTop(travel: travel)
                        ForEach(rows) { r in
                            HStack(spacing: 0) { ForEach(store.bots) { cell(r, $0).frame(width: column) } }
                                .modifier(TableRow(height: height(r), line: line(r), lit: hovered == r.id, hover: { hover(r, $0) }))
                        }
                    }
                }
                .scrollBounceBehavior(.basedOnSize, axes: .horizontal)
                .onScrollGeometryChange(for: Bool.self) { $0.contentOffset.x + $0.containerSize.width < $0.contentSize.width - 4 } action: { _, more in hasMore = more }
                // More bots follow: the columns fade out at the edge.
                .mask {
                    HStack(spacing: 0) {
                        Color.black
                        LinearGradient(colors: [.black, .black.opacity(hasMore ? 0.1 : 1)], startPoint: .leading, endPoint: .trailing).frame(width: 28)
                    }
                    .animation(Motion.fade, value: hasMore)
                }
                .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { room = $0 }
                .frame(maxWidth: CGFloat(store.bots.count) * least)
                .layoutPriority(1)
            }
            .padding(.bottom, 6)
        }
    }

    /// A title has no line over it: its space parts the groups.
    private func line(_ r: Row) -> Bool { if case .title = r { false } else { true } }

    private func hover(_ r: Row, _ over: Bool) {
        if case .title = r { return }
        if over { hovered = r.id } else if hovered == r.id { hovered = nil }
    }

    // MARK: The first columns

    @ViewBuilder private func name(_ r: Row) -> some View {
        switch r {
        case .title(let g):
            Text(g.title).acornSectionLabel().groupRow(vertical: 0).padding(.bottom, 6)
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .bottomLeading)
                .accessibilityAddTraits(.isHeader)
        case .fold(let part):
            Button { fold(part.group) } label: {
                FoldTitle(title: part.foldTitle).padding(.leading, Space.m + 22 + Space.s)
                    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityIdentifier("access.fold.\(part.group.rawValue)")
        case .item(let item):
            let state = store.state(of: item)
            Button { open(item) } label: {
                HStack(spacing: Space.s) {
                    AccessIcon(item: item, size: 22)
                    VStack(alignment: .leading, spacing: 0) {
                        Text(store.title(of: item)).font(item.isSecret ? .acornMono : .acornCallout).foregroundStyle(AcornColor.ink)
                            .lineLimit(1).truncationMode(.middle).minimumScaleFactor(0.8)
                        if let d = store.distinction(of: item) { Text(d).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary).lineLimit(1).truncationMode(.middle) }
                    }
                    if state.level != .works { Circle().fill(state.color).frame(width: 6, height: 6) }
                    Spacer(minLength: 0)
                }
                .padding(.leading, Space.m)
                .frame(maxHeight: .infinity)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help(store.title(of: item) + (state.text.isEmpty ? "" : ". " + state.text))
            .accessibilityLabel("\(store.title(of: item)). \(state.text). \(BotFaces.words(store.bots(with: item), isAll: store.isEverybodys(item)))")
        }
    }

    @ViewBuilder private func all(_ r: Row) -> some View {
        switch r {
        case .title, .fold: Color.clear
        case .item(let item): AccessCell(item: item, bot: nil)
        }
    }

    // MARK: The bots

    @ViewBuilder private func cell(_ r: Row, _ bot: Bot) -> some View {
        switch r {
        case .title: Color.clear
        case .item(let item): AccessCell(item: item, bot: bot)
        case .fold(let part):
            // What the hidden rows hold for this bot.
            let n = part.rest.count { store.allows($0, bot) }
            Text(part.rest.isEmpty ? "" : "+\(n)").font(.acornMicro).foregroundStyle(n > 0 ? AcornColor.inkSecondary : AcornColor.inkTertiary)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .help("\(bot.name) has \(n) of these \(part.rest.count)")
                .accessibilityLabel("\(bot.name) has \(n) of \(part.rest.count) more")
        }
    }

    private func header(_ bot: Bot) -> some View {
        Button { app.openBotSettings(bot.id, .access) } label: {
            VStack(spacing: 4) {
                BlobView(avatar: bot.avatar, animated: false).frame(width: 28, height: 28)
                Text(bot.name).font(.acornMicro).foregroundStyle(AcornColor.inkSecondary)
                    .lineLimit(2, reservesSpace: true).multilineTextAlignment(.center).truncationMode(.tail)
            }
            .padding(.horizontal, 1)
            .frame(maxWidth: .infinity)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help("Settings of \(bot.name)")
        .accessibilityLabel("Settings of \(bot.name)")
    }
}

/// One half of a row. The light under the pointer is a plain band, so that both
/// halves look like one.
private struct TableRow: ViewModifier {
    var height: CGFloat
    var line: Bool
    var lit: Bool
    var hover: (Bool) -> Void

    func body(content: Content) -> some View {
        content
            .frame(maxWidth: .infinity, minHeight: height, maxHeight: height)
            .background { Rectangle().fill(AcornColor.control).opacity(lit ? 1 : 0) }
            .overlay(alignment: .top) { if line { Divider() } }
            .onHover(perform: hover)
    }
}

/// One crossing of the table: may this bot use this thing? Without a bot: all of them.
private struct AccessCell: View {
    var item: AccessItem
    var bot: Bot?
    @Environment(AcornStore.self) private var store
    @State private var wish: Bool?
    @State private var hovered = false

    private var share: AcornStore.Share {
        if let wish { return wish ? .all : .none }
        return bot.map { store.allows(item, $0) ? store.accessNote(item, $0) == nil ? .all : .some : .none } ?? store.share(of: item)
    }

    var body: some View {
        let share = share, who = bot?.name ?? String(localized: "All bots"), note = bot.flatMap { store.accessNote(item, $0) }
        // A bot that has a part of it loses it with a click; "All" gives it to the rest.
        Button { store.setAccess(item, bot: bot, on: bot == nil ? share != .all : share == .none, wish: $wish) } label: {
            ShareMark(share: share, tint: bot == nil ? AcornColor.accent : AcornColor.moss, hovered: hovered)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hovered = $0 }
        .animation(Motion.quick, value: share)
        .help(bot == nil ? (share == .all ? String(localized: "Turn off for all bots") : String(localized: "Turn on for all bots")) : (share == .none ? String(localized: "\(who): \(store.title(of: item)) is off") : String(localized: "\(who): \(store.title(of: item)) is on")) + (note.map { ". \($0)" } ?? ""))
        .accessibilityLabel("\(store.title(of: item)) for \(who)")
        .accessibilityValue(share == .all ? String(localized: "On") : share == .some ? note ?? String(localized: "Some") : String(localized: "Off"))
        .accessibilityAddTraits(.isToggle)
        .accessibilityIdentifier("access.\(item.id).\(bot?.handle ?? "all")")
    }
}
