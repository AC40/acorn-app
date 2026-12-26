import Foundation
import Network
import Testing
@testable import AcornKit
import AcornFixtures

/// The live connection, against a WebSocket server in this process.
@Suite("Event stream", .timeLimit(.minutes(1)))
@MainActor
struct EventStreamTests {
    nonisolated final class SocketServer: Sendable {
        private let listener: NWListener
        /// Yields for every ping that came in.
        let pings: AsyncStream<Void>

        /// Says these texts to everyone who connects.
        init(says: [String], answersPings: Bool) throws {
            let (pings, pinged) = AsyncStream<Void>.makeStream()
            self.pings = pings
            let ws = NWProtocolWebSocket.Options()
            ws.autoReplyPing = false
            let p = NWParameters.tcp
            p.defaultProtocolStack.applicationProtocols.insert(ws, at: 0)
            p.requiredLocalEndpoint = .hostPort(host: "127.0.0.1", port: .any)
            listener = try NWListener(using: p)
            listener.newConnectionHandler = { c in
                c.start(queue: .global())
                for text in says {
                    let context = NWConnection.ContentContext(identifier: "text", metadata: [NWProtocolWebSocket.Metadata(opcode: .text)])
                    c.send(content: Data(text.utf8), contentContext: context, completion: .idempotent)
                }
                Self.read(c, answersPings: answersPings, pinged: pinged)
            }
        }

        private static func read(_ c: NWConnection, answersPings: Bool, pinged: AsyncStream<Void>.Continuation) {
            c.receiveMessage { data, context, _, error in
                guard error == nil else { return }
                if let got = context?.protocolMetadata(definition: NWProtocolWebSocket.definition) as? NWProtocolWebSocket.Metadata, got.opcode == .ping {
                    if answersPings {
                        let pong = NWConnection.ContentContext(identifier: "pong", metadata: [NWProtocolWebSocket.Metadata(opcode: .pong)])
                        c.send(content: data, contentContext: pong, completion: .idempotent)
                    }
                    pinged.yield()
                }
                read(c, answersPings: answersPings, pinged: pinged)
            }
        }

        func start() async -> UInt16 {
            await withCheckedContinuation { cont in
                listener.stateUpdateHandler = { [listener] state in
                    if case .ready = state { cont.resume(returning: listener.port!.rawValue) }
                }
                listener.start(queue: .global())
            }
        }

        func stop() { listener.cancel() }
    }

    static let hello = #"{"type":"hello","data":{"deviceId":"d1","eventSeq":1}}"#

    private func stream(to server: SocketServer) async -> EventStream {
        let url = URL(string: "http://127.0.0.1:\(await server.start())")!
        return EventStream(api: APIClient(baseURL: url, token: "t"), pingEvery: .milliseconds(50), pongWithin: .milliseconds(300))
    }

    @Test func aConnectionThatDoesNotAnswerIsGivenUp() async throws {
        let server = try SocketServer(says: [Self.hello], answersPings: false)
        defer { server.stop() }
        let stream = await stream(to: server)
        defer { stream.stop() }
        let (states, continuation) = AsyncStream<StreamState>.makeStream()
        stream.onStateChange = { continuation.yield($0) }
        stream.start()
        var wasConnected = false
        for await state in states {
            if state == .connected { wasConnected = true }
            guard case .waiting(_, _, let error) = state else { continue }
            #expect(wasConnected && error?.code == "network_timeout")
            break
        }
    }

    @Test func aQuietConnectionThatAnswersStays() async throws {
        let server = try SocketServer(says: [Self.hello], answersPings: true)
        defer { server.stop() }
        let stream = await stream(to: server)
        defer { stream.stop() }
        var gaveUp = false
        stream.onStateChange = { if case .waiting = $0 { gaveUp = true } }
        stream.start()
        // A ping goes out after the check before it is over: two have passed.
        var pings = server.pings.makeAsyncIterator()
        for _ in 0..<3 { await pings.next() }
        #expect(stream.state == .connected && !gaveUp)
    }

    @Test func anEventThatCannotBeReadAsksForTheListsOnce() async throws {
        let bad = #"{"type":"bot.updated","data":{"id":4},"seq":2}"#, last = #"{"type":"bot.deleted","data":{"id":"b9"},"seq":3}"#
        let server = try SocketServer(says: [Self.hello, bad, bad, last], answersPings: true)
        defer { server.stop() }
        let stream = await stream(to: server)
        defer { stream.stop() }
        let (events, continuation) = AsyncStream<ServerEvent>.makeStream()
        stream.onEvent = { continuation.yield($0.event) }
        stream.start()
        var resyncs = 0
        for await event in events {
            if case .resync = event { resyncs += 1 }
            if case .botDeleted = event { break }
        }
        #expect(resyncs == 1)
    }

    /// Offline is offline until it is connected again: a new try, or "Reconnect", does not end it.
    @Test func itStaysOfflineWhileItTriesAgain() async throws {
        // Port 1 refuses each connection at once.
        let stream = EventStream(api: APIClient(baseURL: try #require(URL(string: "http://127.0.0.1:1"))))
        let (states, continuation) = AsyncStream.makeStream(of: StreamState.self)
        stream.onStateChange = { continuation.yield($0) }
        stream.start()
        var seen: [StreamState] = []
        for await state in states {
            seen.append(state)
            if case .waiting(_, 4, let error) = state {
                #expect(error != nil)
                break
            }
            stream.reconnectNow()
        }
        stream.stop()
        let offline = seen.map(\.isOffline)
        #expect(offline.firstIndex(of: true) == 3 && offline.dropFirst(3).allSatisfy { $0 }, "\(seen)")
    }
}
