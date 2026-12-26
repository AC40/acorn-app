import AcornFixtures
import CryptoKit
import Foundation
import Testing
@testable import AcornKit
@testable import AcornUI

/// What stays of a server, or of its tasks, that the app no longer has.
@Suite("Forgotten servers and tasks", .timeLimit(.minutes(1)))
struct ForgottenServerTests {
    /// The made-up server. It answers for the bots when it is told to, and it pairs and proves itself.
    nonisolated final class Server: HTTPTransport, @unchecked Sendable {
        private let holds: Bool
        private let asked = AsyncStream<Void>.makeStream(), open = AsyncStream<Void>.makeStream()
        init(holdsBots: Bool = false) { holds = holdsBots }
        func wasAsked() async { for await _ in asked.stream { break } }
        func letGo() { open.continuation.finish() }

        func send(_ r: URLRequest) async throws -> (Data, HTTPURLResponse) {
            func answer(_ json: String) -> (Data, HTTPURLResponse) {
                (Data(json.utf8), HTTPURLResponse(url: r.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!)
            }
            switch r.url!.path {
            case "/api/bots" where holds:
                let bots = try await FixtureTransport().send(r)
                asked.continuation.yield()
                // On its way already: ending the request does not call it back.
                await Task.detached { [open] in for await _ in open.stream {} }.value
                return bots
            case "/api/pair":
                return answer(#"{"token":"new","device":{"id":"dev_new","name":"Mac","platform":"macos","createdAt":"2026-12-22T10:00:00Z"},"server":\#(String(decoding: try Fixtures.data("info"), as: UTF8.self))}"#)
            case "/api/prove":
                let question = try JSONDecoder().decode([String: String].self, from: r.httpBody ?? Data())
                let key = SHA256.hash(data: Data("new".utf8)).map { String(format: "%02x", $0) }.joined()
                let proof = HMAC<SHA256>.authenticationCode(for: Data("acorn-server-proof-v1\n\(question["nonce"] ?? "")".utf8), using: SymmetricKey(data: Data(key.utf8)))
                return answer(#"{"proof":"\#(Data(proof).base64EncodedString())"}"#)
            default: return try await FixtureTransport().send(r)
            }
        }
    }

    private func account(_ addresses: ServerAddresses? = nil) -> ServerAccount {
        var a = ServerAccount(serverURL: URL(string: "http://\(UUID().uuidString.lowercased()).example:7777")!, token: "old", deviceId: "dev_old", serverName: "box")
        a.addresses = addresses
        return a
    }

    @Test func nothingOfItComesBackToTheDisk() async throws {
        let server = Server(holdsBots: true), account = account()
        let app = AppModel(credentials: InMemoryCredentialStore([account]), transport: server)
        let store = try #require(app.store)
        await server.wasAsked()
        try app.signOut(account)
        server.letGo()
        try await until("the lists were read") { !store.isRefreshing }
        let files = [SnapshotCache.url(for: account), SnapshotCache.threadsDirectory(for: account), SnapshotCache.outboxDirectory(for: account)?.deletingLastPathComponent()]
        for file in files { #expect(!FileManager.default.fileExists(atPath: try #require(file).path)) }
    }

    @Test func theAddressesOfTheUserFollowANewSignIn() async throws {
        let mine = URL(string: "https://acorn.example.com")!, gone = URL(string: "http://10.0.0.9:7777")!
        let old = account(ServerAddresses(told: [gone], added: [mine], removed: [gone], proves: true))
        let app = AppModel(credentials: InMemoryCredentialStore([old]), transport: Server())
        _ = try await app.pair(server: old.serverURL, code: "1234")
        let new = try #require(app.store?.account)
        defer { try? app.signOut(new) }
        #expect(new.token == "new" && new.allAddresses == [old.serverURL, mine])
        #expect(new.addresses?.removed == [gone])
    }

    @Test func aMarkerSaysDeletedOnlyWhenTheServerSaidSo() async throws {
        struct Tasks: HTTPTransport {
            var isAway: Bool
            func send(_ r: URLRequest) async throws -> (Data, HTTPURLResponse) {
                if isAway { throw URLError(.notConnectedToInternet) }
                return (Data("[]".utf8), HTTPURLResponse(url: r.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!)
            }
        }
        let data = try AcornJSON.decoder.decode(TaskResultsData.self, from: Data(#"{"batchId":"b","taskIds":["t"],"done":1}"#.utf8))
        #expect(await MissingTasks.look(for: data, in: AcornStore(account: Fixtures.account, transport: Tasks(isAway: false))) == .deleted)
        #expect(await MissingTasks.look(for: data, in: AcornStore(account: Fixtures.account, transport: Tasks(isAway: true))) == .failed(.network(URLError(.notConnectedToInternet))))
        // Deleted before the eyes of the user: nobody has to be asked.
        let store = AcornStore(account: Fixtures.account, transport: Tasks(isAway: true))
        store.apply(.taskDeleted(id: "t"))
        #expect(await MissingTasks.look(for: data, in: store) == .deleted)
    }
}
