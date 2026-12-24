import AcornKit
import Charts
import SwiftUI

/// A ```chart block of an answer, drawn like the charts of pages.
struct InlineChartView: View {
    var chart: InlineChart
    @State private var picked: String?
    @State private var hovering = false
    @State private var width: CGFloat = 0
    @State private var showsTable = false

    /// Colours of several series. The theme's own colours lie too close
    /// together in Quiet and Glass for a colour-blind reader; this order was
    /// checked for light and dark. One series takes the accent.
    static let hues: [Color] = [
        Color(light: .rgb(0x257DE0), dark: .rgb(0x338CED)), Color(light: .rgb(0xF47230), dark: .rgb(0xE76624)),
        Color(light: .rgb(0x00B894), dark: .rgb(0x00A888)), Color(light: .rgb(0xF2A600), dark: .rgb(0xD28E05)),
        Color(light: .rgb(0xEE7FAC), dark: .rgb(0xE24D8B)), Color(light: .rgb(0x008A17), dark: .rgb(0x0AAC23)),
    ]

    private struct Point: Identifiable {
        var id: String
        var x: String
        var series: String
        var value: Double
        var tint: Color
    }

    /// Rows may have the same name: the place makes them different.
    private var names: [String] { chart.labels.indices.map { "\($0)" } }
    private func tint(_ i: Int) -> Color { chart.series.count == 1 && chart.kind != .pie ? AcornColor.accent : Self.hues[i % Self.hues.count] }

    private var points: [Point] {
        chart.series.enumerated().flatMap { i, s in
            s.values.enumerated().compactMap { r, v in v.map { Point(id: "\(i).\(r)", x: names[r], series: s.name, value: $0, tint: tint(i)) } }
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            header
            if showsTable {
                let t = chart.table
                TableBox(header: t.header, alignments: [.leading] + chart.series.map { _ in .trailing }, rows: t.rows, font: .acornCallout)
            } else if chart.kind == .pie {
                pie
            } else {
                axes
                if chart.series.count > 1 { legend }
            }
        }
        .padding(14)
        .acornSurface(radius: Radius.m)
        #if os(macOS)
        .onHover { hovering = $0 }
        #endif
        .contextMenu { actions }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Chart. \(chart.title ?? "") " + summary)
    }

    @ViewBuilder private var actions: some View {
        Button(showsTable ? "Show as Chart" : "Show as Table", systemImage: showsTable ? "chart.bar" : "tablecells") { showsTable.toggle() }
        Button("Copy Numbers", systemImage: "doc.on.doc") { Clipboard.copy(TableText.spreadsheet(header: chart.table.header, rows: chart.table.rows)) }
    }

