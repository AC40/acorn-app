import Foundation
import Testing
@testable import AcornKit

/// Answers like the relay or TelemetryDeck and keeps what was sent.
private actor Sent: HTTPTransport {
    var requests: [URLRequest] = []
    var status: Int
    let body: String
    let error: URLError?
    init(status: Int, body: String = "", error: URLError? = nil) { self.status = status; self.body = body; self.error = error }
    func answer(_ s: Int) { status = s }
    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        requests.append(request)
        if let error { throw error }
        return (Data(body.utf8), HTTPURLResponse(url: request.url!, statusCode: status, httpVersion: nil, headerFields: nil)!)
    }
}

@Suite("Feedback")
struct FeedbackTests {
    let report = FeedbackReport(kind: .problem, text: "It broke.", app: .init(version: "0.2.0 (512)", system: "macOS 26.1", device: "Mac", server: "0.2.0"), picture: Data([0xFF, 0xD8, 0xFF, 0xE0]))

    @Test func sendsOnlyWhatTheSheetShows() async throws {
        let net = Sent(status: 201)
        try await FeedbackSender(url: URL(string: "https://relay.test")!, transport: net).send(report)
        let requests = await net.requests
        let request = try #require(requests.first)
        let object = try JSONSerialization.jsonObject(with: request.httpBody!)
        let json = try #require(object as? [String: Any])
        #expect(Set(json.keys) == ["kind", "text", "app", "picture"])
        #expect(json["kind"] as? String == "problem")
        // What the relay knows a JPEG by.
        #expect((json["picture"] as? String)?.hasPrefix("/9j/") == true)
        #expect(json["app"] as? [String: String] == ["version": "0.2.0 (512)", "system": "macOS 26.1", "device": "Mac", "server": "0.2.0"])
        #expect(request.value(forHTTPHeaderField: "Authorization") == nil)
        #expect(report.app.line == "Acorn 0.2.0 (512), macOS 26.1, Mac, server 0.2.0")
    }

    @Test func aFailureSaysWhy() async {
        func problem(_ net: Sent) async -> AcornError? {
            do { try await FeedbackSender(url: URL(string: "https://relay.test")!, transport: net).send(report); return nil } catch { return error as? AcornError }
        }
        #expect(await problem(Sent(status: 429, body: #"{"error":{"message":"Try again in a minute."}}"#))?.message == "Try again in a minute.")
        #expect(await problem(Sent(status: 500, body: "<html>"))?.message == "The feedback could not be sent.")
        #expect(await problem(Sent(status: 201, error: URLError(.notConnectedToInternet)))?.message == "You're offline.")
        // The usual words speak of the user's own server.
        #expect(await problem(Sent(status: 201, error: URLError(.cannotFindHost)))?.message == "The feedback could not be sent.")
    }
}

@MainActor
@Suite("Usage numbers")
struct UsageNumbersTests {
    final class Clock: @unchecked Sendable { var now = Date(timeIntervalSince1970: 1_798_100_000) }
    let clock = Clock()
    let defaults: UserDefaults
    let project = UsageNumbers.Project(app: "AAAA-1", namespace: "test.space")!

    init() {
        let name = "usage-\(UUID().uuidString)"
        defaults = UserDefaults(suiteName: name)!
        defaults.removePersistentDomain(forName: name)
    }

    private func numbers(_ net: Sent, project: UsageNumbers.Project?) -> UsageNumbers {
        UsageNumbers(project: project, transport: net, defaults: defaults, now: { [clock] in clock.now })
    }

    @Test func nothingIsSentWithoutAYes() async {
        let net = Sent(status: 200)
        let n = numbers(net, project: project)
        #expect(n.asks)
        await n.count("opened")
        n.share(false)
        await n.count("opened")
        #expect(!n.asks)
        #expect(await net.requests.isEmpty)
        #expect(defaults.string(forKey: UsageNumbers.idKey) == nil)
    }

    @Test func aBuildWithoutAProjectNeverAsks() async {
        #expect(UsageNumbers.Project(app: "", namespace: "x") == nil)
        let net = Sent(status: 200)
        let n = numbers(net, project: nil)
        n.share(true)
        await n.count("opened")
        #expect(!n.asks && !n.isAvailable)
        #expect(await net.requests.isEmpty)
    }

    @Test func eachNumberGoesOutOnceADay() async throws {
        let net = Sent(status: 200)
        let n = numbers(net, project: project)
        n.share(true)
        await n.count("opened")
        await n.count("opened")
        await n.count("used", feature: "voice")
        await n.count("used", feature: "voice")
        #expect(await net.requests.count == 2)
        clock.now += 86_400
        await n.count("opened")
        let all = await net.requests
        #expect(all.count == 3)
        #expect(all[0].url?.absoluteString == "https://nom.telemetrydeck.com/v3/test.space/")
        let events = try all.flatMap { try JSONDecoder().decode([[String: String]].self, from: $0.httpBody!) }
        #expect(events.map { $0["type"] } == ["Acorn.opened", "Acorn.used", "Acorn.opened"])
        #expect(Set(events.map { $0["clientUser"] }).count == 1)
        // docs/PRIVACY.md lists these. A new field goes there first.
        #expect(Set(events[1].keys) == ["appID", "clientUser", "sessionID", "receivedAt", "type", "isTestMode", "Acorn.feature",
                                        "TelemetryDeck.AppInfo.version", "TelemetryDeck.AppInfo.buildNumber", "TelemetryDeck.Device.operatingSystem",
                                        "TelemetryDeck.Device.platform", "TelemetryDeck.Device.systemMajorMinorVersion"])
    }

    @Test func aFailedNumberIsTriedAgain() async {
        let net = Sent(status: 503)
        let n = numbers(net, project: project)
        n.share(true)
        await n.count("opened")
        await net.answer(200)
        await n.count("opened")
        await n.count("opened")
        #expect(await net.requests.count == 2)
    }

    @Test func aNoForgetsTheDevice() async {
        let net = Sent(status: 200)
        let n = numbers(net, project: project)
        n.share(true)
        await n.count("opened")
        let first = defaults.string(forKey: UsageNumbers.idKey)
        n.share(false)
        #expect(defaults.string(forKey: UsageNumbers.idKey) == nil)
        n.share(true)
        await n.count("opened")
        #expect(first != nil && defaults.string(forKey: UsageNumbers.idKey) != first)
    }
}
