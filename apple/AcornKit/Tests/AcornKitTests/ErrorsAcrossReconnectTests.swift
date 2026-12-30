import AcornFixtures
import Foundation
import Testing
@testable import AcornKit

@MainActor
@Suite("Errors of a lost connection when it is back", .timeLimit(.minutes(1)))
struct ErrorsAcrossReconnectTests {
    private struct FoundThenAnswers: HTTPTransport {
        let route: ServerRouteTests.Net
        func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
            try await request.url?.path == "/api/prove" ? route.send(request) : FixtureTransport().send(request)
        }
    }

    @MainActor private struct AwayServer {
        let socket: EventStreamTests.SocketServer
        let url: URL
        let net = ServerRouteTests.Net([:])
        var account: ServerAccount

        init() async throws {
            socket = try EventStreamTests.SocketServer(says: [EventStreamTests.hello], answersPings: true)
            url = try #require(URL(string: "http://127.0.0.1:\(await socket.start())"))
            account = ServerAccount(serverURL: url, token: "acd_test", deviceId: "dev", serverName: "Oak")
            account.addresses = ServerAddresses(proves: true)
        }

        func comesBack() { net.set([url: .mine]) }
    }

    nonisolated private static let away = AcornError.network(URLError(.cannotConnectToHost))
    nonisolated private static let signedOut = AcornError(code: "unauthorized", message: "This device isn't signed in.", status: 401)
    nonisolated private static let refused = AcornError(code: "no_shape", message: "The brain drew nothing that looks right.", status: 502)
    private let backoff = Backoff(base: 0.05, cap: 0.2)

    private func afterTheReconnect(_ error: AcornError, inBackground: Bool) async throws -> AcornError? {
        let server = try await AwayServer()
        defer { server.socket.stop() }
        let store = AcornStore(account: server.account, transport: FoundThenAnswers(route: server.net))
        store.streamBackoff = backoff
        store.start()
        defer { store.stop() }
        try await until("the connection is lost") { store.streamState.isOffline && store.lastError != nil }
        store.clearError()
        store.report(error, inBackground: inBackground)
        #expect(store.lastError == error)
        server.comesBack()
        store.reconnectNow()
        try await until("the connection is live") { store.streamState == .connected }
        return store.lastError
    }

    @Test(arguments: [away, signedOut]) func aLoadIsForgotten(_ error: AcornError) async throws {
        #expect(try await afterTheReconnect(error, inBackground: true) == nil)
    }

    @Test(arguments: [away, signedOut]) func anActionStaysUnfinished(_ error: AcornError) async throws {
        #expect(try await afterTheReconnect(error, inBackground: false) == .unfinished)
    }

    @Test func anotherErrorStaysAsItIs() async throws {
        #expect(try await afterTheReconnect(Self.refused, inBackground: false) == Self.refused)
    }

    @Test func noStateBetweenLostAndLiveCountsAsOnline() async throws {
        let server = try await AwayServer()
        defer { server.socket.stop() }
        let stream = EventStream(api: APIClient(account: server.account, transport: server.net), backoff: backoff)
        defer { stream.stop() }
        let (states, continuation) = AsyncStream<StreamState>.makeStream()
        stream.onStateChange = { continuation.yield($0) }
        stream.start()
        var sinceLost: [StreamState] = []
        for await state in states {
            if state == .connected { break }
            guard state.isOffline || !sinceLost.isEmpty else { continue }
            sinceLost.append(state)
            if case .waiting = state {
                server.comesBack()
                stream.reconnectNow()
            }
        }
        #expect(sinceLost.count > 1 && sinceLost.allSatisfy(\.isOffline))
        #expect(sinceLost.contains { if case .connecting = $0 { true } else { false } })
    }
}
