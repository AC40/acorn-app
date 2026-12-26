import SwiftUI

// Parts for things that come from somebody else: a skill, a bot, the notes of
// another assistant. The user looks at them before anything is saved.

/// A line the user should read before saying yes.
struct CautionNote: View {
    var text: String
    var symbol = "exclamationmark.triangle.fill"
    var tint = AcornColor.amber

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 7) {
            Image(systemName: symbol).font(.system(size: 11, weight: .semibold)).foregroundStyle(tint).frame(width: textScaled(15)).accessibilityHidden(true)
            Text(text).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .accessibilityElement(children: .combine)
    }
}

/// Over a page while a file is held above it.
struct ImportDropHint: View {
    var symbol: String
    var text: String

    var body: some View {
        VStack(spacing: 8) {
            Image(systemName: symbol).font(.system(size: 26, weight: .light))
            Text(text).font(.acornHeadline)
        }
        .foregroundStyle(AcornColor.accent)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .acornSurface(AcornColor.accentSoft, stroke: AcornColor.accent, lineWidth: 2, dash: [7, 5])
        .padding(14)
        .background(AcornColor.canvas.opacity(0.95))
        .allowsHitTesting(false)
        .accessibilityElement(children: .combine)
        .transition(.opacity)
    }
}
