import AcornKit
import SwiftUI

/// One line for each row, with its checkbox in front if it has one.
struct DataListView: View {
    var table: PageTableStore
    var ref: DataViewRef
    var result: DataViewCache.Result
    var full: Bool
    @Environment(\.pageData) private var context

    #if os(macOS)
    private static let inlineRows = 20
    #else
    private static let inlineRows = 12
    #endif

    var body: some View {
        let shown = full ? result.rows : Array(result.rows.prefix(Self.inlineRows))
        let groups = result.plan.group.map { DataGroup.make($0, shown, all: result.rows, showsEmpty: false) }
            ?? [DataGroup(id: "all", title: "", value: .null, rows: shown, count: shown.count)]
        Group {
            if full {
                ScrollView { LazyVStack(spacing: 0) { sections(groups) }.acornSurface(radius: Radius.m).padding(1).padding(.bottom, 24) }
            } else {
                VStack(spacing: 0) {
                    sections(groups)
                    if result.rows.count > shown.count {
                        RowDivider(inset: 0)
                        DataShowAll(ref: ref, total: result.rows.count)
                    }
                }
                .acornSurface(radius: Radius.m)
            }
        }
        .animation(Motion.gentle(Motion.standard), value: result.version)
        .accessibilityElement(children: .contain).accessibilityLabel("List \(table.info.title)")
    }

    private func sections(_ groups: [DataGroup]) -> some View {
        ForEach(groups) { g in
            if !g.title.isEmpty {
                HStack(spacing: 7) {
                    if let o = g.option { OptionPill(option: o) } else { Text(g.title).font(.acornCaption.weight(.semibold)).foregroundStyle(AcornColor.inkSecondary) }
                    Text("\(g.count)").font(.acornCaption.monospacedDigit()).foregroundStyle(AcornColor.inkTertiary)
                    Spacer()
                }
                .padding(.horizontal, 12).padding(.top, g.id == groups.first?.id ? 10 : 14).padding(.bottom, 6)
                .accessibilityElement(children: .combine).accessibilityAddTraits(.isHeader)
            }
            ForEach(g.rows) { r in
                if r.id != g.rows.first?.id || !g.title.isEmpty { RowDivider(inset: 12) }
                DataListRow(table: table, row: r, columns: result.plan.columns, hidden: result.plan.group?.id)
            }
        }
    }
}

struct DataListRow: View {
    var table: PageTableStore
    var row: PageDataRow
    var columns: [PageColumn]
    var hidden: String?
    /// Before the details, e.g. the time in the list of a day.
    var lead: String?
    @Environment(\.pageData) private var context

    var body: some View {
        let title = DataCells.titleColumn(columns)
        let check = columns.first { $0.type == .checkbox && $0.id != hidden }
        let done = check.map { row.cells[$0.id] == true } ?? false
        let choice = columns.first { $0.type == .choice && $0.id != hidden }
        let rest = columns.filter { c in c.id != title?.id && c.id != check?.id && c.id != choice?.id && c.id != hidden && c.type != .link && row.cells[c.id] != nil }
        let detail = ((lead.map { [$0] } ?? []) + rest.map { DataCells.display($0, row.cells[$0.id]) }).joined(separator: " · ").replacingOccurrences(of: "\n", with: " ")
        HStack(alignment: .center, spacing: 10) {
            if let check {
                Button {
                    table.edit(row.id, [check.id: done ? .null : true])
                    Haptics.selection()
                } label: { CheckMark(on: done, size: 17).frame(minWidth: 24, minHeight: 28).contentShape(Rectangle()) }
                    .buttonStyle(.plain).disabled(context?.readOnly ?? true)
                    .accessibilityLabel(check.name).accessibilityValue(done ? "checked" : "not checked")
            }
            Button { context?.sheet = .row(table, row.id) } label: {
                HStack(spacing: 10) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(DataCells.title(row, columns)).font(.acornBody).foregroundStyle(done ? AcornColor.inkTertiary : AcornColor.ink)
                            .strikethrough(done, color: AcornColor.inkTertiary).lineLimit(2).multilineTextAlignment(.leading)
                        if !detail.isEmpty { Text(detail).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1) }
                    }
                    Spacer(minLength: 6)
                    if let choice, let o = choice.option(row.cells[choice.id]?.stringValue) { OptionPill(option: o) }
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain).accessibilityHint("Opens the row")
        }
        .padding(.horizontal, 12).padding(.vertical, 8)
        .contextMenu {
            Button("Open Row", systemImage: "arrow.up.left.and.arrow.down.right") { context?.sheet = .row(table, row.id) }
            if context?.readOnly == false { Button("Delete Row", systemImage: "trash", role: .destructive) { table.delete([row.id]) } }
        }
    }
}

/// A month with the rows on their days. A row moves to another day by dragging.
struct DataCalendarView: View {
    var table: PageTableStore
    var plan: DataViewPlan
    var rows: [PageDataRow]
    var full: Bool
    @Environment(\.pageData) private var context
    @State private var month: Date?
    @State private var day: String?
    @State private var target: String?
    @State private var width: CGFloat = 0

