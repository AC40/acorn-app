import AcornKit
import SwiftUI

/// A row that is being dragged: "acorn-row|<table>|<row>". Other text that
/// is dropped here is ignored.
enum RowDrag {
    static func text(_ table: PageTableStore, _ row: String) -> String { "acorn-row|\(table.id)|\(row)" }
    static func row(_ items: [String], _ table: PageTableStore) -> String? {
        guard let p = items.first?.components(separatedBy: "|"), p.count == 3, p[0] == "acorn-row", p[1] == table.id, table.row(p[2]) != nil else { return nil }
        return p[2]
    }
}

/// Cards in columns, one column for each choice. A card moves by dragging,
/// with ⌥ and the arrow keys, or from its menu.
struct DataBoardView: View {
    var table: PageTableStore
    var ref: DataViewRef
    var result: DataViewCache.Result
    var full: Bool
    /// Sorted by a column: cards change their column, not their order.
    var sorted: Bool
    @Environment(\.pageData) private var context
    @State private var selected: String?
    @State private var target: String?
    @State private var width: CGFloat = 0
    @FocusState private var focused: Bool

    #if os(macOS)
    private static let inlineCards = 8
    private static var narrow: CGFloat { textScaled(196) }
    private static var wide: CGFloat { textScaled(260) }
    #else
    private static let inlineCards = 6
    private static var narrow: CGFloat { textScaled(230) }
    private static var wide: CGFloat { textScaled(300) }
    #endif

    private var readOnly: Bool { context?.readOnly ?? true }

