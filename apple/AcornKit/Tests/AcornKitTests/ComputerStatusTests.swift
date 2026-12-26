import Foundation
import Network
import Testing
@testable import AcornKit
import AcornFixtures

/// What bots may do on this device reaches the server, on a real WebSocket.
@Suite("Computer status")
@MainActor
struct ComputerStatusTests {
    /// A server that says hello and hands on every `computer.status` it gets.
    nonisolated final class StatusServer: Sendable {
        let statuses: AsyncStream<ComputerCapabilities>
        private let found: AsyncStream<ComputerCapabilities>.Continuation
        private let listener: NWListener
        private let queue = DispatchQueue(label: "test.status-server")

        init() throws {
            (statuses, found) = AsyncStream.makeStream()
            let parameters = NWParameters.tcp
            parameters.requiredLocalEndpoint = .hostPort(host: .ipv4(.loopback), port: .any)
            parameters.defaultProtocolStack.applicationProtocols.insert(NWProtocolWebSocket.Options(), at: 0)
            listener = try NWListener(using: parameters)
        }

        func start() async -> URL {
            listener.newConnectionHandler = { [self] connection in
                connection.start(queue: queue)
                let hello = NWConnection.ContentContext(identifier: "hello", metadata: [NWProtocolWebSocket.Metadata(opcode: .text)])
                connection.send(content: Data(#"{"type":"hello","data":{"deviceId":"d","serverTime":"2026-12-22T10:00:00Z","eventSeq":1}}"#.utf8),
                                contentContext: hello, completion: .idempotent)
                receive(connection)
            }
            await withCheckedContinuation { ready in
                listener.stateUpdateHandler = { if case .ready = $0 { ready.resume() } }
                listener.start(queue: queue)
            }
            return URL(string: "http://127.0.0.1:\(listener.port!.rawValue)")!
        }

        func stop() { listener.cancel() }

        private func receive(_ connection: NWConnection) {
            connection.receiveMessage { [self] data, _, _, error in
                guard error == nil, let data else { return }
                struct Status: Decodable { var type: String; var data: ComputerCapabilities }
                if let s = try? AcornJSON.decoder.decode(Status.self, from: data), s.type == "computer.status" { found.yield(s.data) }
                receive(connection)
            }
        }
    }

    private func caps(_ name: String, enabled: Bool = true) -> ComputerCapabilities { ComputerCapabilities(enabled: enabled, displayName: name) }

    @Test(.timeLimit(.minutes(1)))
    func aChoiceMadeOfflineArrivesAndEachChangeGoesOutOnce() async throws {
        let server = try StatusServer()
        defer { server.stop() }
        let account = ServerAccount(serverURL: await server.start(), token: "t", deviceId: "d", serverName: "Test")
        let store = AcornStore(account: account, transport: FixtureTransport())
        defer { store.stop() }
        var arrived = server.statuses.makeAsyncIterator()

        store.setComputerCapabilities(caps("Mac", enabled: false))
        store.setComputerCapabilities(caps("Mac"))
        store.start()
        #expect(await arrived.next() == caps("Mac"))

        store.setComputerCapabilities(caps("Mac"))
        store.setComputerCapabilities(caps("Mac", enabled: false))
        store.setComputerCapabilities(caps("Mac"))
        #expect(await arrived.next() == caps("Mac", enabled: false))
        #expect(await arrived.next() == caps("Mac"))
    }
}
