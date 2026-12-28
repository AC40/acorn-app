import SwiftUI

extension View {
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

struct FoldChevron: View {
    var isOpen: Bool
    var body: some View {
        Image(systemName: "chevron.down").font(.system(size: 9, weight: .bold)).foregroundStyle(AcornColor.inkSecondary)
            .rotationEffect(.degrees(isOpen ? 180 : 0)).accessibilityHidden(true)
    }
}
