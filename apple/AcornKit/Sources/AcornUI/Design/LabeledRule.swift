import SwiftUI

/// A line, words, a line: a mark between two parts of a thread.
struct LabeledRule<Label: View>: View {
    var tint = AcornColor.hairline
    @ViewBuilder var label: Label

    var body: some View {
        HStack(spacing: 10) {
            Rectangle().fill(tint).frame(height: 1)
            label
            Rectangle().fill(tint).frame(height: 1)
        }
    }
}
