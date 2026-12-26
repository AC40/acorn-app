import Foundation
import Testing
@testable import AcornKit
@testable import AcornUI

@Suite("A trigger in the routine editor")
@MainActor
struct TriggerDraftTests {
    nonisolated static let state = #""state":{"nextRunAt":"2026-12-26T06:00:00Z","lastCheckAt":"2026-12-25T06:00:00Z","hasBaseline":true}"#

    /// Saving a routine sends all of its triggers. One that nobody touched keeps
    /// its key, what it saw last and its next run.
    @Test(arguments: [
        #"{"id":"t","type":"schedule","schedule":{"type":"cron","cron":"0 7 * * 1-5","timezone":"Asia/Tokyo"},\#(state)}"#,
        // Hours by the clock are not hours since the last run.
        #"{"id":"t","type":"schedule","schedule":{"type":"cron","cron":"0 */4 * * *","timezone":"Europe/Berlin"},\#(state)}"#,
        #"{"id":"t","type":"schedule","schedule":{"type":"cron","cron":"0 9 * * MON","timezone":"Europe/Berlin"},\#(state)}"#,
        #"{"id":"t","type":"schedule","schedule":{"type":"interval","everySeconds":5430},\#(state)}"#,
        #"{"id":"t","type":"schedule","schedule":{"type":"once","at":"2027-01-02T09:15:30Z"},\#(state)}"#,
        #"{"id":"t","type":"webhook","paused":true,"humanText":"Webhook","webhook":{"url":"/hooks/routines/t","keyHint":"whk_…ab","signed":true}}"#,
        #"{"id":"t","type":"watch","watch":{"source":{"kind":"url","url":"https://example.com/news","selector":"main","contains":"price"},"everySeconds":3600,"postNoChanges":true},\#(state)}"#,
        #"{"id":"t","type":"watch","watch":{"source":{"kind":"command","command":"ls -l ~/inbox"},"everySeconds":600},\#(state)}"#,
        #"{"id":"t","type":"watch","watch":{"source":{"kind":"file","path":"notes/todo.md"},"everySeconds":330},\#(state)}"#,
        #"{"id":"t","type":"watch","watch":{"source":{"kind":"mcp","connectionId":"c1","tool":"search","arguments":{"query":"invoice","tags":["a","b"]}},"everySeconds":1800},\#(state)}"#,
    ])
    func anUntouchedTriggerComesBackAsItWas(_ json: String) throws {
        let t = try AcornJSON.decoder.decode(RoutineTrigger.self, from: Data(json.utf8))
        #expect(try TriggerDraft(t).trigger() == t)
    }

    @Test func aNewTimeKeepsTheTimeZone() throws {
        let t = RoutineTrigger(id: "t", type: .schedule, schedule: .cron("0 7 * * *", timezone: "Asia/Tokyo"))
        var draft = TriggerDraft(t)
        draft.schedule = .dailyAt(hour: 9, minute: 30)
        #expect(try draft.trigger().schedule == .cron("30 9 * * *", timezone: "Asia/Tokyo"))
    }

    @Test func argumentsMustBeAnObject() throws {
        var draft = TriggerDraft(type: .watch, kind: .mcp)
        (draft.connectionId, draft.tool) = ("c1", "search")
        for wrong in ["{\"query\": ", "[1, 2]", "invoice"] {
            draft.arguments = wrong
            #expect(throws: AcornError.self) { try draft.trigger() }
        }
        draft.arguments = "  "
        #expect(try draft.trigger().watch?.source == WatchSource(kind: .mcp, connectionId: "c1", tool: "search"))
    }

    /// The kind of watch was changed: the fields of the other kinds stay behind.
    @Test func onlyTheFieldsOfTheKindAreSent() throws {
        var draft = TriggerDraft(type: .watch, kind: .command)
        (draft.url, draft.command, draft.everyMinutes) = ("https://example.com", " uptime ", 1)
        let watch = try draft.trigger().watch
        #expect(watch?.source == WatchSource(kind: .command, command: "uptime"))
        #expect(watch?.everySeconds == WatchConfig.minimumSeconds)
    }
}
