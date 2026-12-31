import AcornFixtures
import Foundation
import Testing
@testable import AcornKit
@testable import AcornUI

@MainActor
@Suite("Actions on a chat")
struct ChatActionTests {
    private func setUp() async throws -> (AppModel, AcornStore, ScriptedServer, String) {
        let server = ScriptedServer(otherwise: FixtureTransport())
        let store = AcornStore(account: Fixtures.account, transport: server)
        await store.refreshAll()
        try #require(store.lastError == nil)
        return (AppModel(store: store), store, server, try #require(store.bots.first).id)
    }

    private func changes(_ server: ScriptedServer) -> Int { server.requests.filter { $0.httpMethod == "PATCH" }.count }

    @Test func aChatIsMutedOnlyWhenTheServerTookIt() async throws {
        let (app, store, server, id) = try await setUp()
        server.on("PATCH /api/chat-list/chats/\(id)", 200, #"{"pins":[],"sections":[],"chats":{"\#(id)":{"muted":true}}}"#)
        server.delay = .seconds(1)
        app.setMuted(id, true)
        try await until("the change shows") { store.isMuted(id) }
        #expect(app.notice == nil)
        try await until("the notice shows") { app.notice != nil }
        #expect(app.notice?.symbol == "bell.slash" && store.isMuted(id) && store.lastError == nil)
    }

    @Test func offlineNothingClaimsToBeDone() async throws {
        let (app, store, server, id) = try await setUp()
        let before = store.chatList
        server.offline = true
        let actions: [(String, () -> Void)] = [
            ("mute", { app.setMuted(id, true) }), ("unmute", { app.setMuted(id, false) }), ("hide", { app.setHidden(id, true) }), ("pin", { app.setPinned(id, true) }),
        ]
        for (name, act) in actions {
            let reports = store.errorReports
            store.clearError()
            act()
            try await until("\(name) has failed") { store.lastError != nil }
            #expect(store.lastError?.isConnectivity == true && store.errorReports == reports + 1, "\(name)")
            #expect(app.notice == nil && app.undo == nil && store.chatList == before, "\(name)")
        }
    }

    @Test func twoChangesThatFailTogetherLeaveNothingBehind() async throws {
        let (app, store, server, id) = try await setUp()
        let other = try #require(store.bots.last).id, before = store.chatList, reports = store.errorReports
        try #require(other != id)
        server.offline = true
        server.delay = .seconds(1)
        app.setMuted(id, true)
        app.setMuted(other, true)
        try await until("both show") { store.isMuted(id) && store.isMuted(other) }
        try await until("both have failed") { store.errorReports == reports + 2 }
        #expect(store.chatList == before && app.notice == nil && changes(server) == 2)
    }

    @Test func aHiddenChatComesBackWithUndo() async throws {
        let (app, store, server, id) = try await setUp()
        let call = "PATCH /api/chat-list/chats/\(id)"
        server.on(call, 200, #"{"pins":[],"sections":[],"chats":{"\#(id)":{"hidden":true}}}"#)
        server.on(call, 200, #"{"pins":[],"sections":[],"chats":{}}"#)
        app.setHidden(id, true)
        try await until("the undo is offered") { app.undo?.run != nil }
        #expect(store.chatList.place(id).hidden)
        app.runUndo()
        try await until("the chat is back") { !store.chatList.place(id).hidden && changes(server) == 2 }
        #expect(app.undo == nil && store.lastError == nil)
    }
}
