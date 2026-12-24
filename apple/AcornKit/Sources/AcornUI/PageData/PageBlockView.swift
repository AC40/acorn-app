import AcornKit
import SwiftUI

/// An `acorn` block of a page.
struct PageBlockView: View {
    var code: String
    @Environment(\.pageData) private var context

    var body: some View {
        switch PageBlock.parse(code) {
        case .view(let spec): DataBlockView(spec: spec)
        case .buttons(let list): PageButtonsView(buttons: list)
        case .invalid(let why): DataNote(symbol: "puzzlepiece.extension", text: why)
        }
    }
}

/// A line that says why there is nothing to see.
struct DataNote<Action: View>: View {
    var symbol: String
    var text: String
    @ViewBuilder var action: Action

    init(symbol: String, text: String, @ViewBuilder action: () -> Action = { EmptyView() }) {
        self.symbol = symbol
        self.text = text
        self.action = action()
    }

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: symbol).foregroundStyle(AcornColor.inkTertiary).accessibilityHidden(true)
            Text(text).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 8)
            action
        }
        .padding(12)
        .acornSurface(radius: Radius.m)
    }
}

struct DataDeletedView: View {
    var table: PageTableStore
    @Environment(\.pageData) private var context

    var body: some View {
        DataNote(symbol: "trash", text: "The table “\(table.info.title)” was deleted.") {
            if let context, !context.readOnly {
                Button("Bring Back") { Self.restore(table, context) }.buttonStyle(.acornSecondary(small: true))
            }
        }
    }

    static func restore(_ t: PageTableStore, _ context: PageDataContext) {
        Task {
            do {
                let last = try await context.data.changes(t).first { $0.kind == "drop" || $0.kind == "undo" && $0.canUndo }
                _ = try await t.undo(last?.id)
                await t.reload()
            } catch { context.data.notice = PageDataNotice(.failed, AcornError.from(error).message) }
        }
    }
}

/// A view of a table in the page: title, tools, the view itself.
struct DataBlockView: View {
    var spec: DataViewSpec
    @Environment(\.pageData) private var context

    var body: some View {
        if let context {
            switch context.data.phase {
            case .loading: SkeletonRows(count: 3, avatar: false).padding(12).acornSurface(radius: Radius.m)
            case .unavailable: DataNote(symbol: "tablecells", text: "This server does not keep page data yet. Update it to see this table.")
            case .failed(let e): ErrorMessageView(e, retry: { Task { await context.data.refresh() } })
            case .ready:
                if let t = context.data.table(spec.data) {
                    if t.info.deleted { DataDeletedView(table: t) } else {
                        DataView(table: t, ref: DataViewRef(spec: spec, tableId: t.id), full: false)
                    }
                } else {
                    DataNote(symbol: "tablecells", text: spec.data.map { "This page has no table “\($0)” yet." } ?? "This page has no table yet.")
                }
            }
        }
    }
}

/// The rows a view shows, worked out once per change.
@MainActor
final class DataViewCache {
    struct Result {
        var plan: DataViewPlan
        var rows: [PageDataRow]
        var widths: [String: CGFloat]
        var version: Int
    }

    private struct Key: Equatable { var table: String; var stamp: Int; var spec: DataViewSpec; var state: DataViewState; var day: String; var scale: CGFloat }
    private var key: Key?
    private var result: Result?
    private var version = 0

    func result(_ t: PageTableStore, _ ref: DataViewRef, _ state: DataViewState) -> Result {
        let k = Key(table: t.id, stamp: t.stamp, spec: ref.spec, state: state, day: DataCells.day(.now), scale: textScaled(1))
        if k == key, let result { return result }
        let plan = DataViewPlan(ref.spec, t.info)
        // The columns may have changed since the user set a filter.
        let filters = plan.filters + state.filters.compactMap { f in t.info.column(f.column.id).map { DataFilter(column: $0, op: f.op, values: f.values) } }
        let sort = state.sort.flatMap { s in t.info.column(s.column.id).map { [DataSort(column: $0, descending: s.descending)] } } ?? plan.sort
        var rows = DataQuery.run(t.rows, columns: t.info.columns, filters: filters, search: state.search, sort: sort)
        if let limit = ref.spec.limit, state.isPlain { rows = Array(rows.prefix(limit)) }
        version += 1
        let r = Result(plan: plan, rows: rows, widths: Self.widths(plan.columns, rows), version: version)
        (key, result) = (k, r)
        return r
    }

