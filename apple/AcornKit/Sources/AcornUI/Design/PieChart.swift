import AcornBlob
import AcornKit
import Charts
import SwiftUI

struct PieChart: View {
    struct Part: Equatable {
        var name: String
        var value: Double
        var tint: Color?
    }

    var parts: [Part]
    var unit: String?
    var ring: CGFloat = 140
    @Environment(\.dynamicTypeSize) private var typeSize

    static let hues: [Color] = [
        Color(light: .rgb(0x257DE0), dark: .rgb(0x338CED)), Color(light: .rgb(0xF47230), dark: .rgb(0xE76624)),
        Color(light: .rgb(0x00B894), dark: .rgb(0x00A888)), Color(light: .rgb(0xF2A600), dark: .rgb(0xD28E05)),
        Color(light: .rgb(0xEE7FAC), dark: .rgb(0xE24D8B)), Color(light: .rgb(0x008A17), dark: .rgb(0x0AAC23)),
    ]

    struct Slice: Equatable {
        var name: String
        var value: Double
        var tint: Color
    }

    static func slices(_ parts: [Part]) -> [Slice] {
        let sorted = parts.filter { $0.value > 0 }.sorted { $0.value > $1.value }
        let top = sorted.prefix(sorted.count > 6 ? 5 : 6), rest = sorted.dropFirst(top.count).reduce(0) { $0 + $1.value }
        let others = rest > 0 ? [Slice(name: String(localized: "Others"), value: rest, tint: AcornColor.inkTertiary)] : []
        let own = top.compactMap(\.tint)
        let keeps = own.count == top.count && Set((own + others.map(\.tint)).map { "\($0)" }).count == own.count + others.count
        return top.enumerated().map { Slice(name: $1.name, value: $1.value, tint: keeps ? own[$0] : hues[$0]) } + others
    }

    static func share(_ value: Double, of total: Double) -> String {
        guard total > 0 else { return "" }
        let part = value / total, percent = FloatingPointFormatStyle<Double>.Percent.percent.precision(.fractionLength(0))
        return part > 0 && part < 0.005 ? "<" + 0.01.formatted(percent) : part.formatted(percent)
    }

    var body: some View {
        let slices = Array(Self.slices(parts).enumerated())
        let total = slices.reduce(0) { $0 + $1.element.value }
        let chart = Chart(slices, id: \.offset) { _, s in
            SectorMark(angle: .value(s.name, s.value), innerRadius: .ratio(0.6), angularInset: 1.2).foregroundStyle(s.tint).cornerRadius(3)
        }
        .frame(width: ring, height: ring).accessibilityHidden(true)
        let legend = VStack(alignment: .leading, spacing: 6) { ForEach(slices, id: \.offset) { _, s in row(s, total) } }
        ViewThatFits(in: .horizontal) {
            HStack(spacing: 18) { chart; legend.frame(maxWidth: 440); Spacer(minLength: 0) }
            VStack(spacing: 14) { chart; legend }.frame(maxWidth: .infinity)
        }
    }

    private func row(_ s: Slice, _ total: Double) -> some View {
        let name = Text(s.name.replacingOccurrences(of: "\n", with: " ")).font(.acornCaption).foregroundStyle(AcornColor.ink)
        let value = Text(InlineChart.text(s.value, unit: unit)).font(.acornCaption.monospacedDigit()).foregroundStyle(AcornColor.inkSecondary)
        let share = Text(Self.share(s.value, of: total)).font(.acornCaption.monospacedDigit()).foregroundStyle(AcornColor.inkTertiary)
        return HStack(alignment: .firstTextBaseline, spacing: 6) {
            Circle().fill(s.tint).frame(width: 8, height: 8)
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
