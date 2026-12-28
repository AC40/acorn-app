import SwiftUI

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
