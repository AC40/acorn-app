import SwiftUI

/// How far something is, as a thin line.
struct ProgressLine: View {
    var value: Double
    var body: some View {
        GeometryReader { g in
            Capsule().fill(AcornColor.hairlineStrong)
                .overlay(alignment: .leading) { Capsule().fill(AcornColor.accent).frame(width: max(4, g.size.width * min(1, max(0, value)))) }
        }
        .frame(height: 4)
        .animation(Motion.standard, value: value)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Progress").accessibilityValue("\(Int(value * 100)) percent")
    }
}

/// The steps of something that takes a while, with the one it is at.
struct StepLine: View {
    var steps: [String]
    var current: Int
    var tint: Color
    /// The current step is a state that lasts, not work: no ring.
    var rests = false

    var body: some View {
        HStack(spacing: 0) {
            ForEach(Array(steps.enumerated()), id: \.offset) { i, s in
                if i > 0 { Capsule().fill(i <= current ? tint.opacity(0.5) : AcornColor.hairlineStrong).frame(height: 2).frame(minWidth: 10, maxWidth: 48).padding(.horizontal, 8) }
                HStack(spacing: 6) {
                    ZStack {
                        if i < current {
                            Image(systemName: "checkmark").font(.system(size: 9, weight: .heavy)).foregroundStyle(tint).transition(.pop)
                        } else if i == current, !rests {
                            SpinnerRing(color: tint, size: 12).transition(.pop)
                        } else {
                            Circle().fill(i == current ? tint : AcornColor.hairlineStrong).frame(width: 7, height: 7).transition(.pop)
                        }
                    }
                    .frame(width: 14, height: 14)
                    Text(s).font(.acornCallout.weight(i == current ? .semibold : .regular)).foregroundStyle(i == current ? AcornColor.ink : AcornColor.inkTertiary)
                        .lineLimit(1).minimumScaleFactor(0.85)
                }
                .layoutPriority(1)
            }
        }
        .animation(Motion.standard, value: current)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Step \(min(current + 1, steps.count)) of \(steps.count): \(steps[min(current, steps.count - 1)])")
    }
}
