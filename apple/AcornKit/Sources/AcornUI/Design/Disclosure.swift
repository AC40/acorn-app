import SwiftUI

extension View {
    /// On a Mac only the small arrow of a disclosure group takes clicks; this
    /// makes its label work, too, as on an iPhone.
    func togglesDisclosure(_ open: Binding<Bool>) -> some View {
        #if os(macOS)
        frame(maxWidth: .infinity, alignment: .leading)
            .contentShape(Rectangle())
            .onTapGesture { withAnimation(Motion.standard) { open.wrappedValue.toggle() } }
        #else
        self
        #endif
    }
}

/// The arrow of a button that opens a part of the page below it. It turns
/// when the part is open.
struct FoldChevron: View {
    var isOpen: Bool
    var body: some View {
        Image(systemName: "chevron.down").font(.system(size: 9, weight: .bold)).foregroundStyle(AcornColor.inkSecondary)
            .rotationEffect(.degrees(isOpen ? 180 : 0)).accessibilityHidden(true)
    }
}