    /// A width for each column from what is in it.
    private static func widths(_ columns: [PageColumn], _ rows: [PageDataRow]) -> [String: CGFloat] {
        // Larger text needs wider columns.
        #if os(macOS)
        let letter = textScaled(6.9), least = textScaled(76)
        #else
        let letter = textScaled(8.8), least = textScaled(84)
        #endif
        var out: [String: CGFloat] = [:]
        for c in columns {
            var longest = c.name.count + 3
            for r in rows.prefix(80) {
                longest = max(longest, DataCells.display(c, r.cells[c.id]).count + (c.type == .choice ? 5 : c.type == .link ? 3 : 0))
            }
            // Text may be cut; of a number every digit counts.
            let most: CGFloat = c.type == .number ? 420 : c.type == .text ? 300 : 220
            out[c.id] = min(max(CGFloat(longest) * letter + 26, least), textScaled(most))
        }
        return out
    }
}

struct DataView: View {
    var table: PageTableStore
    var ref: DataViewRef
    /// Fills the page, with all rows.
    var full: Bool
    @Environment(\.pageData) private var context
    @Environment(\.pageDataPrint) private var print
    @State private var cache = DataViewCache()

    private var spec: DataViewSpec { ref.spec }

    var body: some View {
        let state = context?[ref] ?? DataViewState()
        let r = cache.result(table, ref, state)
        VStack(alignment: .leading, spacing: 8) {
            if print {
                Text(spec.title ?? table.info.title).font(.acornHeadline).foregroundStyle(AcornColor.ink)
                if spec.kind == .chart, r.plan.blocked == nil { DataChartView(spec: spec, plan: r.plan, rows: r.rows) } else { DataPrintTable(plan: r.plan, rows: r.rows) }
            } else {
                DataViewHeader(table: table, ref: ref, result: r, full: full)
                if let blocked = r.plan.blocked {
                    DataNote(symbol: "exclamationmark.triangle", text: blocked)
                } else if table.isLoaded || showsFirstRows(r.plan, state) {
                    content(r, state)
                } else if let e = table.error {
                    ErrorMessageView(e, retry: { Task { await table.reload() } })
                } else {
                    SkeletonRows(count: 3, avatar: false).padding(12).acornSurface(radius: Radius.m)
                }
                if !r.plan.problems.isEmpty {
                    Label(r.plan.problems.joined(separator: " "), systemImage: "exclamationmark.triangle")
                        .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
        }
        .task(id: table.id) { await table.load() }
        .textSelection(.disabled)
    }

    /// The first rows of a long table say something only where they are the
    /// first ones here, too: not sorted, filtered, grouped or counted.
    private func showsFirstRows(_ plan: DataViewPlan, _ state: DataViewState) -> Bool {
        table.isPartial && spec.kind == .table && state.isPlain && plan.filters.isEmpty && plan.sort.isEmpty && plan.group == nil
    }

    @ViewBuilder private func content(_ r: DataViewCache.Result, _ state: DataViewState) -> some View {
        if r.rows.isEmpty, spec.kind != .board, spec.kind != .calendar {
            empty(filtered: !table.rows.isEmpty)
        } else {
            switch spec.kind {
            case .table: DataTableView(table: table, ref: ref, result: r, full: full)
            case .board: DataBoardView(table: table, ref: ref, result: r, full: full, sorted: state.sort != nil || !r.plan.sort.isEmpty)
            case .list: DataListView(table: table, ref: ref, result: r, full: full)
            case .calendar: DataCalendarView(table: table, plan: r.plan, rows: r.rows, full: full)
            case .chart: DataChartView(spec: spec, plan: r.plan, rows: r.rows, full: full)
            }
        }
    }

    private func empty(filtered: Bool) -> some View {
        DataNote(symbol: filtered ? "line.3.horizontal.decrease.circle" : "tray", text: filtered ? "No row matches." : "Nothing here yet.") {
            if let context, !context.readOnly {
                if !(context[ref].isPlain) {
                    Button("Show All") { context[ref] = DataViewState() }.buttonStyle(.acornSecondary(small: true))
                } else if !filtered {
                    Button("Add a Row") { context.sheet = .add(table, [:]) }.buttonStyle(.acornSecondary(small: true))
                }
            }
        }
    }
}

/// The title of a view and its tools: filter, sort, add, more.
struct DataViewHeader: View {
    var table: PageTableStore
    var ref: DataViewRef
    var result: DataViewCache.Result
    var full: Bool
    @Environment(\.pageData) private var context
    @State private var showsFilter = false

    #if os(macOS)
    private let size: CGFloat = 26
    #else
    private let size: CGFloat = 36
    #endif

    var body: some View {
        if let context {
            let state = context[ref]
            VStack(alignment: .leading, spacing: 6) {
                HStack(spacing: 2) {
                    Text(ref.spec.title ?? table.info.title)
                        .font(.acornHeadline).foregroundStyle(AcornColor.ink).lineLimit(1)
                        .accessibilityAddTraits(.isHeader)
                    if table.isLoaded || table.isPartial || table.info.rowCount > 0 {
                        Text(count).font(.acornCaption.monospacedDigit()).foregroundStyle(AcornColor.inkTertiary).lineLimit(1).fixedSize().padding(.leading, 5)
                            .accessibilityLabel(result.rows.count == table.count ? "\(count) rows" : "\(count) rows shown")
                    }
                    Spacer(minLength: 6)
                    Button { showsFilter = true } label: {
                        Image(systemName: state.filters.isEmpty && state.search.isEmpty ? "line.3.horizontal.decrease" : "line.3.horizontal.decrease.circle.fill")
                            .foregroundStyle(state.filters.isEmpty && state.search.isEmpty ? AcornColor.inkSecondary : AcornColor.accent)
                    }
                    .buttonStyle(.acornIcon(size: size)).help("Search and filter").accessibilityLabel("Search and filter")
                    .popover(isPresented: $showsFilter, arrowEdge: .bottom) {
                        DataFilterPanel(table: table, ref: ref, fixed: result.plan.filters).environment(\.pageData, context)
                    }
                    sortMenu(context, state)
                    if !context.readOnly {
                        Button { context.sheet = .add(table, preset) } label: { Image(systemName: "plus") }
                            .buttonStyle(.acornIcon(size: size)).help("Add a row").accessibilityLabel("Add a row to \(table.info.title)")
                    }
                    moreMenu(context)
                }
                if !state.filters.isEmpty || !state.search.isEmpty {
                    FlowLayout(spacing: 6) {
                        if !state.search.isEmpty { active("“\(state.search)”") { context[ref].search = "" } }
                        ForEach(state.filters, id: \.self) { f in active(f.label) { context[ref].filters.removeAll { $0 == f } } }
                    }
                    .transition(.reveal)
                }
            }
            .animation(Motion.gentle(Motion.quick), value: state)
        }
    }

    private var count: String { result.rows.count == table.count || !table.isLoaded ? table.count.formatted() : "\(result.rows.count.formatted()) of \(table.count.formatted())" }

    /// A new row matches the simple filters of the view, so it shows where it was added.
    private var preset: PageCells {
        var out: PageCells = [:]
        for f in result.plan.filters {
            if f.op == .checked { out[f.column.id] = true }
            if f.op == .is, f.values.count == 1, let v = try? DataCells.parse(f.column, f.values[0]) { out[f.column.id] = v }
        }
        return out
    }

    private func active(_ label: String, remove: @escaping () -> Void) -> some View {
        Button(action: remove) { Chip(label, icon: "xmark", isOn: true) }
            .buttonStyle(.plain).accessibilityLabel("Remove filter \(label)")
    }

    private func sortMenu(_ context: PageDataContext, _ state: DataViewState) -> some View {
        Menu {
            Button { context[ref].sort = nil } label: { mark("As on the Page", state.sort == nil) }
            Divider()
            ForEach(table.info.liveColumns) { c in
                Menu(c.name) {
                    ForEach([false, true], id: \.self) { down in
                        Button { context[ref].sort = DataSort(column: c, descending: down) } label: {
                            mark(Self.order(c, down), state.sort?.column.id == c.id && state.sort?.descending == down)
                        }
                    }
                }
            }
        } label: {
            Image(systemName: "arrow.up.arrow.down").font(.system(size: size * 0.46, weight: .medium))
                .foregroundStyle(state.sort == nil ? AcornColor.inkSecondary : AcornColor.accent)
                .frame(width: textScaled(size), height: textScaled(size)).contentShape(Rectangle())
        }
        .menuStyle(.button).buttonStyle(.plain).menuIndicator(.hidden).fixedSize()
        .help("Sort").accessibilityLabel("Sort")
    }

    static func order(_ c: PageColumn, _ down: Bool) -> String {
        switch c.type {
        case .number: down ? "Highest First" : "Lowest First"
        case .date: down ? "Latest First" : "Earliest First"
        case .choice: down ? "Last Choice First" : "First Choice First"
        case .checkbox: "Checked First"
        default: down ? "Z to A" : "A to Z"
        }
    }

    @ViewBuilder private func mark(_ title: String, _ on: Bool) -> some View {
        if on { Label(title, systemImage: "checkmark") } else { Text(title) }
    }

    private func moreMenu(_ context: PageDataContext) -> some View {
        Menu {
            if !full { Button("Open Large", systemImage: "arrow.up.left.and.arrow.down.right") { context.expanded = ref } }
            if ref.spec.kind != .table { Button("Open as Table", systemImage: "tablecells") { context.open(table) } }
            if !context.readOnly { Button("Changes…", systemImage: "clock.arrow.circlepath") { context.sheet = .history(table) } }
            Button("Save as CSV", systemImage: "square.and.arrow.down") { context.saveCSV(table, result.rows) }
        } label: {
            Image(systemName: "ellipsis").font(.system(size: size * 0.48, weight: .medium)).foregroundStyle(AcornColor.inkSecondary)
                .frame(width: textScaled(size), height: textScaled(size)).contentShape(Rectangle())
        }
        .menuStyle(.button).buttonStyle(.plain).menuIndicator(.hidden).fixedSize()
        .help("More").accessibilityLabel("More for \(table.info.title)")
    }
}

/// One view that fills the page, with all its rows.
struct DataFullView: View {
    var ref: DataViewRef
    var pageTitle: String
    @Environment(\.pageData) private var context

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Button { context?.expanded = nil } label: {
                Label(pageTitle, systemImage: "chevron.left").font(.acornCallout.weight(.medium)).lineLimit(1)
            }
            .buttonStyle(.plain).foregroundStyle(AcornColor.accent)
            #if os(macOS)
            .keyboardShortcut(.cancelAction)
            #endif
            .accessibilityLabel("Back to \(pageTitle)")
            if let t = context?.data.tables.first(where: { $0.id == ref.tableId }), !t.info.deleted {
                DataView(table: t, ref: ref, full: true)
            } else {
                DataNote(symbol: "trash", text: "This table was deleted.")
            }
            Spacer(minLength: 0)
        }
        .padding(.horizontal, PageMetrics.horizontal).padding(.top, 12)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(AcornColor.canvas)
    }
}

/// "Show all 240 rows" under a view that shows the first ones.
struct DataShowAll: View {
    var ref: DataViewRef
    var total: Int
    @Environment(\.pageData) private var context

    var body: some View {
        Button { context?.expanded = ref } label: {
            Label("Show All \(total.formatted()) Rows", systemImage: "arrow.up.left.and.arrow.down.right")
                .font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.accent)
                .frame(maxWidth: .infinity).padding(.vertical, 9).contentShape(Rectangle())
        }
        .buttonStyle(.plain)
    }
}

/// A table without controls, for a PDF.
struct DataPrintTable: View {
    var plan: DataViewPlan
    var rows: [PageDataRow]
    static let most = 300

    var body: some View {
        MarkdownTableView(header: plan.columns.map(\.name), alignments: plan.columns.map { $0.type == .number ? .trailing : .leading },
                          rows: rows.prefix(Self.most).map { r in plan.columns.map { DataCells.display($0, r.cells[$0.id]) } }, font: .system(size: 11), plain: true)
        if rows.count > Self.most {
            Text("The first \(Self.most) of \(rows.count.formatted()) rows. Save the table as CSV to get all.")
                .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
        }
    }
}
