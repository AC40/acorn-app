import AcornKit
import Charts
import SwiftUI

/// Rows added up by one column: bars, a line or a pie.
struct DataChartView: View {
    var spec: DataViewSpec
    var plan: DataViewPlan
    var rows: [PageDataRow]
    var full = false
    @Environment(\.pageDataPrint) private var print
    @State private var picked: String?
    @Environment(\.dynamicTypeSize) private var typeSize
    @State private var pickedDay: Date?
    @State private var width: CGFloat = 0

    struct Point: Identifiable, Equatable {
        var id: String
        var label: String
        var value: Double
        var day: Date?
        var tint: Color
    }

    var body: some View {
        if let x = plan.x {
            let monthly = spansMonths(x)
            let points = Self.points(rows, x: x, y: plan.y, monthly: monthly)
            VStack(alignment: .leading, spacing: 10) {
                let about = plan.y.map { "\($0.name) by \(x.name)" } ?? "Rows by \(x.name)"
                HStack {
                    // Not twice, when the view is named like this already.
                    Text(about.caseInsensitiveCompare(spec.title ?? "") == .orderedSame ? "Total \(text(points.reduce(0) { $0 + $1.value }))" : about).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                    Spacer()
                    if let p = selected(points, monthly) {
                        Text("\(p.label): \(text(p.value))").font(.acornCaption.monospacedDigit().weight(.medium)).foregroundStyle(AcornColor.ink).transition(.opacity)
                    }
                }
                if points.isEmpty {
                    Text("Nothing to draw yet.").font(.acornCallout).foregroundStyle(AcornColor.inkTertiary).frame(maxWidth: .infinity, minHeight: 120)
                } else {
                    switch spec.chart {
                    case .pie: pie(points)
                    case .bar, .line: axes(points, monthly)
                    }
                }
            }
            .padding(14)
            .acornSurface(radius: Radius.m)
            .animation(print ? nil : Motion.gentle(Motion.standard), value: points)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel("Chart. " + points.prefix(12).map { "\($0.label): \(text($0.value))" }.joined(separator: ", "))
        }
    }

    private func text(_ v: Double) -> String { DataCells.number(v, unit: plan.y?.unit) }

    // MARK: Drawing

