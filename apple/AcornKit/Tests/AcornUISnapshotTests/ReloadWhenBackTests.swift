#if os(macOS)
import AcornFixtures
import AcornKit
import AppKit
import SwiftUI
import Testing
@testable import AcornUI

@MainActor
@Suite("A load that failed while the server was away", .serialized, .timeLimit(.minutes(2)))
struct ReloadWhenBackTests {
    @MainActor final class Seen {
        var shown = false
        var loads = 0, otherLoads = 0, saves = 0
    }

    private let away = AcornError.network(URLError(.cannotFindHost))
    private let gone = AcornError(code: "not_found", message: "The server doesn't know this item.", status: 404)

    @Test func onlyAnErrorOfTheConnectionIsTriedAgainAndOnlyWhenTheConnectionComesBack() {
        #expect(ErrorMessageView.reloadsBySelf(away, wasConnected: false, isConnected: true))
        #expect(ErrorMessageView.reloadsBySelf(AcornError(code: "unavailable", message: "Starting.", status: 503), wasConnected: false, isConnected: true))
        #expect(!ErrorMessageView.reloadsBySelf(gone, wasConnected: false, isConnected: true))
        #expect(!ErrorMessageView.reloadsBySelf(away, wasConnected: true, isConnected: false))
        #expect(!ErrorMessageView.reloadsBySelf(away, wasConnected: true, isConnected: true))
    }

    @Test func itRunsAgainByItselfWhenTheServerIsBack() async throws {
        _ = NSApplication.shared
        let store = AcornStore(account: Fixtures.account, transport: FixtureTransport())
        let seen = Seen()
        let cards = VStack {
            ErrorMessageView(away, reload: { seen.loads += 1 })
            ErrorMessageView(gone, reload: { seen.otherLoads += 1 })
            ErrorMessageView(away, retry: { seen.saves += 1 })
        }
        .onAppear { seen.shown = true }
        .environment(store)
        let w = NSWindow(contentRect: NSRect(x: -32000, y: -32000, width: 480, height: 400), styleMask: [.titled], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        w.contentView = NSHostingView(rootView: cards)
        w.orderBack(nil)
        defer { w.close() }
        try await until("the cards show") { seen.shown }
        #expect(store.streamState != .connected && seen.loads == 0)

        await store.startDemo()
        try await until("the failed load runs again") { seen.loads > 0 }
        try await Task.sleep(for: .milliseconds(300))
        #expect(seen.loads == 1, "The load ran \(seen.loads) times")
        #expect(seen.otherLoads == 0, "A load that failed for another reason ran again by itself")
        #expect(seen.saves == 0, "A change the user asked for ran again by itself")
    }

    @Test func aScreenLoadsAgainWhenTheServerIsBackAndOnlyIfARequestFailed() async throws {
        _ = NSApplication.shared
        let server = ScriptedServer(otherwise: FixtureTransport())
        let store = AcornStore(account: Fixtures.account, transport: server)
        let seen = Seen()
        server.offline = true
        let screen = Color.clear
            .loads {
                seen.loads += 1
                await store.refreshSecrets()
            }
            .loads(id: "asks the server nothing") { seen.otherLoads += 1 }
            .environment(store)
        let w = NSWindow(contentRect: NSRect(x: -32000, y: -32000, width: 480, height: 400), styleMask: [.titled], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        w.contentView = NSHostingView(rootView: screen)
        w.orderBack(nil)
        defer { w.close() }
        try await until("the first load has failed") { seen.loads == 1 && seen.otherLoads == 1 && store.lastError != nil }

        server.offline = false
        await store.startDemo()
        try await until("the screen loads again") { seen.loads > 1 }
        try await Task.sleep(for: .milliseconds(300))
        #expect(seen.loads == 2, "The load ran \(seen.loads) times")
        #expect(seen.otherLoads == 1, "A load without a failed request ran again")
    }

    @Test func picturesAndFileLinksInAChatLoadAgainWhenTheServerIsBack() async throws {
        _ = NSApplication.shared
        let server = ScriptedServer(otherwise: FixtureTransport())
        let store = AcornStore(account: Fixtures.account, transport: server)
        let picture = "/files/\(UUID().uuidString).png", path = "/work/\(UUID().uuidString).md"
        server.on("GET \(picture)", 200, "not a picture")
        server.on("POST /api/files/find", 200, #"{"files":[{"path":"\#(path)","root":"bot:bot_pip","file":{"name":"a.md","path":"/a.md"}}]}"#)
        server.offline = true
        func asked(_ call: String) -> Int { server.calls.filter { $0 == call }.count }
        let chat = VStack {
            RemoteImage(url: picture, api: store.api)
            RemoteImage(url: picture, api: store.api)
            FilePathLabel(path: path).environment(\.workBotId, "bot_pip")
        }
        .environment(store)
        let w = NSWindow(contentRect: NSRect(x: -32000, y: -32000, width: 480, height: 400), styleMask: [.titled], backing: .buffered, defer: false)
        w.isReleasedWhenClosed = false
        w.contentView = NSHostingView(rootView: chat)
        w.orderBack(nil)
        defer { w.close() }
        try await until("the first loads have failed") { asked("GET \(picture)") > 0 && asked("POST /api/files/find") > 0 }
        try await Task.sleep(for: .milliseconds(300))
        let pictures = asked("GET \(picture)"), links = asked("POST /api/files/find")

        server.offline = false
        await store.startDemo()
        try await until("the picture and the link are asked for again") { asked("GET \(picture)") > pictures && asked("POST /api/files/find") > links }
    }

    @Test func aPictureThatTwoPlacesWaitForNotesTheFaultForBoth() async {
        let server = ScriptedServer()
        server.offline = true
        server.delay = .milliseconds(50)
        let api = AcornStore(account: Fixtures.account, transport: server).api
        let url = "/files/\(UUID().uuidString).png", first = ConnectionFaults(), second = ConnectionFaults()
        let loads = [first, second].map { faults in
            Task { await ConnectionFaults.$current.withValue(faults) { await Pictures.load(url, maxPixel: 100, api: api) } }
        }
        for load in loads {
            let picture = await load.value
            #expect(picture?.pixels == nil)
        }
        #expect(server.calls.count == 1)
        #expect(first.seen && second.seen)
    }
}
#endif
