import SwiftUI

struct SelectionMark: View {
    var on: Bool

    var body: some View {
        Image(systemName: on ? "checkmark.circle.fill" : "circle")
            .font(.system(size: 18))
            .foregroundStyle(on ? AcornColor.accent : AcornColor.inkTertiary)
            .contentTransition(.symbolEffect(.replace))
            .accessibilityHidden(true)
    }
}
