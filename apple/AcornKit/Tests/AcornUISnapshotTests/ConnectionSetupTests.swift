import AcornFixtures
import AuthenticationServices
import Foundation
import Testing
@testable import AcornKit
@testable import AcornUI

@Suite("Adding and changing a connection")
struct ConnectionSetupTests {
    /// Answers like the server, with the states its checks find one after the other.
    nonisolated final class Server: HTTPTransport, @unchecked Sendable {
        private let lock = NSLock()
        private var asked: [String] = []
        private var states: [String]
        private let refuses: Bool
        init(finds states: [String] = [], refuses: Bool = false) {
            self.states = states
            self.refuses = refuses
        }
        var calls: [String] { lock.withLock { asked } }

        func send(_ r: URLRequest) async throws -> (Data, HTTPURLResponse) {
            let call = "\(r.httpMethod ?? "GET") \(r.url!.path)"
            let state = lock.withLock {
                asked.append(call)
                return call.hasSuffix("/test") && !states.isEmpty ? states.removeFirst() : "unknown"
            }
            func answer(_ body: String, _ status: Int) -> (Data, HTTPURLResponse) {
                (Data(body.utf8), HTTPURLResponse(url: r.url!, statusCode: status, httpVersion: nil, headerFields: nil)!)
            }
            if refuses { return answer(#"{"error":{"code":"invalid","message":"a connection needs a name"}}"#, 400) }
            return answer(#"{"id":"c1","name":"Example","transport":"http","url":"https://mcp.example.com/mcp","status":"\#(state)","auth":"none","tools":[],"botIds":null}"#, 200)
        }
    }

    private func store(_ server: Server) -> AcornStore { AcornStore(account: Fixtures.account, transport: server) }

    private func connection(headers: [NameValue]) throws -> Connection {
        let list = String(decoding: try AcornJSON.encoder.encode(headers), as: UTF8.self)
        return try AcornJSON.decoder.decode(Connection.self, from: Data(#"{"id":"c1","name":"Example","transport":"http","url":"https://mcp.example.com/mcp","headers":\#(list),"status":"ok","botIds":["b1"]}"#.utf8))
    }

    @Test func aHeaderGoesAndTheOthersStay() throws {
        let c = try connection(headers: [NameValue(name: "A", value: "1"), NameValue(name: "B", secretRef: "KEY")])
        let setup = ConnectionSetup(.edit(c), store: store(Server()))
        #expect(setup.input.headers == c.input.headers && setup.input.botIds == ["b1"])
        setup.headers.removeFirst()
        #expect(setup.input.headers == [NameValue(name: "B", secretRef: "KEY")])
        setup.headers = []
        #expect(setup.input.headers == [])
    }

    @Test func aValueBecomesASecret() throws {
        let setup = ConnectionSetup(.edit(try connection(headers: [NameValue(name: "A", value: "1")])), store: store(Server()))
        setup.headers[0].secret = "KEY"
        #expect(setup.input.headers == [NameValue(name: "A", secretRef: "KEY")])
        setup.headers[0].secret = nil
        #expect(setup.input.headers == [NameValue(name: "A", value: "1")])
    }

    @Test func aHeaderWithoutAValueIsNotAnEmptyValue() throws {
        let setup = ConnectionSetup(.edit(try connection(headers: [NameValue(name: "EMPTY", value: "")])), store: store(Server()))
        setup.headers.append(.init())
        setup.headers[1].name = "NEW"
        #expect(setup.input.headers == [NameValue(name: "EMPTY", value: ""), NameValue(name: "NEW")])
    }

    @Test func aSecondSaveChangesTheSameConnection() async {
        let server = Server(finds: ["error", "ok"])
        let setup = ConnectionSetup(.own(pasted: "https://mcp.example.com/mcp"), store: store(server))
        #expect(setup.isValid)
        await setup.save { _ in Issue.record("nobody asked for a sign-in") }
        #expect(setup.phase == .failed(nil) && setup.createdId == "c1")
        setup.changeSettings()
        #expect(setup.phase == .form(nil))
        await setup.save { _ in }
        #expect(setup.phase == .connected)
        #expect(server.calls == ["POST /api/connections", "POST /api/connections/c1/test", "PATCH /api/connections/c1", "POST /api/connections/c1/test"])
    }

    @Test func aRefusedConnectionStaysInTheForm() async {
        let setup = ConnectionSetup(.own(pasted: "npx -y some-server"), store: store(Server(refuses: true)))
        await setup.save { _ in }
        guard case .form(let error?) = setup.phase else { Issue.record("\(setup.phase)"); return }
        #expect(error.message == "a connection needs a name" && setup.createdId == nil)
    }

    @Test func theFormStillSaysWhyTheSignInFailed() async {
        let setup = ConnectionSetup(.own(pasted: "https://mcp.example.com/mcp"), store: store(Server(finds: ["needs_auth"])))
        await setup.save { _ in throw AcornError(code: "sign_in", message: "The page did not open.") }
        setup.changeSettings()
        guard case .form(let error?) = setup.phase else { Issue.record("\(setup.phase)"); return }
        #expect(error.message == "The page did not open.")
    }

    @Test func aClosedBrowserOffersTheSignInAgain() async {
        let server = Server(finds: ["needs_auth", "needs_auth", "ok"])
        let store = store(server)
        let setup = ConnectionSetup(.own(pasted: "https://mcp.example.com/mcp"), store: store)
        await setup.save { _ in throw ASWebAuthenticationSessionError(.canceledLogin) }
        #expect(setup.phase == .failed(nil) && setup.saved?.status == .needsAuth)
        await setup.retry { id in try await store.testConnection(id) }
        #expect(setup.phase == .connected)
    }

    @Test func onlyACompleteAddressCanBeSaved() {
        let setup = ConnectionSetup(.own(), store: store(Server()))
        #expect(!setup.isValid)
        for bad in ["example.com", "ftp://example.com", "https://"] {
            setup.url = bad
            #expect(!setup.isValid, "\(bad)")
        }
        setup.url = " https://example.com/mcp "
        #expect(setup.isValid && setup.input.url == "https://example.com/mcp")
        setup.transport = .stdio
        #expect(!setup.isValid)
        setup.command = "npx"
        setup.args = #"-y "a b""#
        #expect(setup.isValid && setup.input.url == nil && setup.input.args == ["-y", "a b"])
    }
}
