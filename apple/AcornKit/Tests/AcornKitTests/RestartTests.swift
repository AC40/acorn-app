import AcornFixtures
import Foundation
import Testing
@testable import AcornKit
import AcornFixtures

/// What a server that stops refuses is asked again when it is back.
@Suite("A server that stops")
@MainActor
struct RestartTests {
    let server = ScriptedServer(otherwise: FixtureTransport())
    static let stopping = #"{"error":{"code":"stopping","message":"The server is stopping."}}"#
    static let compact = "POST /api/bots/scout/session/compact"

    private var store: AcornStore {
        let store = AcornStore(account: Fixtures.account, transport: server)
        store.outbox.backoff.base = 0.01
        return store
    }
    private func asked(_ call: String) -> Int { server.calls.filter { $0 == call }.count }

    /// Refused, then away, then a new server: one wait is told, and it is done once.
    @Test func asksAgainWhenTheServerIsBack() async throws {
        let store = store
        let (info, _) = try await FixtureTransport().send(URLRequest(url: #require(URL(string: "http://acorn.test/api/info"))))
        server.on(Self.compact, 503, Self.stopping)
        server.on(Self.compact, 503, Self.stopping)
        server.on(Self.compact, 202, #"{"queued":true}"#)
        server.on("GET /api/info", fails: .cannotConnectToHost)
        server.on("GET /api/info", fails: .cannotConnectToHost)
        server.on("GET /api/info", 200, String(decoding: info, as: UTF8.self))
        var waits = 0
        _ = try await store.acrossRestart(waits: { waits += 1 }) { try await store.api.compactSession(bot: "scout") }
        #expect(waits == 1)
        #expect(asked(Self.compact) == 3)
        #expect(asked("GET /api/info") == 4)
    }

    /// Whether it was done is not known, so it is not asked again.
    @Test func aBrokenConnectionIsNotRepeated() async throws {
        let store = store
        server.on(Self.compact, fails: .networkConnectionLost)
        await #expect(throws: AcornError.self) { try await store.acrossRestart { try await store.api.compactSession(bot: "scout") } }
        #expect(asked(Self.compact) == 1)
    }

    /// A server that does not come back is an error in the end.
    @Test func givesUp() async throws {
        let store = store
        store.outbox.backoff.cap = 0.01
        server.on(Self.compact, 503, Self.stopping)
        server.on("GET /api/info", fails: .cannotConnectToHost)
        let e = await #expect(throws: AcornError.self) { try await store.acrossRestart { try await store.api.compactSession(bot: "scout") } }
        #expect(e?.isStopping == true)
        #expect(asked(Self.compact) == 2)
    }
}
