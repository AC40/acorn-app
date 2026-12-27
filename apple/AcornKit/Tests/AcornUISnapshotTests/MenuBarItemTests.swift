#if os(macOS)
import SwiftUI
import Testing
@testable import AcornUI

@MainActor struct MenuBarItemTests {
    /// A write of the same value made the app hang: see `MenuBarItem.inserted`.
    @Test func onlyAChangeIsWritten() {
        var shown = true, writes = 0
        let item = MenuBarItem.inserted(Binding(get: { shown }, set: { shown = $0; writes += 1 }))
        item.wrappedValue = true
        #expect(writes == 0)
        item.wrappedValue = false
        #expect(!shown && writes == 1)
        item.wrappedValue = false
        #expect(writes == 1)
        item.wrappedValue = true
        #expect(shown && writes == 2)
    }
}
#endif