    private var header: some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            if let title = chart.title {
                Text(title).font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.ink).fixedSize(horizontal: false, vertical: true)
            } else if chart.series.count == 1 {
                Text(chart.series[0].name).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
            }
            Spacer(minLength: 8)
            if let picked, let row = Int(picked), chart.labels.indices.contains(row), !showsTable {
                Text(readout(row)).font(.acornCaption.monospacedDigit().weight(.medium)).foregroundStyle(AcornColor.ink).lineLimit(2).multilineTextAlignment(.trailing)
            } else {
                #if os(macOS)
                Button { showsTable.toggle() } label: { Image(systemName: showsTable ? "chart.bar" : "tablecells").font(.system(size: 11.5, weight: .medium)) }
                    .buttonStyle(.plain).foregroundStyle(AcornColor.inkSecondary)
                    .opacity(hovering || showsTable ? 1 : 0)
                    .help(showsTable ? "Show as chart" : "Show as table").accessibilityLabel(showsTable ? "Show as chart" : "Show as table")
                #else
                Menu { actions } label: { Image(systemName: "ellipsis").font(.system(size: 13, weight: .semibold)).frame(width: 34, height: 24).contentShape(Rectangle()) }
                    .buttonStyle(.plain).foregroundStyle(AcornColor.inkSecondary).accessibilityLabel("More for this chart")
                #endif
            }
        }
        .frame(minHeight: textScaled(18))
    }

    private func text(_ v: Double) -> String { DataCells.number(v, unit: chart.unit) }

    private func readout(_ row: Int) -> String {
        let values = chart.series.compactMap { s in s.values[row].map { chart.series.count == 1 ? text($0) : "\(s.name) \(text($0))" } }
        return "\(chart.labels[row]): " + (values.isEmpty ? "no value" : values.joined(separator: " · "))
    }

    private var summary: String { chart.labels.indices.prefix(12).map(readout).joined(separator: ". ") }

    private var axes: some View {
        let points = points
        let short = (points.map { abs($0.value) }.max() ?? 0) >= 10_000
        let several = chart.series.count > 1
        let step = max(1, Int((Double(chart.labels.count) / max(2, Double(width) / textScaled(56))).rounded(.up)))
        return Chart(points) { p in
            if chart.kind == .line {
                LineMark(x: .value("Name", p.x), y: .value("Value", p.value), series: .value("Series", p.series))
                    .foregroundStyle(p.tint).lineStyle(StrokeStyle(lineWidth: 2, lineCap: .round, lineJoin: .round))
                if chart.labels.count <= 24 || picked == p.x {
                    PointMark(x: .value("Name", p.x), y: .value("Value", p.value)).foregroundStyle(p.tint).symbolSize(picked == p.x ? 80 : 26)
                }
            } else if several {
                BarMark(x: .value("Name", p.x), y: .value("Value", p.value), width: .ratio(0.86)).position(by: .value("Series", p.series))
                    .foregroundStyle(p.tint).opacity(picked == nil || picked == p.x ? 1 : 0.45).cornerRadius(3)
            } else {
                BarMark(x: .value("Name", p.x), y: .value("Value", p.value), width: .ratio(0.62))
                    .foregroundStyle(p.tint).opacity(picked == nil || picked == p.x ? 1 : 0.45).cornerRadius(4)
            }
        }
        .chartXScale(domain: names)
        .chartLegend(.hidden)
        .chartXSelection(value: $picked)
        .chartYAxis {
            AxisMarks(position: .leading, values: .automatic(desiredCount: 4)) { v in
                AxisGridLine().foregroundStyle(AcornColor.hairline)
                AxisValueLabel {
                    if let n = v.as(Double.self) {
                        Text(short ? n.formatted(.number.notation(.compactName).precision(.fractionLength(0...1))) : n.formatted(.number.precision(.fractionLength(0...2))))
                            .font(.acornMicro).foregroundStyle(AcornColor.inkSecondary)
                    }
                }
            }
        }
        .chartXAxis {
            AxisMarks(values: names.enumerated().filter { $0.offset % step == 0 }.map(\.element)) { v in
                AxisValueLabel {
                    if let i = v.as(String.self).flatMap({ Int($0) }), chart.labels.indices.contains(i) {
                        Text(chart.labels[i]).font(.acornMicro).foregroundStyle(AcornColor.inkSecondary)
                            .lineLimit(2).multilineTextAlignment(.center)
                            .frame(width: width == 0 ? nil : max(30, (width - 44) / CGFloat(chart.labels.count) * CGFloat(step) - 4))
                    }
                }
            }
        }
        .frame(height: textScaled(210))
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width = $0 }
    }

    private var legend: some View {
        FlowLayout(spacing: 12) {
            ForEach(Array(chart.series.enumerated()), id: \.offset) { i, s in
                HStack(spacing: 5) {
                    Circle().fill(tint(i)).frame(width: 8, height: 8)
                    Text(s.name).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                }
            }
        }
    }

    /// At most six parts; the smallest go together.
    private var slices: [(name: String, value: Double, tint: Color)] {
        var list = zip(chart.labels, chart.series[0].values).compactMap { n, v in v.flatMap { $0 > 0 ? (name: n, value: $0) : nil } }.sorted { $0.value > $1.value }
        var rest = 0.0
        if list.count > 6 { rest = list[5...].reduce(0) { $0 + $1.value }; list = Array(list.prefix(5)) }
        return list.enumerated().map { ($1.name, $1.value, Self.hues[$0]) } + (rest > 0 ? [("Others", rest, AcornColor.inkTertiary)] : [])
    }

    private var pie: some View {
        let parts = slices, total = parts.reduce(0) { $0 + $1.value }
        let ring = Chart(Array(parts.enumerated()), id: \.offset) { _, p in
            SectorMark(angle: .value(p.name, p.value), innerRadius: .ratio(0.6), angularInset: 1.2).foregroundStyle(p.tint).cornerRadius(3)
        }
        .frame(width: 140, height: 140).accessibilityHidden(true)
        let list = VStack(alignment: .leading, spacing: 6) {
            ForEach(Array(parts.enumerated()), id: \.offset) { _, p in
                HStack(spacing: 6) {
                    Circle().fill(p.tint).frame(width: 8, height: 8)
                    Text(p.name).font(.acornCaption).foregroundStyle(AcornColor.ink).lineLimit(1)
                    Spacer(minLength: 6)
                    Text(text(p.value)).font(.acornCaption.monospacedDigit()).foregroundStyle(AcornColor.inkSecondary).lineLimit(1).fixedSize()
                    Text((p.value / total).formatted(.percent.precision(.fractionLength(0)))).font(.acornCaption.monospacedDigit())
                        .foregroundStyle(AcornColor.inkTertiary).frame(width: textScaled(36), alignment: .trailing)
                }
            }
        }
        return ViewThatFits(in: .horizontal) {
            HStack(spacing: 18) { ring; list.frame(minWidth: textScaled(190), maxWidth: textScaled(300)); Spacer(minLength: 0) }
            VStack(spacing: 14) { ring; list }.frame(maxWidth: .infinity)
        }
    }
}
