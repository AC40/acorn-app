import Foundation
import Testing
@testable import AcornKit

@Suite("What a device may do")
@MainActor
struct DeviceRightsTests {
    /// Answers with one text and keeps what was asked.
    private nonisolated final class Answers: HTTPTransport, @unchecked Sendable {
        let body: String, status: Int
        nonisolated(unsafe) var requests: [URLRequest] = []
        init(_ body: String, status: Int = 200) { self.body = body; self.status = status }
        func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
            requests.append(request)
            return (Data(body.utf8), HTTPURLResponse(url: request.url!, statusCode: status, httpVersion: nil, headerFields: nil)!)
        }
    }

    private func store(_ t: any HTTPTransport = Answers("[]")) -> AcornStore {
        let id = UUID().uuidString
        return AcornStore(account: ServerAccount(serverURL: URL(string: "http://\(id).test")!, token: "t", deviceId: "d", serverName: "s"), transport: t)
    }

    private func hello(_ rights: String) throws -> ServerEvent {
        .hello(try AcornJSON.decoder.decode(HelloEvent.self, from: Data(#"{"deviceId":"d","eventSeq":1,"rights":"\#(rights)"}"#.utf8)))
    }

    @Test func untilTheServerSaysItNothingIsLimited() {
        let s = store()
        #expect(s.deviceRights == nil && s.maySetUp && s.mayApprove && Feature.allCases.allSatisfy(s.has))
    }

    @Test func theServerSaysItAndTheDeviceKeepsIt() throws {
        let s = store()
        defer { UserDefaults.standard.removeObject(forKey: AcornStore.rightsKey(s.account.id)) }
        s.apply(try hello("approve"))
        #expect(!s.maySetUp && s.mayApprove)
        #expect(s.has(.tasks) && s.has(.pages) && !s.has(.routines) && !s.has(.meetings))
        // The next start knows it before the server answers.
        #expect(AcornStore(account: s.account).deviceRights == .approve)
        s.apply(try hello("chat"))
        #expect(!s.mayApprove)
        // A newer server's right is the smallest one, not the largest.
        s.apply(try hello("something new"))
        #expect(s.deviceRights == .chat)
        s.apply(try hello("all"))
        #expect(s.maySetUp && s.has(.routines))
    }

    @Test func whoAnswersWhat() throws {
        func ask(_ kind: String) throws -> ApprovalRequest {
            try AcornJSON.decoder.decode(ApprovalRequest.self, from: Data(#"{"id":"a","botId":"b","threadId":"t","kind":"\#(kind)","title":"x","state":"pending","createdAt":"2026-07-01T10:00:00Z"}"#.utf8))
        }
        let s = store(), question = try ask("question"), command = try ask("execute"), secret = try ask("secret_request"), site = try ask("site")
        #expect(question.isQuestion && secret.isSecretRequest)
        for (rights, may) in [(DeviceRights.all, [true, true, true, true]), (.approve, [true, true, false, false]), (.chat, [true, false, false, false])] {
            s.deviceRights = rights
            #expect([question, command, secret, site].map(s.mayAnswer) == may, "\(rights)")
        }
    }

    /// Server 0.3.0 does not know rights: each of its codes is for everything.
    @Test func aLimitedCodeIsNeverAFullOne() async throws {
        let code = #"{"code":"123456","expiresAt":"2026-07-01T10:00:00Z""#
        let old = Answers(code + "}")
        await #expect(throws: AcornError.olderServer) { try await store(old).api.createPairingCode(rights: .chat) }
        #expect(try await store(old).api.createPairingCode(rights: .all).code == "123456")
        let new = Answers(code + #","rights":"chat"}"#)
        #expect(try await store(new).api.createPairingCode(rights: .chat).rights == .chat)
        let sent = try #require(new.requests.first?.httpBody.flatMap { try JSONSerialization.jsonObject(with: $0) as? [String: String] })
        #expect(sent == ["rights": "chat"])
    }

    /// Lists it may not see are no fault to show.
    @Test func whatItMayNotSeeIsQuiet() async {
        let s = store(Answers(#"{"error":{"code":"device_limited","message":"This device may not do that."}}"#, status: 403))
        await s.loadRules()
        #expect(s.lastError == nil)
    }

    @Test func idle() throws {
        func device(_ seen: String, online: Bool = false) throws -> Device {
            try AcornJSON.decoder.decode(Device.self, from: Data(#"{"id":"x","name":"x","platform":"ios","createdAt":"2026-01-01T00:00:00Z","lastSeenAt":"\#(seen)","online":\#(online)}"#.utf8))
        }
        let now = RFC3339.parse("2026-07-01T00:00:00Z")!
        let old = try device("2026-05-20T00:00:00Z")
        #expect(old.isIdle(days: 30, now: now) && !old.isIdle(days: 90, now: now) && !old.isIdle(days: 0, now: now))
        #expect(try !device("2026-05-20T00:00:00Z", online: true).isIdle(days: 30, now: now))
        #expect(old.rights == nil)
    }
}
