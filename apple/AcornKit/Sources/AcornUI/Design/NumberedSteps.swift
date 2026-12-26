import SwiftUI

/// Numbered steps, one line each.
struct NumberedSteps: View {
    var steps: [String]
    init(_ steps: [String]) { self.steps = steps }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            ForEach(Array(steps.enumerated()), id: \.offset) { i, step in
                HStack(alignment: .firstTextBaseline, spacing: 10) {
                    Text("\(i + 1)").font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.accent).frame(width: textScaled(16), alignment: .leading)
                    Text(markdown: step).font(.acornCallout).foregroundStyle(AcornColor.ink).fixedSize(horizontal: false, vertical: true)
                    Spacer(minLength: 0)
                }
                .accessibilityElement(children: .combine)
            }
        }
    }
}
