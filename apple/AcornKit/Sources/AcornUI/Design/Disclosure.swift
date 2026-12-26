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