    private var cal: Calendar { DataCells.calendar }
    /// Chips with names need room; else dots, with the day's rows below.
    private var wide: Bool { width >= 560 }

    var body: some View {
        if let date = plan.date {
            let byDay = Dictionary(grouping: rows.filter { $0.cells[date.id] != nil }) { String(($0.cells[date.id]?.stringValue ?? "").prefix(10)) }
            let shown = month ?? start(byDay)
            let selected = day ?? (wide ? nil : defaultDay(byDay, shown))
            VStack(alignment: .leading, spacing: 10) {
                bar(shown, byDay)
                grid(shown, byDay, date, selected)
                if let selected { dayList(selected, byDay[selected] ?? [], date) }
            }
            .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width = $0 }
            .modifier(ScrollIf(on: full))
        }
    }

    /// This month, or the nearest one that has something.
    private func start(_ byDay: [String: [PageDataRow]]) -> Date {
        let today = DataCells.day(.now), this = today.prefix(7)
        if byDay.isEmpty || byDay.keys.contains(where: { $0.hasPrefix(this) }) { return .now }
        let next = byDay.keys.filter { $0 > today }.min() ?? byDay.keys.max()
        return next.flatMap { DataCells.parseDate($0)?.date } ?? .now
    }

    private func defaultDay(_ byDay: [String: [PageDataRow]], _ shown: Date) -> String? {
        let today = DataCells.day(.now), prefix = String(DataCells.day(shown).prefix(7))
        let inMonth = byDay.keys.filter { $0.hasPrefix(prefix) }.sorted()
        return inMonth.first { $0 >= today } ?? inMonth.last
    }

    private func bar(_ shown: Date, _ byDay: [String: [PageDataRow]]) -> some View {
        HStack(spacing: 4) {
            Text(shown.formatted(.dateTime.month(.wide).year())).font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.ink)
                .contentTransition(.opacity)
            Spacer()
            Button("Today") { go(.now) }.buttonStyle(.acornSecondary(small: true))
            Button { go(cal.date(byAdding: .month, value: -1, to: shown)) } label: { Image(systemName: "chevron.left") }
                .buttonStyle(.acornIcon(size: 28)).accessibilityLabel("Previous month")
            Button { go(cal.date(byAdding: .month, value: 1, to: shown)) } label: { Image(systemName: "chevron.right") }
                .buttonStyle(.acornIcon(size: 28)).accessibilityLabel("Next month")
        }
    }

    private func go(_ d: Date?) {
        withAnimation(Motion.gentle(Motion.quick)) { month = d; day = nil }
    }

    private func grid(_ shown: Date, _ byDay: [String: [PageDataRow]], _ date: PageColumn, _ selected: String?) -> some View {
        let first = cal.dateInterval(of: .month, for: shown)?.start ?? shown
        let lead = (cal.component(.weekday, from: first) - cal.firstWeekday + 7) % 7
        let days = cal.range(of: .day, in: .month, for: first)?.count ?? 30
        let weeks = Int(ceil(Double(lead + days) / 7))
        let names = (0..<7).map { cal.shortStandaloneWeekdaySymbols[(cal.firstWeekday - 1 + $0) % 7] }
        return Grid(horizontalSpacing: 0, verticalSpacing: 0) {
            GridRow {
                ForEach(names, id: \.self) { Text($0).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary).frame(maxWidth: .infinity).padding(.vertical, 5) }
            }
            .background(AcornColor.sunken).accessibilityHidden(true)
            ForEach(0..<weeks, id: \.self) { w in
                Rectangle().fill(AcornColor.hairline).frame(height: 1).gridCellUnsizedAxes(.horizontal)
                GridRow {
                    ForEach(0..<7, id: \.self) { i in
                        let d = cal.date(byAdding: .day, value: w * 7 + i - lead, to: first) ?? first
                        let key = DataCells.day(d)
                        cell(d, key, byDay[key] ?? [], date, inMonth: cal.isDate(d, equalTo: first, toGranularity: .month), isSelected: key == selected)
                            .overlay(alignment: .leading) { if i > 0, wide { Rectangle().fill(AcornColor.hairline).frame(width: 1) } }
                    }
                }
            }
        }
        .background(AcornColor.surface)
        .acornClipped(radius: Radius.m)
    }

    private func cell(_ d: Date, _ key: String, _ rows: [PageDataRow], _ date: PageColumn, inMonth: Bool, isSelected: Bool) -> some View {
        let today = cal.isDateInToday(d)
        let number = Text("\(cal.component(.day, from: d))").font(.acornCaption.monospacedDigit().weight(today ? .bold : .regular))
            .foregroundStyle(today ? AcornColor.onAccent : inMonth ? AcornColor.ink : AcornColor.inkTertiary)
            .frame(minWidth: 20, minHeight: 20)
            .background { if today { Circle().fill(AcornColor.accent) } }
        return Group {
            if wide {
                VStack(alignment: .leading, spacing: 2) {
                    number
                    ForEach(rows.prefix(rows.count > 3 ? 2 : 3)) { r in chip(r, lines: rows.count == 1 ? 2 : 1) }
                    if rows.count > 3 { Text("\(rows.count - 2) more").font(.acornMicro).foregroundStyle(AcornColor.accent).padding(.leading, 5) }
                    Spacer(minLength: 0)
                }
                .padding(4)
                .frame(maxWidth: .infinity, minHeight: full ? 104 : 88, alignment: .topLeading)
            } else {
                VStack(spacing: 3) {
                    number
                    HStack(spacing: 3) { ForEach(rows.prefix(3)) { r in Circle().fill(tint(r)).frame(width: 5, height: 5) } }.frame(height: 5)
                }
                .frame(maxWidth: .infinity, minHeight: 44)
            }
        }
        .background(target == key ? AcornColor.accentSoft : isSelected ? AcornColor.accentSoft : .clear)
        .opens { withAnimation(Motion.quick) { day = isSelected && wide ? nil : key } }
        .dropDestination(for: String.self) { items, _ in
            guard context?.readOnly == false, let id = RowDrag.row(items, table) else { return false }
            // The time of day stays.
            let time = (table.row(id)?.cells[date.id]?.stringValue).map { $0.dropFirst(10) } ?? ""
            table.edit(id, [date.id: .string(key + time)])
            return true
        } isTargeted: { on in target = on ? key : target == key ? nil : target }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(d.formatted(.dateTime.weekday(.wide).day().month(.wide)))
        .accessibilityValue(rows.isEmpty ? "" : rows.count == 1 ? DataCells.title(rows[0], plan.columns) : "\(rows.count) rows")
        .accessibilityAddTraits(isSelected ? [.isButton, .isSelected] : .isButton)
    }

    private func chip(_ r: PageDataRow, lines: Int) -> some View {
        HStack(alignment: .top, spacing: 4) {
            RoundedRectangle(cornerRadius: 1.5).fill(tint(r)).frame(width: 3).frame(minHeight: 11, maxHeight: .infinity)
            Text(DataCells.title(r, plan.columns)).font(.acornMicro).foregroundStyle(AcornColor.ink).lineLimit(lines)
            Spacer(minLength: 0)
        }
        .fixedSize(horizontal: false, vertical: true)
        .padding(.horizontal, 4).padding(.vertical, 2)
        .background(tint(r).opacity(0.13), in: RoundedRectangle(cornerRadius: Radius.xs, style: .continuous))
        .contentShape(Rectangle())
        .onTapGesture { context?.sheet = .row(table, r.id) }
        .modifier(ChipDrag(text: context?.readOnly == false ? RowDrag.text(table, r.id) : nil))
    }

    private func tint(_ r: PageDataRow) -> Color {
        plan.columns.first { $0.type == .choice }.flatMap { $0.option(r.cells[$0.id]?.stringValue)?.tint } ?? AcornColor.accent
    }

    private func dayList(_ key: String, _ rows: [PageDataRow], _ date: PageColumn) -> some View {
        VStack(spacing: 0) {
            HStack {
                Text(DataCells.parseDate(key)?.date.formatted(.dateTime.weekday(.wide).day().month(.wide)) ?? key)
                    .font(.acornCaption.weight(.semibold)).foregroundStyle(AcornColor.inkSecondary)
                Spacer()
                if context?.readOnly == false {
                    Button { context?.sheet = .add(table, [date.id: .string(key)]) } label: { Image(systemName: "plus") }
                        .buttonStyle(.acornIcon(size: 26)).accessibilityLabel("Add on this day")
                }
            }
            .padding(.leading, 12).padding(.trailing, 6).padding(.vertical, 5)
            if rows.isEmpty {
                Text("Nothing on this day.").font(.acornCallout).foregroundStyle(AcornColor.inkTertiary)
                    .frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal, 12).padding(.bottom, 10)
            }
            ForEach(rows.sorted { ($0.cells[date.id]?.stringValue ?? "") < ($1.cells[date.id]?.stringValue ?? "") }) { r in
                RowDivider(inset: 12)
                DataListRow(table: table, row: r, columns: plan.columns, hidden: date.id,
                            lead: (r.cells[date.id]?.stringValue).flatMap { $0.count > 10 ? String($0.dropFirst(11).prefix(5)) : nil })
            }
        }
        .acornSurface(radius: Radius.m)
        .transition(.opacity)
    }
}

private struct ChipDrag: ViewModifier {
    var text: String?
    func body(content: Content) -> some View { if let text { content.draggable(text) } else { content } }
}

private struct ScrollIf: ViewModifier {
    var on: Bool
    func body(content: Content) -> some View {
        if on { ScrollView { content.padding(.bottom, 24) } } else { content }
    }
}
