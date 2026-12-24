import AcornKit
import SwiftUI

/// Which cell of a table is selected, and what is being typed. It lives
/// outside the cells, so a change from elsewhere never takes the text away.
@Observable
final class DataGridModel {
    struct Cell: Hashable { var row: String; var column: String }
    struct Editing: Equatable {
        var cell: Cell
        var text: String
        /// What the cell held when the user began.
        var seen: JSONValue?
        var problem: String?
    }

    var selected: Cell?
    var editing: Editing?
}

/// A table with fixed rows and a first column that stays in place. It draws
/// only the rows on screen, so 2,000 rows scroll like 20. Mac: click selects,
/// double-click, Return or typing edits, arrows and Tab move. iPhone: a tap
/// edits, on the first column it opens the row.
struct DataTableView: View {
    var table: PageTableStore
    var ref: DataViewRef
    var result: DataViewCache.Result
    var full: Bool
    @Environment(\.pageData) private var context
    @State private var model = DataGridModel()
    @State private var width: CGFloat = 0
    @State private var window = 0..<60
    @State private var side: CGFloat = 0
    @State private var position = ScrollPosition(edge: .top)
    @State private var place = Place()
    @FocusState private var focused: Bool
    @FocusState private var typing: Bool
    #if os(macOS)
    @ScaledMetric private var rowHeight: CGFloat = 32
    private static let inlineRows = 25
    #else
    @ScaledMetric(relativeTo: .callout) private var rowHeight: CGFloat = 44
    private static let inlineRows = 12
    #endif

    /// Where the reader is; not drawn, so it is no view state.
    final class Place { var y: CGFloat = 0; var height: CGFloat = 600; var lines: [Line] = [] }

    enum Line: Identifiable, Equatable {
        case group(id: String, option: PageColumnOption?, title: String, count: Int)
        case row(PageDataRow)
        var id: String {
            switch self {
            case .group(let id, _, _, _): "group-" + id
            case .row(let r): r.id
            }
        }
    }

    private var readOnly: Bool { context?.readOnly ?? true }
    private var columns: [PageColumn] { result.plan.columns }

    private var lines: [Line] {
        let rows = full ? result.rows : Array(result.rows.prefix(Self.inlineRows))
        guard let g = result.plan.group else { return rows.map(Line.row) }
        return DataGroup.make(g, rows, all: result.rows, showsEmpty: false).flatMap { group in
            [Line.group(id: group.id, option: group.option, title: group.title, count: group.count)] + group.rows.map(Line.row)
        }
    }

