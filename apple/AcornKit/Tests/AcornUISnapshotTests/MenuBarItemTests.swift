#if os(macOS)
import AcornFixtures
import AcornKit
import SwiftUI
import Testing
@testable import AcornUI

@MainActor struct MenuBarItemTests {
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

    @Test func theSmallWindowShowsTheLockInPlaceOfItsContent() async throws {
        let store = Fixtures.store()
        await store.refreshAll()
        try #require(!store.pendingApprovals.isEmpty)
        let app = AppModel(store: store)
        let space = SharedSpace(root: FileManager.default.temporaryDirectory.appendingPathComponent("acorn-menubar-\(UUID().uuidString)"))
        let hub = SystemHub(space: space, shared: nil, authenticator: FakeAuthenticator(), transport: FixtureTransport())
        hub.start(app: app, covers: false)
        func height() -> CGFloat { NSHostingView(rootView: MenuBarContent().environment(app)).fittingSize.height }
        let open = height()
        try await hub.lock.setOn(true)
        hub.lock.lockNow()
        #expect(app.isLocked && height() != open)
    }
}
#endif
