import AcornFixtures
import Foundation
import Testing
@testable import AcornKit

@Suite("Feedback")
struct FeedbackTests {
    let relay = URL(string: "https://relay.test/feedback")!
    let report = FeedbackReport(kind: .problem, text: "It broke.", app: .init(version: "0.2.0 (512)", system: "macOS 26.1", device: "Mac", server: "0.2.0"), picture: Data([0xFF, 0xD8, 0xFF, 0xE0]), diagnostics: "App\n")

    @Test func sendsOnlyWhatTheSheetShows() async throws {
        let net = ScriptedServer()
        net.on("POST /feedback", 201, "")
        try await FeedbackSender(url: relay, transport: net).send(report)
        let request = try #require(net.requests.first)
        let object = try JSONSerialization.jsonObject(with: request.httpBody!)
        let json = try #require(object as? [String: Any])
        #expect(Set(json.keys) == ["kind", "text", "app", "picture", "diagnostics"])
        #expect(json["kind"] as? String == "problem")
        #expect((json["picture"] as? String)?.hasPrefix("/9j/") == true)
        #expect(json["app"] as? [String: String] == ["version": "0.2.0 (512)", "system": "macOS 26.1", "device": "Mac", "server": "0.2.0"])
        #expect(request.value(forHTTPHeaderField: "Authorization") == nil)
        #expect(report.app.line == "Acorn 0.2.0 (512), macOS 26.1, Mac, server 0.2.0")
    }

    @Test func aFailureSaysWhy() async {
        func problem(_ answer: (ScriptedServer) -> Void) async -> AcornError? {
            let net = ScriptedServer()
            answer(net)
            do { try await FeedbackSender(url: relay, transport: net).send(report); return nil } catch { return error as? AcornError }
        }
        #expect(await problem { $0.on("POST /feedback", 429, #"{"error":{"message":"Try again in a minute."}}"#) }?.message == "Try again in a minute.")
        #expect(await problem { $0.on("POST /feedback", 500, "<html>") }?.message == "The feedback could not be sent.")
        #expect(await problem { $0.on("POST /feedback", fails: .notConnectedToInternet) }?.message == "You're offline.")
        #expect(await problem { $0.on("POST /feedback", fails: .cannotFindHost) }?.message == "The feedback could not be sent.")
    }
}

@MainActor
@Suite("Usage numbers")
struct UsageNumbersTests {
    final class Clock: @unchecked Sendable { var now = Date(timeIntervalSince1970: 1_798_100_000) }
    let clock = Clock()
    let defaults = MemoryDefaults()
    let project = UsageNumbers.Project(app: "AAAA-1", namespace: "test.space")!

    private func telemetry(_ statuses: Int...) -> ScriptedServer {
        let net = ScriptedServer()
        for s in statuses { net.on("POST /v3/test.space", s, "") }
        return net
    }

    private func numbers(_ net: ScriptedServer, project: UsageNumbers.Project?) -> UsageNumbers {
        UsageNumbers(project: project, transport: net, defaults: defaults, now: { [clock] in clock.now }, quiet: { false })
    }

    @Test func nothingIsSentWithoutAYes() async {
        let net = telemetry(200)
        let n = numbers(net, project: project)
        #expect(n.asks)
        await n.count("opened")
        n.share(false)
        await n.count("opened")
        #expect(!n.asks)
        #expect(net.requests.isEmpty)
        #expect(defaults.string(forKey: UsageNumbers.idKey) == nil)
    }

    @Test func aBuildWithoutAProjectNeverAsks() async {
        #expect(UsageNumbers.Project(app: "", namespace: "x") == nil)
        let net = telemetry(200)
        let n = numbers(net, project: nil)
        n.share(true)
        await n.count("opened")
        #expect(!n.asks && !n.isAvailable)
        #expect(net.requests.isEmpty)
    }

    static let fieldsAsToldInPrivacyDoc = [
        "clientUser": "Random number of this device", "sessionID": "Random number of this start of the app", "receivedAt": "Time",
        "type": "What", "Acorn.feature": "What", "isTestMode": "Whether it is a test build",
        "TelemetryDeck.AppInfo.version": "Version and build of Acorn", "TelemetryDeck.AppInfo.buildNumber": "Version and build of Acorn",
        "TelemetryDeck.Device.operatingSystem": "System and its version", "TelemetryDeck.Device.platform": "System and its version",
        "TelemetryDeck.Device.systemMajorMinorVersion": "System and its version",
    ]

    @Test func eachNumberGoesOutOnceADay() async throws {
        let net = telemetry(200)
        let n = numbers(net, project: project)
        n.share(true)
        await n.count("opened")
        await n.count("opened")
        await n.count("used", feature: "voice")
        await n.count("used", feature: "voice")
        #expect(net.requests.count == 2)
        clock.now += 86_400
        await n.count("opened")
        let all = net.requests
        try #require(all.count == 3)
        #expect(all[0].url?.absoluteString == "https://nom.telemetrydeck.com/v3/test.space/")
        let events = try all.flatMap { try JSONDecoder().decode([[String: String]].self, from: $0.httpBody!) }
        #expect(events.map { $0["type"] } == ["Acorn.opened", "Acorn.used", "Acorn.opened"])
        #expect(Set(events.map { $0["clientUser"] }).count == 1)
        #expect(Set(events[1].keys) == Set(Self.fieldsAsToldInPrivacyDoc.keys).union(["appID"]))
    }

    private nonisolated static let privacyPage = (0..<5).reduce(URL(filePath: #filePath)) { url, _ in url.deletingLastPathComponent() }.appending(path: "docs/PRIVACY.md")

    @Test(.enabled(if: FileManager.default.fileExists(atPath: privacyPage.path), "remote.sh sends only the folder of the apps")) func thePrivacyPageTellsEveryAnonymousField() throws {
        let page = try String(contentsOf: Self.privacyPage, encoding: .utf8)
        let start = try #require(page.range(of: "## Anonymous numbers")).upperBound
        let section = page[start...].prefix(upTo: page[start...].range(of: "\n## ")?.lowerBound ?? page.endIndex)
        let rows = section.split(separator: "\n").filter { $0.hasPrefix("|") }.map { $0.split(separator: "|")[0].trimmingCharacters(in: .whitespaces) }
        #expect(Set(rows.dropFirst(2)) == Set(Self.fieldsAsToldInPrivacyDoc.values))
    }

    @Test func aFailedNumberIsTriedAgain() async {
        let net = telemetry(503, 200)
        let n = numbers(net, project: project)
        n.share(true)
        await n.count("opened")
        await n.count("opened")
        await n.count("opened")
        #expect(net.requests.count == 2)
    }

    @Test func aNoForgetsTheDevice() async {
        let net = telemetry(200)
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
