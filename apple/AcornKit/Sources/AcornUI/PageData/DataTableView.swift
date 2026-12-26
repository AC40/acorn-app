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

    enum Step { case up, down, left, right }

    /// Short values are typed in the cell; the others are chosen beside it.
    static func isTyped(_ c: PageColumn) -> Bool { [.text, .number, .person, .link].contains(c.type) }

    /// Saves what was typed. Text that does not fit stays in the field, with
    /// the reason: then the answer is false, and nothing else may be opened.
    func commit(to table: PageTableStore) -> Bool {
        // Nothing typed: nothing to save, whatever changed elsewhere.
        if let e = editing, let c = table.info.columns.first(where: { $0.id == e.cell.column }), Self.isTyped(c), e.text != DataCells.editText(c, e.seen) {
            do {
                let v = try DataCells.parse(c, e.text)
                table.edit(e.cell.row, [c.id: v ?? .null], seen: [c.id: e.seen ?? .null])
            } catch {
                editing?.problem = error.message
                return false
            }
        }
        editing = nil
        return true
    }

    /// Selects the next cell, or the first one when none is selected. False at the edge.
    func move(_ s: Step, rows: [String], columns: [String]) -> Bool {
        guard let top = rows.first, let left = columns.first else { return false }
        guard let at = selected, let y = rows.firstIndex(of: at.row), let x = columns.firstIndex(of: at.column) else {
            selected = Cell(row: top, column: left)
            return true
        }
        var (nx, ny) = (x, y)
        switch s {
        case .up: ny -= 1
        case .down: ny += 1
        case .left: nx -= 1
        case .right: nx += 1
        }
        guard rows.indices.contains(ny), columns.indices.contains(nx) else { return false }
        selected = Cell(row: rows[ny], column: columns[nx])
        return true
    }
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
    @Environment(PageDataContext.self) private var context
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
    final class Place { var y: CGFloat = 0; var height: CGFloat = 600 }

    enum Line: Identifiable, Equatable {
        case group(DataGroup)
        case row(PageDataRow)
        var id: String {
            switch self {
            case .group(let g): "group-" + g.id
            case .row(let r): r.id
            }
        }
    }

    private struct Laid: Identifiable {
        var column: PageColumn
        var width: CGFloat
        var id: String { column.id }
    }

    private var readOnly: Bool { context.readOnly }
    private var columns: [PageColumn] { result.plan.columns }

    private var lines: [Line] {
        let rows = full ? result.rows : Array(result.rows.prefix(Self.inlineRows))
        guard let g = result.plan.group else { return rows.map(Line.row) }
        return DataGroup.make(g, rows, all: result.rows, showsEmpty: false).flatMap { group in
            [Line.group(group)] + group.rows.map(Line.row)
        }
    }

    var body: some View {
        let lines = lines
        let laid = laidOut
        VStack(spacing: 0) {
            HStack(spacing: 0) {
                if let first = laid.first { header(first.column, first.width) }
                HStack(spacing: 0) { ForEach(laid.dropFirst()) { header($0.column, $0.width) } }
                    .offset(x: -side)
                    .frame(minWidth: 0, maxWidth: .infinity, alignment: .leading)
                    .clipped()
            }
            .frame(height: rowHeight)
            .background(AcornColor.sunken)
            RowDivider(inset: 0)
            if full {
                ScrollView(.vertical) { rows(lines, laid) }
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
                rows(lines, laid)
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
    private var laidOut: [Laid] {
        var w = result.widths
        let total = w.reduce(0, +)
        if width > 0, total < width {
            let wide = columns.indices.filter { columns[$0].type == .text }
            let takers = wide.isEmpty ? Array(columns.indices) : wide
            for i in takers { w[i] += (width - total) / CGFloat(takers.count) }
        } else if width > 0, !w.isEmpty {
            // The first column stays in place: leave room to see the others.
            w[0] = min(w[0], max(110, width * 0.44))
        }
        return zip(columns, w).map { Laid(column: $0, width: $1) }
    }

    private func rows(_ lines: [Line], _ laid: [Laid]) -> some View {
        let shown = full ? window.clamped(to: 0..<lines.count) : 0..<lines.count
        let height = CGFloat(lines.count) * rowHeight
        let others = laid.dropFirst()
        return HStack(alignment: .top, spacing: 0) {
            if let first = laid.first {
                stack(lines, shown, height) { line in
                    switch line {
                    case .group(let g):
                        GroupLabel(group: g)
                            .padding(.horizontal, 10)
                            .frame(width: first.width, height: rowHeight, alignment: .leading)
                            .background(AcornColor.sunken.opacity(0.6))
                            .accessibilityElement(children: .combine).accessibilityAddTraits(.isHeader)
                    case .row(let r): cell(r, first.column, first.width, isFirst: true)
                    }
                }
                .overlay(alignment: .trailing) { Rectangle().fill(AcornColor.hairline).frame(width: others.isEmpty ? 0 : 1) }
            }
            if !others.isEmpty {
                ScrollView(.horizontal, showsIndicators: false) {
                    stack(lines, shown, height) { line in
                        switch line {
                        case .group:
                            Color.clear.frame(width: others.reduce(0) { $0 + $1.width }, height: rowHeight).background(AcornColor.sunken.opacity(0.6))
                        case .row(let r):
                            HStack(spacing: 0) { ForEach(others) { cell(r, $0.column, $0.width, isFirst: false) } }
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
        let sort = context[ref].sort ?? result.plan.sort.first
        let isOn = sort?.column.id == c.id
        return Menu {
            ForEach([false, true], id: \.self) { down in
                Button(DataViewHeader.order(c, down), systemImage: down ? "arrow.down" : "arrow.up") { context[ref].sort = DataSort(column: c, descending: down) }
            }
            if context[ref].sort != nil { Button("As on the Page") { context[ref].sort = nil } }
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
        .accessibilityLabel(isOn ? "\(c.name), column, sorted" : "\(c.name), column").accessibilityHint("Sorts the table")
    }

    // MARK: Cells

    private func cell(_ r: PageDataRow, _ c: PageColumn, _ width: CGFloat, isFirst: Bool) -> some View {
        let id = DataGridModel.Cell(row: r.id, column: c.id)
        let value = r.cells[c.id]
        let isSelected = model.selected == id
        let isEditing = model.editing?.cell == id
        return Group {
            if isEditing, DataGridModel.isTyped(c) {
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
        .popover(isPresented: Binding(get: { isEditing && !DataGridModel.isTyped(c) }, set: { if !$0, model.editing?.cell == id { cancel() } }), arrowEdge: .bottom) {
            if c.type == .choice {
                OptionPicker(column: c, value: value?.stringValue) { save(r, c, $0.map(JSONValue.string)) }
            } else {
                DateEditor(value: value?.stringValue) { save(r, c, $0.map(JSONValue.string)) }
            }
        }
        .accessibilityElement(children: isEditing ? .contain : .ignore)
        .accessibilityLabel("\(c.name): \(DataCells.display(c, value).isEmpty ? String(localized: "empty") : DataCells.display(c, value))")
        .accessibilityAddTraits(isSelected ? [.isButton, .isSelected] : .isButton)
        .accessibilityHint(readOnly ? "" : c.type == .checkbox ? "Changes the checkbox" : "Edits the value")
        .accessibilityAction { tapped(r, c, isFirst) }
        .accessibilityAction(named: "Open row") { context.sheet = .row(table, r.id) }
    }

    private func tapped(_ r: PageDataRow, _ c: PageColumn, _ isFirst: Bool) {
        #if os(iOS)
        if isFirst { context.sheet = .row(table, r.id); return }
        #endif
        begin(r, c)
    }

    #if os(macOS)
    private func openButton(_ r: PageDataRow) -> some View {
        Button { context.sheet = .row(table, r.id) } label: {
            Image(systemName: "arrow.up.left.and.arrow.down.right").font(.system(size: 9.5, weight: .semibold)).foregroundStyle(AcornColor.inkTertiary)
                .frame(width: 20, height: rowHeight).contentShape(Rectangle())
        }
        .buttonStyle(.plain).help("Open row").accessibilityHidden(true)
        .opacity(model.selected?.row == r.id ? 1 : 0)
    }
    #endif

    @ViewBuilder private func menu(_ r: PageDataRow, _ c: PageColumn) -> some View {
        Button("Open Row", systemImage: "arrow.up.left.and.arrow.down.right") { context.sheet = .row(table, r.id) }
        Button("Copy", systemImage: "doc.on.doc") { Clipboard.copy(DataCells.text(c, r.cells[c.id])) }
        if let url = c.type == .link ? DataCells.url(r.cells[c.id]) : nil { Link(destination: url) { Label("Open Link", systemImage: "arrow.up.right.square") } }
        if !readOnly {
            Button("Add Row Below", systemImage: "plus") { context.sheet = .add(table, [:]) }
            Divider()
            Button("Delete Row", systemImage: "trash", role: .destructive) { table.delete([r.id]) }
        }
    }

    // MARK: Editing

    private func select(_ id: DataGridModel.Cell) {
        guard commit() else { return }
        model.selected = id
        focused = true
    }

    private func begin(_ r: PageDataRow, _ c: PageColumn, typed: String? = nil) {
        guard !readOnly else { context.sheet = .row(table, r.id); return }
        guard commit() else { return }
        let id = DataGridModel.Cell(row: r.id, column: c.id), value = r.cells[c.id]
        model.selected = id
        if c.type == .checkbox {
            table.edit(r.id, [c.id: value == true ? .null : true])
            Haptics.selection()
            return
        }
        // Long texts open the row.
        if c.type == .text, let s = value?.stringValue, s.contains("\n") || s.count > 160 {
            context.sheet = .row(table, r.id)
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

    /// Saves what was typed and gives the keyboard back to the table. False:
    /// the text does not fit, and the user is still in the field.
    private func commit() -> Bool {
        guard model.editing != nil else { return true }
        guard model.commit(to: table) else {
            Haptics.warning()
            return false
        }
        #if os(macOS)
        focused = true
        #endif
        return true
    }

    /// Return and Tab in a field: the next cell, when the text could be saved.
    private func commit(then next: DataGridModel.Step) {
        guard commit() else { return }
        #if os(macOS)
        step(next)
        #endif
    }

    private func cancel() {
        model.editing = nil
        focused = true
    }

    /// The field lost the keyboard (a click elsewhere, the keyboard went away).
    private func leaveField() {
        guard let e = model.editing, !commit() else { return }
        context.data.notice = PageDataNotice(.failed, String(localized: "“\(e.text.prefix(40))” was not saved. \(model.editing?.problem ?? "")"))
        model.editing = nil
    }

    // MARK: Keys (Mac)

    /// Selects the next cell and scrolls to it. False at the edge of the table.
    @discardableResult
    private func step(_ s: DataGridModel.Step) -> Bool {
        let lines = lines
        let rows = lines.compactMap { l -> String? in if case .row(let r) = l { r.id } else { nil } }
        guard model.move(s, rows: rows, columns: columns.map(\.id)) else { return false }
        guard full, let line = lines.firstIndex(where: { $0.id == model.selected?.row }) else { return true }
        let top = CGFloat(line) * rowHeight
        if top < place.y { position.scrollTo(y: top) } else if top + rowHeight > place.y + place.height { position.scrollTo(y: top + rowHeight - place.height) }
        return true
    }

    private func copyText() -> String? {
        guard let at = model.selected, let c = columns.first(where: { $0.id == at.column }) else { return nil }
        return DataCells.text(c, table.row(at.row)?.cells[c.id])
    }

    private func key(_ k: GridKeys.Key) -> Bool {
        guard model.editing == nil else { return false }
        // An arrow at the edge ends here, or it would scroll the page. Tab goes on
        // to what comes after the table.
        if case .move(let s) = k { step(s); return true }
        if case .tab(let s) = k { return model.selected != nil && step(s) }
        guard let at = model.selected, let r = table.row(at.row), let c = columns.first(where: { $0.id == at.column }) else { return false }
        switch k {
        case .edit: begin(r, c)
        case .open: context.sheet = .row(table, r.id)
        case .clear: if !readOnly { table.edit(r.id, [c.id: .null]) }
        case .deleteRow: if !readOnly { table.delete([r.id]) }
        case .typed(let s): if DataGridModel.isTyped(c) { begin(r, c, typed: s) } else { return false }
        case .leave: model.selected = nil
        case .move, .tab: break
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

/// The keyboard of a table on the Mac.
private struct GridKeys: ViewModifier {
    enum Key {
        case move(DataGridModel.Step), tab(DataGridModel.Step), edit, open, clear, deleteRow, leave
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
        case .tab: return act(.tab(mods.contains(.shift) ? .left : .right))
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
