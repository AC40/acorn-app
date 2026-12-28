import Testing
import Foundation
@testable import AcornKit
import AcornFixtures

@Suite("Routine options")
@MainActor
struct RoutineOptionTests {
    private func routine(_ extra: String = "") throws -> Routine {
        let json = #"{"id":"r1","botId":"b1","name":"News","prompt":"Read.","enabled":true,"notify":"always","triggers":[{"id":"t1","type":"schedule","paused":true,"schedule":{"type":"cron","cron":"0 8 * * *"},"state":{"pausedReason":"5 failed runs"}},{"id":"t2","type":"webhook","paused":false,"webhook":{"url":"/hooks/routines/t2","keyHint":"••ab","signed":true}}]\#(extra)}"#
        return try AcornJSON.decoder.decode(Routine.self, from: Data(json.utf8))
    }

    private func object(_ value: some Encodable) throws -> [String: Any] {
        try #require(JSONSerialization.jsonObject(with: AcornJSON.encoder.encode(value)) as? [String: Any])
    }

    @Test func theSwitchOfARoutineSendsNothingElse() async throws {
        let server = ScriptedServer()
        _ = try? await APIClient(baseURL: Fixtures.serverURL, transport: server).setRoutineEnabled("r1", true)
        #expect(server.calls == ["PATCH /api/routines/r1"] && server.bodies == [Data(#"{"enabled":true}"#.utf8)])
    }

    @Test func anOlderServerSendsNoOptions() throws {
        let r = try routine()
        #expect(r.options == RoutineOptions())
        #expect(r.runCount == 0 && r.missedRuns == nil && r.reportCount == 0)
    }

    @Test func optionsDecodeAndGoBackInAPatch() throws {
        let r = try routine(#","brain":{"kind":"acp","agentId":"claude","model":"haiku"},"beside":true,"missed":"tell","endsAt":"2099-01-31T22:59:59Z","maxRuns":5,"remember":false,"runCount":2,"missedRuns":{"count":3,"first":"2026-12-01T08:00:00Z","last":"2026-12-03T08:00:00Z"}"#)
        #expect(r.options.beside && r.options.missed == .tell && r.options.maxRuns == 5 && !r.options.remember)
        #expect(r.options.brain?.model == "haiku" && r.missedRuns?.count == 3)
        var input = r.input
        #expect(try object(RoutinePatch(input: input))["maxRuns"] as? Int == 5)
        input.options = RoutineOptions()
        let patch = try object(RoutinePatch(input: input))
        for key in ["brain", "endsAt", "maxRuns"] { #expect(patch[key] is NSNull, "\(key)") }
        #expect(patch["beside"] as? Bool == false && patch["remember"] as? Bool == true && patch["missed"] as? String == "run_once")
        #expect(patch["name"] as? String == "News")
        #expect(try object(input)["endsAt"] == nil)
    }

    @Test func aCopyTakesNothingTheServerKeeps() throws {
        var r = try routine(#","endsAt":"2020-01-01T00:00:00Z","beside":true"#)
        r.enabled = false
        r.triggers.append(RoutineTrigger(schedule: .once(at: Date(timeIntervalSince1970: 0))))
        let c = r.copy()
        #expect(c.name == "News copy" && c.enabled && c.endsAt == nil && c.beside == true)
        let t = try #require(c.triggers)
        #expect(t.count == 3 && t.allSatisfy { $0.id.isEmpty && !$0.paused && $0.webhook == nil && $0.state == nil })
        #expect(try #require(t[2].schedule?.at) > Date())
        #expect(Routine.copyName("News copy") == "News copy 2")
        #expect(Routine.copyName("News copy 2") == "News copy 3")
    }

    @Test func examplesAreReady() {
        #expect(Set(RoutineExample.all.map(\.id)).count == RoutineExample.all.count)
        for e in RoutineExample.all {
            #expect(!e.schedule.humanText.hasPrefix("Custom"), "\(e.id)")
            #expect(e.input(botId: "b").triggers?.count == 1)
        }
    }

    @Test func cardsDecodeAndAreNews() throws {
        func item(_ kind: String, _ data: String) throws -> Item {
            try AcornJSON.decoder.decode(Item.self, from: Data(#"{"id":"i","threadId":"t","seq":1,"kind":"\#(kind)","author":{"type":"bot"},"createdAt":"2026-12-18T12:00:00Z","updatedAt":"2026-12-18T12:00:00Z","status":"queued","text":"Words","data":\#(data)}"#.utf8))
        }
        let sign = try item("sign_in", #"{"connectionId":"c","connectionName":"Mail","state":"waiting"}"#)
        guard case .signIn(let s) = sign.payload else { Issue.record("sign_in"); return }
        #expect(s.state == .waiting && !s.paused)
        #expect(AcornStore.isNews(sign) && AcornStore.preview(for: sign) == "Words")
        let ended = try item("routine_notice", #"{"routineId":"r","routineName":"N","event":"ended","quiet":true}"#)
        #expect(!AcornStore.isNews(ended) && AcornStore.preview(for: ended) == nil)
        let sug = try item("routine_suggestion", #"{"routine":{"botId":"b","name":"N","prompt":"P","enabled":true,"notify":"always","triggers":[],"maxRuns":3},"whenText":"Every day","state":"open"}"#)
        guard case .routineSuggestion(let d) = sug.payload else { Issue.record("suggestion"); return }
        #expect(d.routine.options.maxRuns == 3 && d.state == .open)
    }

    @Test func statusListsRunsBeside() throws {
        let s = try AcornJSON.decoder.decode(BotStatus.self, from: Data(#"{"state":"idle","detail":null,"queueLength":0,"currentTurnId":null,"queue":[],"canSteer":false,"beside":[{"routineId":"r","routineName":"N","runId":"x","turnId":"t"}]}"#.utf8))
        #expect(s.beside.first?.runId == "x")
        let old = try AcornJSON.decoder.decode(BotStatus.self, from: Data(#"{"state":"idle"}"#.utf8))
        #expect(old.beside.isEmpty)
    }
}