    var body: some View {
        let lines = lines
        let widths = laidOut
        VStack(spacing: 0) {
            HStack(spacing: 0) {
                if let first = columns.first { header(first, widths[first.id] ?? 120) }
                HStack(spacing: 0) { ForEach(columns.dropFirst()) { header($0, widths[$0.id] ?? 100) } }
                    .offset(x: -side)
                    .frame(minWidth: 0, maxWidth: .infinity, alignment: .leading)
                    .clipped()
            }
            .frame(height: rowHeight)
            .background(AcornColor.sunken)
            RowDivider(inset: 0)
            if full {
                ScrollView(.vertical) { rows(lines, widths) }
                    .scrollPosition($position)
                    .onScrollGeometryChange(for: Range<Int>.self) { g in
                        place.y = g.contentOffset.y
                        place.height = g.containerSize.height
                        // In steps, so scrolling changes the state only now and then.
                        let step = 12
                        let from = max(0, Int(g.contentOffset.y / rowHeight) - step) / step * step
                        let to = (Int((g.contentOffset.y + g.containerSize.height) / rowHeight) + 2 * step) / step * step
                        return from..<max(from, to)
                    } action: { _, new in window = new }
                    .onChange(of: lines) { old, new in keepPlace(old, new) }
            } else {
                rows(lines, widths)
            }
            if !full, result.rows.count > Self.inlineRows {
                RowDivider(inset: 0)
                DataShowAll(ref: ref, total: result.rows.count)
            }
            if let p = model.editing?.problem {
                RowDivider(inset: 0)
                Label(p, systemImage: "exclamationmark.circle").font(.acornCaption).foregroundStyle(AcornColor.rust)
                    .frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal, 10).padding(.vertical, 7)
            }
        }
        .background(AcornColor.surface)
        .acornClipped(radius: Radius.m)
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width = $0 }
        .modifier(GridKeys(focused: $focused, act: key, copy: copyText))
        .onChange(of: typing) { was, now in if was, !now { leaveField() } }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Table \(table.info.title), \(result.rows.count) rows")
    }

    // MARK: Layout

    /// Column widths; when there is room to spare, text columns take it.
    private var laidOut: [String: CGFloat] {
        var w = result.widths
        guard width > 0, let first = columns.first else { return w }
        let total = columns.reduce(0) { $0 + (w[$1.id] ?? 100) }
        if total < width {
            let wide = columns.filter { $0.type == .text }
            let takers = wide.isEmpty ? columns : wide
            for c in takers { w[c.id, default: 100] += (width - total) / CGFloat(takers.count) }
        } else {
            // The first column stays in place: leave room to see the others.
            w[first.id] = min(w[first.id] ?? 120, max(110, width * 0.44))
        }
        return w
    }

    private func rows(_ lines: [Line], _ widths: [String: CGFloat]) -> some View {
        let shown = full ? window.clamped(to: 0..<lines.count) : 0..<lines.count
        let height = CGFloat(lines.count) * rowHeight
        return HStack(alignment: .top, spacing: 0) {
            if let first = columns.first {
                stack(lines, shown, height) { line in
                    switch line {
                    case .group(_, let option, let title, let count):
                        HStack(spacing: 7) {
                            if let option { OptionPill(option: option) } else { Text(title).font(.acornCaption.weight(.semibold)).foregroundStyle(AcornColor.inkSecondary).lineLimit(1) }
                            Text("\(count)").font(.acornCaption.monospacedDigit()).foregroundStyle(AcornColor.inkTertiary)
                        }
                        .padding(.horizontal, 10)
                        .frame(width: widths[first.id] ?? 120, height: rowHeight, alignment: .leading)
                        .background(AcornColor.sunken.opacity(0.6))
                        .accessibilityElement(children: .combine).accessibilityAddTraits(.isHeader)
                    case .row(let r): cell(r, first, widths[first.id] ?? 120, isFirst: true)
                    }
                }
                .overlay(alignment: .trailing) { Rectangle().fill(AcornColor.hairline).frame(width: columns.count > 1 ? 1 : 0) }
            }
            if columns.count > 1 {
                ScrollView(.horizontal, showsIndicators: false) {
                    stack(lines, shown, height) { line in
                        switch line {
                        case .group:
                            Color.clear.frame(width: columns.dropFirst().reduce(0) { $0 + (widths[$1.id] ?? 100) }, height: rowHeight).background(AcornColor.sunken.opacity(0.6))
                        case .row(let r):
                            HStack(spacing: 0) { ForEach(columns.dropFirst()) { cell(r, $0, widths[$0.id] ?? 100, isFirst: false) } }
                        }
                    }
                }
                .scrollBounceBehavior(.basedOnSize, axes: .horizontal)
                .onScrollGeometryChange(for: CGFloat.self) { max(0, $0.contentOffset.x) } action: { _, x in side = x }
                .frame(height: height)
            }
        }
    }

    /// The lines on screen, at their place in a column as high as all of them.
    private func stack(_ lines: [Line], _ shown: Range<Int>, _ height: CGFloat, @ViewBuilder _ line: @escaping (Line) -> some View) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(lines[shown]) { l in
                line(l).overlay(alignment: .bottom) { if l.id != lines.last?.id { Rectangle().fill(AcornColor.hairline).frame(height: 1) } }
            }
        }
        .padding(.top, CGFloat(shown.lowerBound) * rowHeight)
        .frame(height: height, alignment: .top)
    }

    /// Rows added or taken away above the reader do not move what they read.
    private func keepPlace(_ old: [Line], _ new: [Line]) {
        let top = Int(place.y / rowHeight)
        guard top > 0, old.indices.contains(top), let now = new.firstIndex(where: { $0.id == old[top].id }), now != top else { return }
        // Sorting again is a new list, not a shift.
        guard abs(now - top) <= abs(new.count - old.count) else { return }
        position.scrollTo(y: place.y + CGFloat(now - top) * rowHeight)
    }

    // MARK: Header

    private func header(_ c: PageColumn, _ width: CGFloat) -> some View {
        let sort = context?[ref].sort ?? result.plan.sort.first
        let isOn = sort?.column.id == c.id
        return Menu {
            ForEach([false, true], id: \.self) { down in
                Button(DataViewHeader.order(c, down), systemImage: down ? "arrow.down" : "arrow.up") { context?[ref].sort = DataSort(column: c, descending: down) }
            }
            if context?[ref].sort != nil { Button("As on the Page") { context?[ref].sort = nil } }
        } label: {
            HStack(spacing: 4) {
                if c.type == .number { Spacer(minLength: 0) }
                Text(c.name).font(.acornCaption.weight(.semibold)).foregroundStyle(isOn ? AcornColor.accent : AcornColor.inkSecondary).lineLimit(1)
                if isOn { Image(systemName: sort?.descending == true ? "arrow.down" : "arrow.up").font(.system(size: 9, weight: .bold)).foregroundStyle(AcornColor.accent) }
                if c.type != .number { Spacer(minLength: 0) }
            }
            .padding(.horizontal, 10)
            .frame(width: width, height: rowHeight)
            .contentShape(Rectangle())
        }
        .menuStyle(.button).buttonStyle(.plain).menuIndicator(.hidden)
        .accessibilityLabel("\(c.name), column\(isOn ? ", sorted" : "")").accessibilityHint("Sorts the table")
    }

    // MARK: Cells

    private func cell(_ r: PageDataRow, _ c: PageColumn, _ width: CGFloat, isFirst: Bool) -> some View {
        let id = DataGridModel.Cell(row: r.id, column: c.id)
        let value = r.cells[c.id]
        let isSelected = model.selected == id
        let isEditing = model.editing?.cell == id
        return Group {
            if isEditing, inField(c) {
                TextField(c.name, text: Binding(get: { model.editing?.text ?? "" }, set: { model.editing?.text = $0; model.editing?.problem = nil }))
                    .textFieldStyle(.plain).font(.acornCallout).labelsHidden()
                    .multilineTextAlignment(c.type == .number ? .trailing : .leading)
                    .focused($typing)
                    .onSubmit { commit(then: .down) }
                    #if os(macOS)
                    .onExitCommand { cancel() }
                    .onKeyPress(.tab, phases: .down) { p in commit(then: p.modifiers.contains(.shift) ? .left : .right); return .handled }
                    #else
                    .keyboardType(c.type == .number ? .numbersAndPunctuation : c.type == .link ? .URL : .default)
                    .submitLabel(.done)
                    #endif
                    .onAppear { typing = true }
            } else {
                HStack(spacing: 6) {
                    #if os(macOS)
                    DataValueView(column: c, value: value)
                    if isFirst {
                        Spacer(minLength: 0)
                        openButton(r)
                    }
                    #else
                    // A phone is narrow: the name may take two lines, and a tap on it opens the row.
                    DataValueView(column: c, value: value, lines: isFirst ? 2 : 1)
                    #endif
                }
            }
        }
        .padding(.horizontal, 10)
        .frame(width: width, height: rowHeight, alignment: c.type == .number && !isFirst ? .trailing : .leading)
        .background(isEditing ? AcornColor.surface : isSelected ? AcornColor.accentSoft : .clear)
        .acornOutline(radius: Radius.xs, stroke: isEditing && model.editing?.problem != nil ? AcornColor.rust : isSelected || isEditing ? AcornColor.accent : .clear, lineWidth: 1.5)
        .contentShape(Rectangle())
        .modifier(CellTap(select: { select(id) }, edit: { tapped(r, c, isFirst) }, enabled: !isEditing))
        .contextMenu { menu(r, c) }
        .popover(isPresented: Binding(get: { isEditing && !inField(c) }, set: { if !$0, model.editing?.cell == id { cancel() } }), arrowEdge: .bottom) {
            if c.type == .choice {
                OptionPicker(column: c, value: value?.stringValue) { save(r, c, $0.map(JSONValue.string)) }
            } else {
                DateEditor(value: value?.stringValue) { save(r, c, $0.map(JSONValue.string)) }
            }
        }
        .accessibilityElement(children: isEditing ? .contain : .ignore)
        .accessibilityLabel("\(c.name): \(DataCells.display(c, value).isEmpty ? "empty" : DataCells.display(c, value))")
        .accessibilityAddTraits(isSelected ? [.isButton, .isSelected] : .isButton)
        .accessibilityHint(readOnly ? "" : c.type == .checkbox ? "Changes the checkbox" : "Edits the value")
        .accessibilityAction { tapped(r, c, isFirst) }
        .accessibilityAction(named: "Open row") { context?.sheet = .row(table, r.id) }
    }

    private func tapped(_ r: PageDataRow, _ c: PageColumn, _ isFirst: Bool) {
        #if os(iOS)
        if isFirst { context?.sheet = .row(table, r.id); return }
        #endif
        begin(r, c)
    }

    #if os(macOS)
    private func openButton(_ r: PageDataRow) -> some View {
        Button { context?.sheet = .row(table, r.id) } label: {
            Image(systemName: "arrow.up.left.and.arrow.down.right").font(.system(size: 9.5, weight: .semibold)).foregroundStyle(AcornColor.inkTertiary)
                .frame(width: 20, height: rowHeight).contentShape(Rectangle())
        }
        .buttonStyle(.plain).help("Open row").accessibilityHidden(true)
        .opacity(model.selected?.row == r.id ? 1 : 0)
    }
    #endif

    @ViewBuilder private func menu(_ r: PageDataRow, _ c: PageColumn) -> some View {
        Button("Open Row", systemImage: "arrow.up.left.and.arrow.down.right") { context?.sheet = .row(table, r.id) }
        Button("Copy", systemImage: "doc.on.doc") { Clipboard.copy(DataCells.text(c, r.cells[c.id])) }
        if let url = c.type == .link ? DataCells.url(r.cells[c.id]) : nil { Link(destination: url) { Label("Open Link", systemImage: "arrow.up.right.square") } }
        if !readOnly {
            Button("Add Row Below", systemImage: "plus") { context?.sheet = .add(table, [:]) }
            Divider()
            Button("Delete Row", systemImage: "trash", role: .destructive) { table.delete([r.id]) }
        }
    }

    // MARK: Editing

    /// Short values are typed in the cell; long texts open the row.
    private func inField(_ c: PageColumn) -> Bool { [.text, .number, .person, .link].contains(c.type) }

    private func select(_ id: DataGridModel.Cell) {
        if model.editing != nil, model.editing?.cell != id { commit(then: nil) }
        model.selected = id
        focused = true
    }

    private func begin(_ r: PageDataRow, _ c: PageColumn, typed: String? = nil) {
        guard !readOnly else { context?.sheet = .row(table, r.id); return }
        if model.editing != nil { commit(then: nil) }
        let id = DataGridModel.Cell(row: r.id, column: c.id), value = r.cells[c.id]
        model.selected = id
        if c.type == .checkbox {
            table.edit(r.id, [c.id: value == true ? .null : true])
            Haptics.selection()
            return
        }
        if c.type == .text, let s = value?.stringValue, s.contains("\n") || s.count > 160 {
            context?.sheet = .row(table, r.id)
            return
        }
        model.editing = .init(cell: id, text: typed ?? DataCells.editText(c, value), seen: value)
    }

    private func save(_ r: PageDataRow, _ c: PageColumn, _ value: JSONValue?) {
        let seen = model.editing?.seen
        model.editing = nil
        table.edit(r.id, [c.id: value ?? .null], seen: [c.id: seen ?? .null])
        focused = true
    }

    /// Saves what was typed. Text that does not fit stays in the field, with the reason.
    @discardableResult
    private func commit(then move: Step?) -> Bool {
        guard let e = model.editing, let c = table.info.columns.first(where: { $0.id == e.cell.column }) else { model.editing = nil; return true }
        guard inField(c) else { model.editing = nil; return true }
        // Nothing typed: nothing to save, whatever changed elsewhere.
        if e.text != DataCells.editText(c, e.seen) {
            do {
                let v = try DataCells.parse(c, e.text)
                table.edit(e.cell.row, [c.id: v ?? .null], seen: [c.id: e.seen ?? .null])
            } catch {
                model.editing?.problem = error.message
                Haptics.warning()
                return false
            }
        }
        model.editing = nil
        #if os(macOS)
        focused = true
        if let move { step(move) }
        #endif
        return true
    }

    private func cancel() {
        model.editing = nil
        focused = true
    }

    /// The field lost the keyboard (a click elsewhere, the keyboard went away).
    private func leaveField() {
        guard let e = model.editing, !commit(then: nil) else { return }
        context?.data.notice = PageDataNotice(.failed, "“\(e.text.prefix(40))” was not saved. \(model.editing?.problem ?? "")")
        model.editing = nil
    }

    // MARK: Keys (Mac)

    enum Step { case up, down, left, right }

    private func step(_ s: Step) {
        let rows = lines.compactMap { l -> PageDataRow? in if case .row(let r) = l { r } else { nil } }
        guard !rows.isEmpty, !columns.isEmpty else { return }
        guard let at = model.selected, let y = rows.firstIndex(where: { $0.id == at.row }), let x = columns.firstIndex(where: { $0.id == at.column }) else {
            model.selected = .init(row: rows[0].id, column: columns[0].id)
            return
        }
        var (nx, ny) = (x, y)
        switch s {
        case .up: ny -= 1
        case .down: ny += 1
        case .left: nx -= 1
        case .right: nx += 1
        }
        guard rows.indices.contains(ny), columns.indices.contains(nx) else { return }
        model.selected = .init(row: rows[ny].id, column: columns[nx].id)
        guard full, let line = lines.firstIndex(where: { $0.id == rows[ny].id }) else { return }
        let top = CGFloat(line) * rowHeight
        if top < place.y { position.scrollTo(y: top) } else if top + rowHeight > place.y + place.height { position.scrollTo(y: top + rowHeight - place.height) }
    }

    private func copyText() -> String? {
        guard let at = model.selected, let c = columns.first(where: { $0.id == at.column }) else { return nil }
        return DataCells.text(c, table.row(at.row)?.cells[c.id])
    }

    private func key(_ k: GridKeys.Key) -> Bool {
        guard model.editing == nil else { return false }
        if case .move(let s) = k { step(s); return true }
        guard let at = model.selected, let r = table.row(at.row), let c = columns.first(where: { $0.id == at.column }) else { return false }
        switch k {
        case .edit: begin(r, c)
        case .open: context?.sheet = .row(table, r.id)
        case .clear: if !readOnly { table.edit(r.id, [c.id: .null]) }
        case .deleteRow: if !readOnly { table.delete([r.id]) }
        case .typed(let s): if inField(c) { begin(r, c, typed: s) } else { return false }
        case .leave: if model.selected == nil { return false }; model.selected = nil
        case .move: break
        }
        return true
    }
}