    var body: some View {
        if let by = result.plan.group {
            let groups = DataGroup.make(by, result.rows, showsEmpty: true)
            let w = columnWidth(groups.count)
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(alignment: .top, spacing: 10) {
                    ForEach(groups) { g in column(g, by, groups, w) }
                }
                .padding(.bottom, 2)
                .frame(maxHeight: full ? .infinity : nil, alignment: .top)
            }
            .scrollBounceBehavior(.basedOnSize, axes: .horizontal)
            .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width = $0 }
            .modifier(BoardKeys(focused: $focused) { key($0, groups, by) })
            .animation(Motion.gentle(Motion.standard), value: result.version)
            .accessibilityElement(children: .contain).accessibilityLabel("Board \(table.info.title)")
        }
    }

    private func columnWidth(_ n: Int) -> CGFloat {
        guard n > 0, width > 0 else { return Self.wide }
        return min(max((width - CGFloat(n - 1) * 10) / CGFloat(n), Self.narrow), n < 3 ? 340 : Self.wide)
    }

    private func column(_ g: DataGroup, _ by: PageColumn, _ all: [DataGroup], _ w: CGFloat) -> some View {
        let cards = full ? g.rows : Array(g.rows.prefix(Self.inlineCards))
        return VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 6) {
                if let o = g.option { OptionPill(option: o) } else { Text(g.title).font(.acornCaption.weight(.semibold)).foregroundStyle(AcornColor.inkSecondary).lineLimit(1) }
                Text("\(g.rows.count)").font(.acornCaption.monospacedDigit()).foregroundStyle(AcornColor.inkTertiary)
                Spacer(minLength: 0)
                if !readOnly {
                    Button { context?.sheet = .add(table, g.value.isNull ? [:] : [by.id: g.value]) } label: { Image(systemName: "plus") }
                        .buttonStyle(.acornIcon(size: 22)).help("Add to \(g.title)").accessibilityLabel("Add to \(g.title)")
                }
            }
            .frame(minHeight: 24)
            .accessibilityElement(children: .contain).accessibilityAddTraits(.isHeader)
            if full {
                ScrollView(.vertical, showsIndicators: false) { LazyVStack(spacing: 7) { list(cards, g, by, all) }.padding(1).padding(.bottom, 20) }
            } else {
                VStack(spacing: 7) {
                    list(cards, g, by, all)
                    if g.rows.count > cards.count {
                        Button("\(g.rows.count - cards.count) More") { context?.expanded = ref }
                            .buttonStyle(.acornLink).padding(.vertical, 4)
                    }
                }
            }
            if g.rows.isEmpty {
                Text("Nothing here").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                    .frame(maxWidth: .infinity, minHeight: 44)
            }
        }
        .padding(8)
        .frame(width: w, alignment: .top)
        .frame(maxHeight: full ? .infinity : nil, alignment: .top)
        .acornSurface(AcornColor.sunken.opacity(0.7), radius: Radius.m, stroke: target == g.id ? AcornColor.accent : AcornColor.hairline, lineWidth: target == g.id ? 1.5 : 1)
        .dropDestination(for: String.self) { items, _ in
            guard !readOnly, let id = RowDrag.row(items, table) else { return false }
            move(id, to: g, by, before: nil)
            return true
        } isTargeted: { on in target = on ? g.id : target == g.id ? nil : target }
    }

    private func list(_ cards: [PageDataRow], _ g: DataGroup, _ by: PageColumn, _ all: [DataGroup]) -> some View {
        ForEach(cards) { r in
            card(r)
                .modifier(CardDrag(text: readOnly ? nil : RowDrag.text(table, r.id)) { items in
                    guard let id = RowDrag.row(items, table), id != r.id else { return false }
                    move(id, to: g, by, before: r.id)
                    return true
                })
                .contextMenu { menu(r, g, by, all) }
                .accessibilityActions {
                    if !readOnly { ForEach(all.filter { $0.id != g.id }) { other in Button("Move to \(other.title)") { move(r.id, to: other, by, before: nil) } } }
                }
                .transition(.opacity)
        }
    }

    private func card(_ r: PageDataRow) -> some View {
        let title = DataCells.titleColumn(result.plan.columns)
        let rest = result.plan.columns.filter { c in
            c.id != title?.id && c.id != result.plan.group?.id && r.cells[c.id] != nil
        }.prefix(6)
        let numbers = rest.filter { $0.type == .number }
        let others = rest.filter { $0.type != .number }.prefix(4)
        return VStack(alignment: .leading, spacing: 5) {
            Text(DataCells.title(r, result.plan.columns)).font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink).lineLimit(3)
                .frame(maxWidth: .infinity, alignment: .leading)
            if !numbers.isEmpty {
                Text(numbers.map { c in (c.unit == nil ? c.name + " " : "") + DataCells.display(c, r.cells[c.id]) }.joined(separator: " · "))
                    .font(.acornCaption.monospacedDigit()).foregroundStyle(AcornColor.inkSecondary).lineLimit(4)
            }
            ForEach(Array(others)) { c in
                HStack(spacing: 5) {
                    if c.type != .choice && c.type != .checkbox {
                        Image(systemName: c.type.symbol).font(.system(size: 9.5)).foregroundStyle(AcornColor.inkTertiary).frame(width: 13)
                    }
                    DataValueView(column: c, value: r.cells[c.id], font: .acornCaption)
                    if c.type == .checkbox { Text(c.name).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1) }
                }
            }
        }
        .padding(10)
        .acornSurface(radius: Radius.s, stroke: selected == r.id && focused ? AcornColor.accent : AcornColor.hairline, lineWidth: selected == r.id && focused ? 1.5 : 1)
        .contentShape(Rectangle())
        .onTapGesture { selected = r.id; focused = true; context?.sheet = .row(table, r.id) }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(DataCells.title(r, result.plan.columns))
        .accessibilityValue(rest.map { "\($0.name) \(DataCells.display($0, r.cells[$0.id]))" }.joined(separator: ", "))
        .accessibilityAddTraits(.isButton)
    }

    @ViewBuilder private func menu(_ r: PageDataRow, _ g: DataGroup, _ by: PageColumn, _ all: [DataGroup]) -> some View {
        Button("Open", systemImage: "arrow.up.left.and.arrow.down.right") { context?.sheet = .row(table, r.id) }
        if !readOnly {
            Menu("Move To", systemImage: "arrow.right") {
                ForEach(all.filter { $0.id != g.id }) { other in Button(other.title) { move(r.id, to: other, by, before: nil) } }
            }
            Divider()
            Button("Delete", systemImage: "trash", role: .destructive) { table.delete([r.id]) }
        }
    }

    private func move(_ id: String, to g: DataGroup, _ by: PageColumn, before: String?) {
        target = nil
        let place: PageTableStore.Move? = sorted ? nil
            : before.map { .init(before: $0) } ?? g.rows.last { $0.id != id }.map { .init(after: $0.id) }
        let stays = table.row(id)?.cells[by.id].map { $0 == g.value } ?? g.value.isNull
        table.edit(id, stays ? [:] : [by.id: g.value], move: place)
        Haptics.tap()
    }

    // MARK: Keys

    private func key(_ k: BoardKeys.Key, _ groups: [DataGroup], _ by: PageColumn) -> Bool {
        let at = groups.enumerated().lazy.compactMap { i, g in g.rows.firstIndex { $0.id == selected }.map { (i, $0) } }.first
        guard let (x, y) = at else {
            guard case .select = k, let first = groups.first(where: { !$0.rows.isEmpty })?.rows.first else { return false }
            selected = first.id
            return true
        }
        let id = groups[x].rows[y].id
        switch k {
        case .select(let dx, let dy):
            if dy != 0 {
                if groups[x].rows.indices.contains(y + dy) { selected = groups[x].rows[y + dy].id }
            } else {
                var i = x + dx
                while groups.indices.contains(i), groups[i].rows.isEmpty { i += dx }
                if groups.indices.contains(i) { selected = groups[i].rows[min(y, groups[i].rows.count - 1)].id }
            }
        case .move(let dx, let dy):
            guard !readOnly else { return false }
            if dx != 0 {
                if groups.indices.contains(x + dx) { move(id, to: groups[x + dx], by, before: nil) }
            } else if !sorted, groups[x].rows.indices.contains(y + dy) {
                let other = groups[x].rows[y + dy].id
                table.edit(id, [:], move: dy < 0 ? .init(before: other) : .init(after: other))
            }
        case .open: context?.sheet = .row(table, id)
        case .delete: if !readOnly { table.delete([id]) }
        }
        return true
    }
}

