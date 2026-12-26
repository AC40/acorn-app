#if os(macOS)
import AcornFixtures
import AcornKit
import AppKit
import SwiftUI
import Testing
@testable import AcornUI

/// The Mac's window while the user changes from one server to another.
@MainActor
@Suite("Changing the server", .serialized, .timeLimit(.minutes(3)))
struct ServerSwitchTests {
    private func account(_ name: String) -> ServerAccount {
        ServerAccount(serverURL: URL(string: "http://\(name)-\(UUID().uuidString.lowercased()).example:7777")!, token: name, deviceId: "d", serverName: name)
    }

    /// Where the window keeps its pages.
    private func stage(in v: NSView) -> PageStage.Floor? {
        if let floor = v as? PageStage.Floor { return floor }
        return v.subviews.lazy.compactMap { stage(in: $0) }.first
    }

    @Test func thePagesOfTheOldServerDoNotStay() async throws {
        _ = NSApplication.shared
        let one = account("one"), two = account("two")
        let app = AppModel(credentials: InMemoryCredentialStore([one, two]), transport: FixtureTransport())
        app.activate(one)
        app.selection = .inbox
        defer {
            app.store?.stop()
            for a in [one, two] { SnapshotCache.remove(for: a) }
        }
        let w = NSWindow(contentRect: NSRect(x: -32000, y: -32000, width: 1100, height: 700), styleMask: [.titled, .resizable, .fullSizeContentView], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        w.contentView = NSHostingView(rootView: AcornRootView().environment(app))
        w.orderBack(nil)
        defer { w.close() }
        let content = try #require(w.contentView)
        try await until("the Inbox of the first server") { stage(in: content)?.subviews.isEmpty == false }
        let before = try #require(stage(in: content)), inbox = try #require(before.subviews.first)

        app.activate(two)
        try await until("the pages of the second server") { stage(in: content).map { $0 !== before && !$0.subviews.isEmpty } ?? false }
        #expect(app.selection == .inbox)
        #expect(inbox.window == nil, "The Inbox of the first server is still in the window")
    }
}
#endif
