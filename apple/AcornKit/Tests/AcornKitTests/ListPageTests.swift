import AcornFixtures
import Foundation
import Testing
@testable import AcornKit
@testable import AcornUI

/// The week of routines, the words of a run, the steps of the Inbox and the
/// state of a provider.
@MainActor
@Suite("Pages with lists")
struct ListPageTests {
    private static let week = #"{"from":"2026-12-24T00:00:00Z","to":"2026-12-31T00:00:00Z","timezone":"UTC","runs":[],"bands":[]}"#

    @Test func aFailedPageTurnStaysOnTheWeekThatShows() async {
        let server = ScriptedServer()
        server.on("GET /api/routines/week", 200, Self.week)
        server.on("GET /api/routines/week", 500, #"{"error":{"code":"internal","message":"No."}}"#)
        server.on("GET /api/routines/week", 200, Self.week)
        let store = AcornStore(account: ServerAccount(serverURL: URL(string: "http://week.example:7777")!, token: "t", deviceId: "d", serverName: "box"), transport: server)
        let model = RoutineWeekModel()
        await model.load(0, bot: nil, store)
        await model.load(1, bot: nil, store)
        #expect(model.shown?.offset == 0 && model.asked == 0 && !model.isTurning, "The next press asks for the next week again")
        #expect(store.lastError?.message == "No." && model.error == nil)
        await model.load(model.asked + 1, bot: nil, store)
        #expect(model.shown?.offset == 1)
        let starts = server.requests.map { $0.url!.query()?.contains("start=") ?? false }
        #expect(starts == [false, true, true])
    }

    @Test func theFirstWeekThatFailsShowsWhy() async {
        let server = ScriptedServer()
        server.on("GET /api/routines/week", 500, #"{"error":{"code":"internal","message":"No."}}"#)
        let store = AcornStore(account: ServerAccount(serverURL: URL(string: "http://week.example:7777")!, token: "t", deviceId: "d", serverName: "box"), transport: server)
        let model = RoutineWeekModel()
        await model.load(0, bot: nil, store)
        #expect(model.shown == nil && model.error?.message == "No." && store.lastError == nil)
    }

    @Test func aWeekStartsOnTheDayOfItsZone() throws {
        let now = try #require(try? Date("2026-12-24T23:30:00Z", strategy: .iso8601))
        #expect(RoutineWeekModel.start(1, zone: .gmt, now: now) == "2026-12-31")
        #expect(RoutineWeekModel.start(-1, zone: try #require(TimeZone(identifier: "Europe/Berlin")), now: now) == "2026-12-18")
    }

    @Test func aWatchSaysHowOftenItLooks() throws {
        func fact(_ seconds: Int) throws -> String? {
            let json = #"{"id":"t","type":"watch","watch":{"source":{"kind":"url","url":"https://a.example"},"everySeconds":\#(seconds)}}"#
            return TriggerStatusView.facts(watch: try AcornJSON.decoder.decode(RoutineTrigger.self, from: Data(json.utf8))).first
        }
        #expect(try fact(3600) == "Every hour")
        #expect(try fact(600) == "Every 10 minutes")
    }

    @Test func theInboxKeepsWhatItHasBuilt() {
        var build = InboxBuild()
        build.grow(to: 0)
        #expect(build.count == 8)
        build.grow(to: 30)
        #expect(build.count == 16)
        build.grow(to: 30)
        #expect(build.count >= 31, "One more note takes none away")
        var short = InboxBuild()
        short.grow(to: 8)
        #expect(short.count >= 9)
    }

    @Test func aProviderSaysWhatItGives() throws {
        func status(_ fields: String) throws -> String? {
            try AcornJSON.decoder.decode(ProviderInfo.self, from: Data(#"{"id":"p","name":"P",\#(fields)}"#.utf8)).status
        }
        #expect(try status(#""kind":"openai","configured":false"#) == nil)
        #expect(try status(#""kind":"openai","configured":true,"keyHint":"sk-…1","models":[{"id":"a","name":"A"}]"#) == "sk-…1 · 1 model")
        #expect(try status(#""kind":"openai","configured":true,"keyHint":"sk-…1","lastError":"No.""#) == "sk-…1")
        #expect(try status(#""kind":"elevenlabs","configured":true"#) == "Key saved · Voice mode ready")
        #expect(try status(#""kind":"voice_server","configured":true,"baseUrl":"http://a","lastError":"No.""#) == "http://a · Not working")
    }
}