    @ViewBuilder private func axes(_ points: [Point], _ monthly: Bool) -> some View {
        let dated = points.allSatisfy { $0.day != nil }
        let unit: Calendar.Component = monthly ? .month : .day
        let on = selected(points, monthly)
        // One way to write all the numbers of an axis: 5k and 10k, never 5.000 and 10k.
        let short = (points.map { abs($0.value) }.max() ?? 0) >= 10_000
        let chart = Chart(points) { p in
            if dated, let day = p.day {
                if spec.chart == .line {
                    LineMark(x: .value("Date", day, unit: unit), y: .value("Value", p.value)).foregroundStyle(AcornColor.accent).interpolationMethod(.monotone)
                    PointMark(x: .value("Date", day, unit: unit), y: .value("Value", p.value)).foregroundStyle(AcornColor.accent).symbolSize(on?.id == p.id ? 80 : 26)
                } else {
                    BarMark(x: .value("Date", day, unit: unit), y: .value("Value", p.value)).foregroundStyle(AcornColor.accent).opacity(on == nil || on?.id == p.id ? 1 : 0.45).cornerRadius(3)
                }
            } else if spec.chart == .line {
                LineMark(x: .value("Name", p.label), y: .value("Value", p.value)).foregroundStyle(AcornColor.accent)
                PointMark(x: .value("Name", p.label), y: .value("Value", p.value)).foregroundStyle(p.tint).symbolSize(on?.id == p.id ? 80 : 30)
            } else {
                BarMark(x: .value("Name", p.label), y: .value("Value", p.value), width: .ratio(0.62)).foregroundStyle(p.tint).opacity(on == nil || on?.id == p.id ? 1 : 0.45).cornerRadius(4)
            }
        }
        .chartYAxis {
            AxisMarks(position: .leading, values: .automatic(desiredCount: 4)) { v in
                AxisGridLine().foregroundStyle(AcornColor.hairline)
                AxisValueLabel { if let n = v.as(Double.self) { Text(short ? n.formatted(.number.notation(.compactName).precision(.fractionLength(0...1))) : n.formatted(.number.precision(.fractionLength(0...1)))) } }
            }
        }
        .chartXAxis {
            if dated { AxisMarks(values: .automatic(desiredCount: 6)) { _ in AxisValueLabel(format: monthly ? .dateTime.month(.abbreviated) : .dateTime.day().month(.abbreviated)) } } else {
                AxisMarks { v in
                    AxisValueLabel {
                        // Long names take two lines instead of running into each other.
                        if let name = v.as(String.self) {
                            Text(name).lineLimit(2).multilineTextAlignment(.center).minimumScaleFactor(0.8)
                                .frame(width: points.count > 12 || width == 0 ? nil : max(30, (width - 44) / CGFloat(points.count) - 4))
                        }
                    }
                }
            }
        }
        .frame(height: full ? 340 : 200)
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width = $0 }
        if dated { chart.chartXSelection(value: $pickedDay) } else { chart.chartXSelection(value: $picked) }
    }

    /// "12 %"; a small part is not nothing: "<1 %".
    static func share(_ value: Double, of total: Double) -> String {
        guard total > 0 else { return "" }
        let part = value / total, percent = FloatingPointFormatStyle<Double>.Percent.percent.precision(.fractionLength(0))
        return part > 0 && part < 0.005 ? "<" + 0.01.formatted(percent) : part.formatted(percent)
    }

    private func pie(_ points: [Point]) -> some View {
        let parts = Self.slices(points)
        let total = parts.reduce(0) { $0 + $1.value }
        let ring = Chart(parts) { p in
            SectorMark(angle: .value(p.label, p.value), innerRadius: .ratio(0.6), angularInset: 1.2).foregroundStyle(p.tint).cornerRadius(3)
        }
        .frame(width: full ? 240 : 140, height: full ? 240 : 140)
        let legend = VStack(alignment: .leading, spacing: 6) {
                ForEach(parts) { p in
                    let name = Text(p.label.replacingOccurrences(of: "\n", with: " ")).font(.acornCaption).foregroundStyle(AcornColor.ink)
                    let value = Text(text(p.value)).font(.acornCaption.monospacedDigit()).foregroundStyle(AcornColor.inkSecondary)
                    let share = Text(Self.share(p.value, of: total)).font(.acornCaption.monospacedDigit()).foregroundStyle(AcornColor.inkTertiary)
                    HStack(alignment: .firstTextBaseline, spacing: 6) {
                        Circle().fill(p.tint).frame(width: 8, height: 8)
                        if typeSize.isAccessibilitySize {
                            VStack(alignment: .leading, spacing: 0) { name.lineLimit(3); value; share }
                            Spacer(minLength: 0)
                        } else {
                            name.lineLimit(1)
                            Spacer(minLength: 6)
                            value.lineLimit(1).fixedSize()
                            share.lineLimit(1).fixedSize().frame(minWidth: textScaled(40), alignment: .trailing)
                        }
                    }
                }
            }
        // Beside the ring when the names fit there, else below it.
        return ViewThatFits(in: .horizontal) {
            HStack(spacing: 18) { ring; legend.frame(maxWidth: 440); Spacer(minLength: 0) }
            VStack(spacing: 14) { ring; legend }.frame(maxWidth: .infinity)
        }
    }

    private func selected(_ points: [Point], _ monthly: Bool) -> Point? {
        if let picked { return points.first { $0.label == picked } }
        guard let pickedDay else { return nil }
        return points.first { p in p.day.map { DataCells.calendar.isDate($0, equalTo: pickedDay, toGranularity: monthly ? .month : .day) } ?? false }
    }

    // MARK: Adding up

    private func spansMonths(_ x: PageColumn) -> Bool {
        guard x.type == .date else { return false }
        let days = rows.compactMap { $0.cells[x.id]?.stringValue }.sorted()
        guard let a = days.first.flatMap(DataCells.parseDate)?.date, let b = days.last.flatMap(DataCells.parseDate)?.date else { return false }
        return b.timeIntervalSince(a) > 75 * 86400
    }

    static let palette: [Color] = [AcornColor.sky, AcornColor.moss, AcornColor.amber, AcornColor.plum, AcornColor.rust, AcornColor.inkTertiary]

    /// One point for each value of `x`: the sum of `y`, or how many rows.
    static func points(_ rows: [PageDataRow], x: PageColumn, y: PageColumn?, monthly: Bool) -> [Point] {
        var sums: [String: Double] = [:], order: [String] = []
        for r in rows {
            var key = DataCells.text(x, r.cells[x.id])
            if x.type == .date { key = String(key.prefix(monthly ? 7 : 10)); if key.isEmpty { continue } }
            if x.type == .checkbox { key = key.isEmpty ? "No" : "Yes" }
            if let y, r.cells[y.id] == nil { continue }
            if sums[key] == nil { order.append(key) }
            sums[key, default: 0] += y.map { r.cells[$0.id]?.doubleValue ?? 0 } ?? 1
        }
        switch x.type {
        case .choice:
            let rank = Dictionary(x.options.enumerated().map { ($1.name, $0) }, uniquingKeysWith: { a, _ in a })
            order.sort { rank[$0] ?? 999 < rank[$1] ?? 999 }
        case .date: order.sort()
        case .number: order.sort { Double($0) ?? .infinity < Double($1) ?? .infinity }
        default: break // as the rows are sorted
        }
        let points = order.map { key -> Point in
            let tint = x.type == .choice ? x.options.first { $0.name == key }?.tint ?? AcornColor.inkTertiary : AcornColor.accent
            let day = x.type == .date ? DataCells.parseDate(monthly ? key + "-01" : key)?.date : nil
            let label = day.map { $0.formatted(monthly ? .dateTime.month(.abbreviated).year() : .dateTime.day().month(.abbreviated)) }
                ?? (key.isEmpty ? "Empty" : x.type == .number ? DataCells.number(Double(key) ?? 0, unit: x.unit) : key)
            return Point(id: key, label: label, value: sums[key] ?? 0, day: day, tint: tint)
        }
        // Bars nobody can read say less than the largest ones.
        guard x.type != .date, points.count > 24 else { return points }
        let top = Set(points.sorted { $0.value > $1.value }.prefix(23).map(\.id))
        let rest = points.filter { !top.contains($0.id) }
        return points.filter { top.contains($0.id) } + [Point(id: "…", label: "Others", value: rest.reduce(0) { $0 + $1.value }, tint: AcornColor.inkTertiary)]
    }

    /// At most six slices, each in a colour of its own.
    static func slices(_ points: [Point]) -> [Point] {
        var list = points.filter { $0.value > 0 }.sorted { $0.value > $1.value }
        if list.count > 6 {
            let rest = list[5...].reduce(0) { $0 + $1.value }
            list = Array(list.prefix(5)) + [Point(id: "…", label: "Others", value: rest, tint: AcornColor.inkTertiary)]
        }
        let plain = Set(list.map { "\($0.tint)" }).count < list.count
        return plain ? list.enumerated().map { i, p in var p = p; p.tint = palette[i % palette.count]; return p } : list
    }
}