private struct CellTap: ViewModifier {
    var select: () -> Void
    var edit: () -> Void
    var enabled: Bool

    func body(content: Content) -> some View {
        if enabled {
            #if os(macOS)
            // Together, so that a single click does not wait for a second one.
            content.gesture(TapGesture().onEnded(select)).simultaneousGesture(TapGesture(count: 2).onEnded(edit))
            #else
            content.onTapGesture(perform: edit)
            #endif
        } else { content }
    }
}

/// The keyboard of a table, board or list on the Mac.
struct GridKeys: ViewModifier {
    enum Key {
        case move(DataTableView.Step), edit, open, clear, deleteRow, leave
        case typed(String)
    }

    var focused: FocusState<Bool>.Binding
    var act: (Key) -> Bool
    var copy: () -> String?

    func body(content: Content) -> some View {
        #if os(macOS)
        content
            .focusable().focused(focused).focusEffectDisabled()
            .onKeyPress(phases: [.down, .repeat]) { p in handle(p) ? .handled : .ignored }
            .onCopyCommand { copy().map { [NSItemProvider(object: $0 as NSString)] } ?? [] }
        #else
        content
        #endif
    }

    #if os(macOS)
    private func handle(_ p: KeyPress) -> Bool {
        let mods = p.modifiers.subtracting([.numericPad, .capsLock])
        switch p.key {
        case .upArrow where mods.isEmpty: return act(.move(.up))
        case .downArrow where mods.isEmpty: return act(.move(.down))
        case .leftArrow where mods.isEmpty: return act(.move(.left))
        case .rightArrow where mods.isEmpty: return act(.move(.right))
        case .tab: return act(.move(mods.contains(.shift) ? .left : .right))
        case .return: return act(mods.contains(.command) ? .open : .edit)
        case .space where mods.isEmpty: return act(.edit)
        case .escape: return act(.leave)
        case .delete, .deleteForward: return act(mods.contains(.command) ? .deleteRow : .clear)
        default:
            guard mods.subtracting(.shift).isEmpty, let c = p.characters.unicodeScalars.first, c.value >= 32, c.value != 127, !(0xF700...0xF8FF).contains(c.value) else { return false }
            return act(.typed(p.characters))
        }
    }
    #endif
}