private struct CardDrag: ViewModifier {
    var text: String?
    var drop: ([String]) -> Bool

    func body(content: Content) -> some View {
        if let text {
            content.draggable(text).dropDestination(for: String.self) { items, _ in drop(items) }
        } else { content }
    }
}

private struct BoardKeys: ViewModifier {
    enum Key { case select(Int, Int), move(Int, Int), open, delete }
    var focused: FocusState<Bool>.Binding
    var act: (Key) -> Bool

    func body(content: Content) -> some View {
        #if os(macOS)
        content
            .focusable().focused(focused).focusEffectDisabled()
            .onKeyPress(phases: [.down, .repeat]) { p in
                let mods = p.modifiers.subtracting([.numericPad, .capsLock])
                guard mods.isEmpty || mods == .option || mods == .command else { return .ignored }
                func arrow(_ x: Int, _ y: Int) -> Bool { mods == .command ? false : act(mods == .option ? .move(x, y) : .select(x, y)) }
                let done: Bool = switch p.key {
                case .leftArrow: arrow(-1, 0)
                case .rightArrow: arrow(1, 0)
                case .upArrow: arrow(0, -1)
                case .downArrow: arrow(0, 1)
                case .return, .space: act(.open)
                case .delete, .deleteForward: mods == .command ? act(.delete) : false
                default: false
                }
                return done ? .handled : .ignored
            }
        #else
        content
        #endif
    }
}
