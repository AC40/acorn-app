import AcornFixtures
import Foundation
import Testing
@testable import AcornKit

@Suite("Schedules")
struct ScheduleTests {
    @Test func humanText() {
        #expect(ScheduleText.describe(.cron("0 8 * * 1-5")).hasPrefix("Weekdays at "))
        #expect(ScheduleText.describe(.cron("0 8 * * 1-5")).contains("8:00"))
        #expect(ScheduleText.describe(.cron("0 2 * * *")).hasPrefix("Every day at "))
        #expect(ScheduleText.describe(.every(seconds: 14400)) == "Every 4 hours")
    }

    @Test func draftRoundTrip() {
        let drafts: [ScheduleDraft] = [.weekly(days: [1, 3, 5], hour: 9, minute: 30), .dailyAt(hour: 7, minute: 5), .everyHours(4)]
        for draft in drafts {
            #expect(ScheduleDraft(draft.schedule()) == draft)
        }
        #expect(ScheduleDraft.weekly(days: [1, 2, 3, 4, 5], hour: 8, minute: 0).humanText.hasPrefix("Weekdays at "))
    }
}

@Suite("Triggers")
struct TriggerTests {
    @Test func routinesListTriggersInWords() throws {
        let routines = try AcornJSON.decoder.decode([Routine].self, from: Fixtures.data("routines"))
        let morning = try #require(routines.first { $0.id == "rtn_morning" })
        #expect(morning.triggers.map(\.type) == [.schedule, .webhook])
        #expect(morning.scheduleText.hasSuffix(" · Webhook"))
        #expect(morning.running)
        let health = try #require(routines.first { $0.id == "rtn_health" })
        let watch = try #require(health.triggers.last)
        #expect(watch.text == "When status.example.com changes")
        #expect(watch.paused && watch.state?.failures == 5 && watch.pausedReason != nil)
        #expect(watch.watch?.source.selector == "#incidents")
    }

    @Test func aRoutineWithoutTriggersSaysTheWordsOfTheServer() throws {
        let json = #"{"id":"r","botId":"b","name":"n","prompt":"p","triggers":[],"enabled":true,"humanSchedule":"Only when run by hand"}"#
        let r = try AcornJSON.decoder.decode(Routine.self, from: Data(json.utf8))
        #expect(r.scheduleText == "Only when run by hand")
    }

    @Test func inputSendsTriggersAndKeepsIds() throws {
        var hook = RoutineTrigger.webhook
        hook.id = "trg_1"
        let input = RoutineInput(botId: "b", name: "n", prompt: "p", triggers: [
            RoutineTrigger(schedule: .every(seconds: 3600)), hook,
            RoutineTrigger(watch: WatchConfig(source: WatchSource(kind: .command, command: "ls"), everySeconds: 300)),
        ])
        let obj = try JSONSerialization.jsonObject(with: AcornJSON.encoder.encode(input)) as! [String: Any]
        #expect(obj["schedule"] == nil)
        let list = try #require(obj["triggers"] as? [[String: Any]])
        #expect(list.map { $0["type"] as? String } == ["schedule", "webhook", "watch"])
        #expect(list[1]["id"] as? String == "trg_1")
        let watch = try #require(list[2]["watch"] as? [String: Any])
        #expect(watch["everySeconds"] as? Int == 300)
        #expect((watch["source"] as? [String: Any])?["command"] as? String == "ls")
        // The old one-schedule form still builds one schedule trigger.
        let old = RoutineInput(botId: "b", name: "n", prompt: "p", schedule: .every(seconds: 3600))
        #expect(old.triggers?.count == 1 && old.triggers?.first?.type == .schedule)
    }

    @Test func webhookURLGetsServerInFront() {
        let info = try! AcornJSON.decoder.decode(WebhookInfo.self, from: Data(#"{"url":"/hooks/routines/trg_1","keyHint":"••••abcd"}"#.utf8))
        #expect(info.fullURL(server: URL(string: "http://host:7777/")) == "http://host:7777/hooks/routines/trg_1")
        let abs = try! AcornJSON.decoder.decode(WebhookInfo.self, from: Data(#"{"url":"https://a.example/hooks/routines/t"}"#.utf8))
        #expect(abs.fullURL(server: URL(string: "http://host:7777")) == "https://a.example/hooks/routines/t")
    }
}