/// Rows that share a value.
struct DataGroup: Identifiable {
    var id: String
    var title: String
    var option: PageColumnOption?
    /// What a row gets when it moves here.
    var value: JSONValue
    var rows: [PageDataRow]
    var count: Int

    /// `all`: the rows to count, when only the first ones are shown.
    static func make(_ c: PageColumn, _ rows: [PageDataRow], all: [PageDataRow]? = nil, showsEmpty: Bool) -> [DataGroup] {
        func id(_ r: PageDataRow) -> String {
            c.type == .checkbox ? (r.cells[c.id] == true ? "yes" : "no") : DataCells.text(c, r.cells[c.id]).isEmpty ? "" : r.cells[c.id]?.stringValue ?? DataCells.text(c, r.cells[c.id])
        }
        let by = Dictionary(grouping: rows, by: id), counts = Dictionary(grouping: all ?? rows, by: id).mapValues(\.count)
        func group(_ id: String, _ title: String, _ option: PageColumnOption? = nil, _ value: JSONValue) -> DataGroup {
            DataGroup(id: id.isEmpty ? "none" : id, title: title, option: option, value: value, rows: by[id] ?? [], count: counts[id] ?? 0)
        }
        var out: [DataGroup]
        switch c.type {
        case .choice:
            out = c.options.filter { !$0.deleted || counts[$0.id] != nil }.map { group($0.id, $0.name, $0, .string($0.id)) }
        case .checkbox:
            out = [group("no", "Not \(c.name.lowercased())", nil, .null), group("yes", c.name, nil, true)]
        default:
            out = counts.keys.filter { !$0.isEmpty }.sorted { $0.localizedStandardCompare($1) == .orderedAscending }.map { key in
                let v = by[key]?.first?.cells[c.id] ?? .string(key)
                return group(key, DataCells.display(c, v), nil, v)
            }
        }
        if counts[""] != nil, c.type != .checkbox { out.append(group("", "No \(c.name.lowercased())", nil, .null)) }
        return showsEmpty ? out : out.filter { !$0.rows.isEmpty }
    }
}
