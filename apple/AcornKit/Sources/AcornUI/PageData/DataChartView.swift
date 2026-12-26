import AcornKit
import Charts
import SwiftUI

/// Rows added up by one column: bars, a line or a pie.
struct DataChartView: View {
    var spec: DataViewSpec
    var plan: DataViewPlan
    var rows: [PageDataRow]
    var full = false
    @Environment(\.onPaper) private var print
    @State private var picked: String?
    @State private var pickedDay: Date?
    @State private var width: CGFloat = 0

    var body: some View {
        if let x = plan.x {
            let sums = DataSums(rows, x: x, y: plan.y)
            let points = sums.points
            VStack(alignment: .leading, spacing: 10) {
                let about = plan.y.map { String(localized: "\($0.name) by \(x.name)") } ?? String(localized: "Rows by \(x.name)")
                HStack {
                    // Not twice, when the view is named like this already.
                    Text(about.caseInsensitiveCompare(spec.title ?? "") == .orderedSame ? String(localized: "Total \(text(points.reduce(0) { $0 + $1.value }))") : about).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                    Spacer()
                    if let p = selected(sums) {
                        Text("\(p.label): \(text(p.value))").font(.acornCaption.monospacedDigit().weight(.medium)).foregroundStyle(AcornColor.ink).transition(.opacity)
                    }
                }
                if points.isEmpty {
                    Text("Nothing to draw yet.").font(.acornCallout).foregroundStyle(AcornColor.inkTertiary).frame(maxWidth: .infinity, minHeight: 120)
                } else {
                    switch spec.chart {
                    case .pie: PieChart(parts: points.map { PieChart.Part(name: $0.label, value: $0.value, tint: tint($0)) }, unit: plan.y?.unit, ring: full ? 240 : 140)
                    case .bar, .line: axes(sums)
                    }
                }
            }
            .padding(14)
            .acornSurface(radius: Radius.m)
            .animation(print ? nil : Motion.standard, value: points)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(String(localized: "Chart. \(points.prefix(12).map { "\($0.label): \(text($0.value))" }.joined(separator: ", "))"))
        }
    }

    private func text(_ v: Double) -> String { DataCells.number(v, unit: plan.y?.unit) }

    /// A choice has its own color; what stands for no single value is gray.
    private func tint(_ p: DataSums.Point) -> Color {
        p.option?.tint ?? (p.isRest || plan.x?.type == .choice ? AcornColor.inkTertiary : AcornColor.accent)
    }

    // MARK: Drawing

    @ViewBuilder private func axes(_ sums: DataSums) -> some View {
        let points = sums.points
        let dated = points.allSatisfy { $0.day != nil }
        let unit: Calendar.Component = sums.monthly ? .month : .day
        let on = selected(sums)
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
                PointMark(x: .value("Name", p.label), y: .value("Value", p.value)).foregroundStyle(tint(p)).symbolSize(on?.id == p.id ? 80 : 30)
            } else {
                BarMark(x: .value("Name", p.label), y: .value("Value", p.value), width: .ratio(0.62)).foregroundStyle(tint(p)).opacity(on == nil || on?.id == p.id ? 1 : 0.45).cornerRadius(4)
            }
        }
        .chartYAxis {
            AxisMarks(position: .leading, values: .automatic(desiredCount: 4)) { v in
                AxisGridLine().foregroundStyle(AcornColor.hairline)
                AxisValueLabel { if let n = v.as(Double.self) { Text(short ? n.formatted(.number.notation(.compactName).precision(.fractionLength(0...1))) : n.formatted(.number.precision(.fractionLength(0...1)))) } }
            }
        }
        .chartXAxis {
            if dated { AxisMarks(values: .automatic(desiredCount: 6)) { _ in AxisValueLabel(format: sums.monthly ? .dateTime.month(.abbreviated) : .dateTime.day().month(.abbreviated)) } } else {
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

    private func selected(_ sums: DataSums) -> DataSums.Point? {
        if let picked { return sums.points.first { $0.label == picked } }
        guard let pickedDay else { return nil }
        return sums.points.first { p in p.day.map { DataCells.calendar.isDate($0, equalTo: pickedDay, toGranularity: sums.monthly ? .month : .day) } ?? false }
    }
}
