import CryptoKit
import Foundation
import Testing
@testable import AcornKit

@Suite("Addresses of a server")
struct ServerRouteTests {
    /// Who answers at an address.
    enum Machine: Sendable {
        case mine, older, provesNothing, stranger, signedOut, away, starting
        /// Sends the question on to the real server.
        case redirects(to: URL)
        case slow(Duration)
        /// Answers when the stream ends.
        case held(AsyncStream<Void>)
    }

    /// A network of machines. It notes who was given the token.
    final class Net: HTTPTransport, @unchecked Sendable {
        private let lock = NSLock()
        private var machines: [URL: Machine]
        private var asked: [URL] = []
        private var gotToken: [URL] = []
        var questions: [URL] { lock.withLock { asked } }
        var told: Set<URL> { lock.withLock { Set(gotToken) } }

        init(_ m: [URL: Machine]) { machines = m }
        func set(_ m: [URL: Machine]) { lock.withLock { machines = m } }

        func send(_ r: URLRequest) async throws -> (Data, HTTPURLResponse) {
            var c = URLComponents(url: r.url!, resolvingAgainstBaseURL: false)!
            let path = c.path
            c.path = ""; c.query = nil
            let at = c.url!
            let machine = lock.withLock {
                if path == "/api/prove" { asked.append(at) }
                if r.value(forHTTPHeaderField: "Authorization") != nil || String(decoding: r.httpBody ?? Data(), as: UTF8.self).contains("acd_") { gotToken.append(at) }
                return machines[at] ?? .away
            }
            func answer(_ status: Int, _ body: String, from: URL? = nil) -> (Data, HTTPURLResponse) {
                (Data(body.utf8), HTTPURLResponse(url: from ?? r.url!, statusCode: status, httpVersion: nil, headerFields: nil)!)
            }
            let right = path == "/api/prove" ? #"{"proof":"\#(Self.proof(r))"}"# : #"{"text":"mine"}"#
            switch machine {
            case .mine: return answer(200, right)
            case .older:
                let unknown = #"{"error":{"code":"not_found","message":"There is no such API endpoint.","hint":"Update the app or the server so both speak the same protocol."}}"#
                return path == "/api/prove" ? answer(404, unknown) : answer(200, #"{"text":"unproven"}"#)
            case .provesNothing: return path == "/api/prove" ? answer(404, "{}") : answer(200, #"{"text":"unproven"}"#)
            case .stranger: return answer(200, #"{"proof":"AAAA","text":"stranger"}"#)
            case .signedOut: return answer(401, #"{"error":{"code":"unauthorized","message":"No."}}"#)
            case .starting: return answer(503, "")
            case .away: throw URLError(.cannotConnectToHost)
            case .redirects(let to): return answer(200, right, from: to.appendingPathComponent(path))
            case .slow(let d):
                try await Task.sleep(for: d)
                return answer(200, right)
            case .held(let until):
                for await _ in until {}
                return answer(200, right)
            }
        }

        private static func proof(_ r: URLRequest) -> String {
            guard let o = try? JSONSerialization.jsonObject(with: r.httpBody ?? Data()) as? [String: String], o["deviceId"] == "dev", let nonce = o["nonce"] else { return "" }
            let key = SHA256.hash(data: Data("acd_test".utf8)).map { String(format: "%02x", $0) }.joined()
            return Data(HMAC<SHA256>.authenticationCode(for: Data("acorn-server-proof-v1\n\(nonce)".utf8), using: SymmetricKey(data: Data(key.utf8)))).base64EncodedString()
        }
    }

    static let home = URL(string: "http://192.168.1.20:7777")!, tail = URL(string: "http://100.101.2.3:7777")!, web = URL(string: "https://acorn.example.com")!
    let home = Self.home, tail = Self.tail, web = Self.web

    /// Where the first address answers or refuses at once, a long head start keeps the clock out of the test.
    func client(_ net: Net, _ a: ServerAddresses? = ServerAddresses(told: [Self.tail, Self.web], proves: true), headStart: Duration = .seconds(60)) -> APIClient {
        var account = ServerAccount(serverURL: home, token: "acd_test", deviceId: "dev", serverName: "Oak")
        account.addresses = a
        let api = APIClient(account: account, transport: net)
        api.route?.headStart = headStart
        return api
    }
    func ask(_ api: APIClient) async throws -> String {
        struct T: Codable { var text: String }
        let t: T = try await api.request(.get, "/api/x")
        return t.text
    }

    /// The same numbers as in server/internal/api/requests_test.go.
    @Test func bothSidesMakeTheSameProof() {
        let right = "Hb8PHT1ZSHXQE/9pTxNq7Zl4y5f5MRb6oawUqH7CeS4="
        #expect(ServerRoute.isProof(right, token: "acd_test", nonce: "AAAA"))
        #expect(!ServerRoute.isProof(right, token: "acd_test", nonce: "AAAB"))
        #expect(!ServerRoute.isProof(right, token: "acd_tesu", nonce: "AAAA"))
        #expect(!ServerRoute.isProof("", token: "acd_test", nonce: "AAAA"))
    }

    @Test func theTokenNeverGoesToAStranger() async throws {
        for stranger in [Machine.stranger, .older, .provesNothing, .signedOut, .starting, .redirects(to: web)] {
            let net = Net([home: stranger, web: .mine])
            let api = client(net)
            #expect(try await ask(api) == "mine")
            #expect(net.told == [web])
            #expect(api.route?.current == web)
        }
        // Nobody else is there: then nobody gets it.
        for stranger in [Machine.stranger, .provesNothing, .redirects(to: web)] {
            let net = Net([home: stranger])
            await #expect(throws: ServerRoute.stranger) { try await ask(client(net)) }
            #expect(net.told.isEmpty)
        }
    }

    @Test func theFirstAnswerWinsAndIsKept() async throws {
        let net = Net([home: .slow(.seconds(20)), tail: .slow(.milliseconds(200)), web: .mine])
        let api = client(net, headStart: .milliseconds(60))
        async let a = ask(api), b = ask(api), c = ask(api)
        #expect(try await [a, b, c] == ["mine", "mine", "mine"])
        // One search for all three, and none for the next request.
        _ = try await ask(api)
        #expect(net.questions.sorted { $0.absoluteString < $1.absoluteString } == [tail, home, web])
        #expect(net.told == [web])
    }

    @Test func theLastGoodOneIsAloneAtFirst() async throws {
        let net = Net([home: .mine, tail: .mine, web: .mine])
        _ = try await ask(client(net))
        #expect(net.questions == [home])
    }

    @Test func anotherNetworkNeedsANewProof() async throws {
        let net = Net([home: .mine, web: .mine])
        let api = client(net)
        _ = try await ask(api)
        // In another network somebody else has the address of home.
        net.set([home: .stranger, web: .mine])
        api.route?.forget()
        #expect(try await ask(api) == "mine")
        #expect(api.route?.current == web && net.questions.first == home)
        #expect(net.told == [home, web])
        // No answer any more: the request fails, the next one finds the way.
        net.set([home: .mine])
        await #expect(throws: AcornError.self) { try await ask(api) }
        #expect(try await ask(api) == "mine")
        #expect(api.route?.current == home)
    }

    /// The user takes an address away while the app is still looking there.
    @Test func aRemovedAddressIsNotFoundAnyMore() async throws {
        let (gate, open) = AsyncStream<Void>.makeStream()
        let net = Net([home: .held(gate), tail: .mine])
        let api = client(net)
        async let answer = ask(api)
        try await until("the search") { net.questions.contains(home) }
        api.route?.update(ServerAddresses(told: [tail], removed: [home], proves: true))
        open.finish()
        #expect(try await answer == "mine")
        #expect(net.told == [tail])
    }

    /// Pairing went to this address, so the token may go there before the first proof.
    @Test func beforeTheFirstProofThePairedAddressIsUsed() async throws {
        let net = Net([home: .provesNothing])
        #expect(try await ask(client(net, nil)) == "unproven")
        #expect(net.questions.isEmpty)
    }

    /// It has proven itself before, so it still gets no token.
    @Test func aServerThatCannotProveItselfSaysWhatToDo() async {
        let net = Net([home: .older])
        await #expect(throws: AcornError.olderServer) { try await ask(client(net)) }
        #expect(net.told.isEmpty)
    }

    @Test func signedOutIsTold() async {
        do { _ = try await ask(client(Net([home: .signedOut]))); Issue.record("no error") } catch { #expect((error as? AcornError)?.isUnauthorized == true) }
        do { _ = try await ask(client(Net([:]))); Issue.record("no error") } catch { #expect((error as? AcornError)?.isConnectivity == true) }
    }

    @Test func requestsMoveWithTheirPathAndQuery() throws {
        let r = URLRequest(url: URL(string: "http://a:7777/api/x%20y?q=1%2B2")!)
        #expect(try APIClient.moved(r, from: URL(string: "http://a:7777")!, to: URL(string: "https://b.example/acorn/")!).url?.absoluteString == "https://b.example/acorn/api/x%20y?q=1%2B2")
        // It carries the token, so it goes to nobody else.
        #expect(throws: AcornError.self) { try APIClient.moved(r, from: URL(string: "http://c:7777")!, to: web) }
    }

    @Test func anOlderAppAndANewOneReadTheSameSignIn() throws {
        var a = ServerAccount(serverURL: home, token: "t", deviceId: "d", serverName: "Oak", addedAt: Date(timeIntervalSince1970: 1_798_000_000))
        let before = try AcornJSON.encoder.encode(a)
        #expect(!String(decoding: before, as: UTF8.self).contains("addresses"))
        let id = a.id
        a.addresses = ServerAddresses(told: [web], removed: [home], proves: true)
        let again = try AcornJSON.decoder.decode(ServerAccount.self, from: AcornJSON.encoder.encode(a))
        #expect(again == a && again.id == id && again.allAddresses == [web])
        #expect(try AcornJSON.decoder.decode(ServerAccount.self, from: before).allAddresses == [home])
        #expect(ServerAddresses(removed: [home]).all(with: home) == [home])
    }
}
