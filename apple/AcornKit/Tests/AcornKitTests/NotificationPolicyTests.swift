import Foundation
import Testing
@testable import AcornKit

struct NotificationPolicyTests {
    func note(_ id: String, bot: String? = "b1", title: String = "Build is green", body: String = "All 96 tests pass.", read: Bool = false,
              item: String? = "i9", at: Date = testNow) -> AcornNotification {
        var json: [String: Any] = ["id": id, "title": title, "body": body, "read": read, "createdAt": RFC3339.format(at)]
        if let bot { json["botId"] = bot }
        if let item { json["itemId"] = item }
        return try! AcornJSON.decoder.decode(AcornNotification.self, from: JSONSerialization.data(withJSONObject: json))
    }

    func userTurn(_ policy: inout NotificationPolicy, turn: String = "turn1", answer: String, trigger: String = "user",
                  status: String = "completed", context: NotificationPolicy.Context? = nil) -> [LocalAlert] {
        let c = context ?? ctx()
        _ = policy.handle(.turnStarted(TurnEvent(threadId: "t1", botId: "b1", turnId: turn, trigger: trigger)), c)
        _ = policy.handle(.itemCreated(item("u-" + turn, .userMessage, turn: turn, text: "hi")), c)
        _ = policy.handle(.itemCreated(item("a-" + turn, .assistantMessage, turn: turn, text: "")), c)
        _ = policy.handle(.itemDelta(ItemDelta(itemId: "a-" + turn, threadId: "t1", seq: 1, textDelta: answer)), c)
        return posts(policy.handle(.turnCompleted(TurnEvent(threadId: "t1", botId: "b1", turnId: turn, trigger: trigger, status: status)), c))
    }

    @Test func sendingHasNoAllowInTheNotification() {
        var p = NotificationPolicy()
        for (tool, offers) in [("message_send", false), ("calendar_event_create", true)] {
            var a = approval("ap-" + tool, kind: "apple")
            a.tool = tool
            #expect((posts(p.handle(.approvalRequested(a), ctx())).first?.approvalId != nil) == offers)
        }
    }

    @Test func aWebsiteHasNoAllowInTheNotification() {
        var p = NotificationPolicy()
        let a = posts(p.handle(.approvalRequested(approval("ap2", kind: "site", title: "Allow example.com", preview: "example.com")), ctx()))
        #expect(a.count == 1 && a.first?.approvalId == nil)
    }

    @Test func stepsThatDoNotFitHaveNoAllowInTheNotification() {
        for (count, offers) in [(2, true), (20, false)] {
            var p = NotificationPolicy()
            let steps = (1...count).map { "\($0). press “Send” in Mail" }.joined(separator: "\n")
            let a = approval("steps", kind: "computer", preview: steps, ["tool": "computer_act", "server": "acorn"])
            #expect((posts(p.handle(.approvalRequested(a), ctx())).first?.approvalId != nil) == offers)
        }
    }

    @Test func approvalRequestNotifiesWithActions() {
        var p = NotificationPolicy()
        let alerts = posts(p.handle(.approvalRequested(approval("ap1")), ctx()))
        #expect(alerts.count == 1)
        let a = alerts[0]
        #expect(a.kind == .approval)
        #expect(a.title == "Pip needs your OK")
        #expect(a.body == "Run a command\nls -la")
        #expect(a.approvalId == "ap1")
        #expect(a.botId == "b1")
        #expect(a.id == "approval.ap1")
        #expect(a.link == .approval("ap1"))
    }

    @Test func aSeriousWarningIsNeverCutOff() {
        var p = NotificationPolicy()
        let a = approval("ap3", preview: String(repeating: "rm -rf x; ", count: 100), ["warnings": [["kind": "irreversible", "text": "Can't be undone"]]])
        let alert = posts(p.handle(.approvalRequested(a), ctx())).first
        #expect(alert?.approvalId == "ap3")
        #expect(alert?.body.hasPrefix("Can't be undone. Run a command") == true && alert?.body.hasSuffix("…") == true)
    }

    @Test func questionNotifiesWithoutActions() {
        var p = NotificationPolicy()
        let a = posts(p.handle(.approvalRequested(approval("q1", kind: "question", title: "Which folder?", preview: nil)), ctx()))
        #expect(a.first?.kind == .question)
        #expect(a.first?.title == "Pip asks you")
        #expect(a.first?.body == "Which folder?")
        #expect(a.first?.approvalId == nil)
    }

    @Test func decidedApprovalRemovesItsNotification() {
        var p = NotificationPolicy()
        _ = p.handle(.approvalRequested(approval("ap1")), ctx())
        let actions = p.handle(.approvalResolved(approval("ap1", state: "allowed")), ctx())
        #expect(actions == [.remove(["approval.ap1"])])
    }

    @Test func noteNotifiesAndPointsAtItsItem() {
        var p = NotificationPolicy()
        let a = posts(p.handle(.notification(note("n1")), ctx()))
        #expect(a.first?.kind == .note)
        #expect(a.first?.title == "Build is green")
        #expect(a.first?.subtitle == "Pip")
        #expect(a.first?.body == "All 96 tests pass.")
        #expect(a.first?.link == .bot("b1", item: "i9"))
    }

    @Test func noteWithoutBotGoesToTheInbox() {
        var p = NotificationPolicy()
        let a = posts(p.handle(.notification(note("n2", bot: nil, item: nil)), ctx()))
        #expect(a.first?.link == .inbox)
    }

    @Test func readNoteIsNotShown() {
        var p = NotificationPolicy()
        let actions = p.handle(.notification(note("n1", read: true)), ctx())
        #expect(posts(actions).isEmpty)
        #expect(actions == [.remove(["note.n1"])])
    }

    @Test func answerToTheUsersTurnNotifies() {
        var p = NotificationPolicy()
        let a = userTurn(&p, answer: "**Done.** The report is in `notes/`.")
        #expect(a.count == 1)
        #expect(a.first?.kind == .answer)
        #expect(a.first?.title == "Pip")
        #expect(a.first?.body == "Done. The report is in notes/.")
        #expect(a.first?.link == .bot("b1", item: "a-turn1"))
    }

    @Test func finalSnapshotWinsOverDeltas() {
        var p = NotificationPolicy()
        let c = ctx()
        _ = p.handle(.turnStarted(TurnEvent(threadId: "t1", botId: "b1", turnId: "x", trigger: "user")), c)
        _ = p.handle(.itemCreated(item("a1", .assistantMessage, turn: "x", text: "")), c)
        _ = p.handle(.itemDelta(ItemDelta(itemId: "a1", threadId: "t1", seq: 1, textDelta: "Hel")), c)
        _ = p.handle(.itemUpdated(item("a1", .assistantMessage, turn: "x", text: "Hello there.")), c)
        let a = posts(p.handle(.turnCompleted(TurnEvent(threadId: "t1", botId: "b1", turnId: "x", trigger: "user", status: "completed")), c))
        #expect(a.first?.body == "Hello there.")
    }

    @Test func turnWithoutAnswerIsQuiet() {
        var p = NotificationPolicy()
        #expect(userTurn(&p, answer: "  ").isEmpty)
    }

    @Test func botOrRoutineStartedWorkIsQuiet() {
        var p = NotificationPolicy()
        #expect(userTurn(&p, turn: "r1", answer: "Checked the inbox.", trigger: "routine").isEmpty)
        #expect(userTurn(&p, turn: "b1", answer: "Sure, done.", trigger: "bot").isEmpty)
    }

    @Test func cancelledTurnIsQuiet() {
        var p = NotificationPolicy()
        #expect(userTurn(&p, answer: "Half an answer", status: "cancelled").isEmpty)
    }

    struct SharedTurn: Decodable {
        var name, place, trigger, status, text: String
        var forUser, quiet, failed, news: Bool
    }

    @Test func turnsThatAreNewsAreTheSameOnTheServer() throws {
        let turns = try AcornJSON.decoder.decode([SharedTurn].self, from: ContractTests.data("news-turns"))
        #expect(!turns.isEmpty)
        let quiet: JSONValue = ["quiet": true]
        for t in turns {
            let group = t.place == "group" ? NotificationPolicy.Context.GroupRef(id: "g1", name: "Family") : nil
            let task = t.place == "task" ? "A task" : nil
            let c = NotificationPolicy.Context(now: testNow, botName: { _ in "Pip" }, botIdForThread: { _ in "b1" },
                                               groupForThread: { _ in group }, taskForThread: { _ in task })
            var p = NotificationPolicy()
            _ = p.handle(.turnStarted(TurnEvent(threadId: "t1", botId: "b1", turnId: "x", trigger: t.trigger, forUser: t.forUser)), c)
            _ = p.handle(.itemCreated(item("a1", .assistantMessage, turn: "x", text: t.text, data: t.quiet ? quiet : nil)), c)
            if t.failed { _ = p.handle(.itemCreated(item("e1", .error, turn: "x", text: "It broke.")), c) }
            let told = posts(p.handle(.turnCompleted(TurnEvent(threadId: "t1", botId: "b1", turnId: "x", trigger: t.trigger, status: t.status)), c))
            #expect(told.isEmpty != t.news, "\(t.name)")
        }
    }

    @Test func quietRoutineAnswerNeverNotifies() {
        var p = NotificationPolicy()
        let c = ctx()
        _ = p.handle(.turnStarted(TurnEvent(threadId: "t1", botId: "b1", turnId: "q", trigger: "user")), c)
        _ = p.handle(.itemCreated(item("a1", .assistantMessage, turn: "q", text: "nothing new", data: ["quiet": true])), c)
        _ = p.handle(.itemDelta(ItemDelta(itemId: "a1", threadId: "t1", seq: 1, textDelta: " today")), c)
        let a = posts(p.handle(.turnCompleted(TurnEvent(threadId: "t1", botId: "b1", turnId: "q", trigger: "user", status: "completed")), c))
        #expect(a.isEmpty)
    }

    @Test func answerWhoseTurnStartWasMissedUsesTheCompletionTrigger() {
        var p = NotificationPolicy()
        let c = ctx()
        _ = p.handle(.itemUpdated(item("a1", .assistantMessage, turn: "m", text: "Here it is.")), c)
        let a = posts(p.handle(.turnCompleted(TurnEvent(threadId: "t1", botId: "b1", turnId: "m", trigger: "user", status: "completed")), c))
        #expect(a.first?.body == "Here it is.")
    }

    @Test func errorThatStoppedATurnNotifiesOnce() {
        var p = NotificationPolicy()
        let c = ctx()
        _ = p.handle(.turnStarted(TurnEvent(threadId: "t1", botId: "b1", turnId: "e", trigger: "user")), c)
        _ = p.handle(.itemCreated(item("a1", .assistantMessage, turn: "e", text: "Starting…")), c)
        let err = posts(p.handle(.itemCreated(item("err1", .error, turn: "e", text: "The brain is signed out.")), c))
        #expect(err.first?.kind == .error)
        #expect(err.first?.title == "Pip stopped with an error")
        #expect(err.first?.body == "The brain is signed out.")
        #expect(err.first?.link == .bot("b1", item: "err1"))
        let done = posts(p.handle(.turnCompleted(TurnEvent(threadId: "t1", botId: "b1", turnId: "e", trigger: "user", status: "error")), c))
        #expect(done.isEmpty)
    }

    @Test func nothingForTheThreadTheUserIsReading() {
        var p = NotificationPolicy()
        let c = ctx(focused: "b1")
        #expect(posts(p.handle(.approvalRequested(approval("ap1")), c)).isEmpty)
        #expect(posts(p.handle(.notification(note("n1")), c)).isEmpty)
        #expect(userTurn(&p, answer: "Done.", context: c).isEmpty)
        #expect(posts(p.handle(.approvalRequested(approval("ap2", bot: "b2")), c)).count == 1)
    }

    @Test func nothingForReplayedEvents() {
        var p = NotificationPolicy()
        let c = ctx(replayed: true)
        #expect(posts(p.handle(.approvalRequested(approval("ap1")), c)).isEmpty)
        #expect(posts(p.handle(.notification(note("n1")), c)).isEmpty)
        #expect(posts(p.handle(.itemCreated(item("err1", .error, turn: "e", text: "x")), c)).isEmpty)
        #expect(userTurn(&p, answer: "Done.", context: c).isEmpty)
    }

    @Test func nothingOlderThanTwoMinutes() {
        var p = NotificationPolicy()
        let old = testNow.addingTimeInterval(-NotificationPolicy.maxAge - 1)
        #expect(posts(p.handle(.approvalRequested(approval("ap1", at: old)), ctx())).isEmpty)
        #expect(posts(p.handle(.notification(note("n1", at: old)), ctx())).isEmpty)
        #expect(posts(p.handle(.itemCreated(item("err1", .error, turn: nil, text: "x", at: old)), ctx())).isEmpty)
        let recent = testNow.addingTimeInterval(-60)
        #expect(posts(p.handle(.approvalRequested(approval("ap2", at: recent)), ctx())).count == 1)
    }

    @Test func eachKindHasItsSwitch() {
        var prefs = NotificationPrefs()
        prefs.approvals = false
        prefs.notes = false
        prefs.errors = false
        prefs.answers = false
        var p = NotificationPolicy()
        let c = ctx(prefs: prefs)
        #expect(posts(p.handle(.approvalRequested(approval("ap1")), c)).isEmpty)
        #expect(posts(p.handle(.approvalRequested(approval("q1", kind: "question")), c)).isEmpty)
        #expect(posts(p.handle(.notification(note("n1")), c)).isEmpty)
        #expect(posts(p.handle(.itemCreated(item("err1", .error, turn: nil, text: "x")), c)).isEmpty)
        #expect(userTurn(&p, answer: "Done.", context: c).isEmpty)
    }

    @Test func masterSwitchTurnsAllOff() {
        var prefs = NotificationPrefs()
        prefs.enabled = false
        var p = NotificationPolicy()
        #expect(posts(p.handle(.approvalRequested(approval("ap1")), ctx(prefs: prefs))).isEmpty)
        #expect(posts(p.handle(.notification(note("n1")), ctx(prefs: prefs))).isEmpty)
    }

    @Test func sameNewsIsPostedOnce() {
        var p = NotificationPolicy()
        #expect(posts(p.handle(.approvalRequested(approval("ap1")), ctx())).count == 1)
        #expect(posts(p.handle(.approvalRequested(approval("ap1")), ctx())).isEmpty)
        #expect(posts(p.handle(.notification(note("n1")), ctx())).count == 1)
        #expect(posts(p.handle(.notification(note("n1")), ctx())).isEmpty)
        #expect(posts(p.handle(.itemCreated(item("err1", .error, turn: nil, text: "x")), ctx())).count == 1)
        #expect(posts(p.handle(.itemUpdated(item("err1", .error, turn: nil, text: "x")), ctx())).isEmpty)
    }

    @Test func aTurnCompletesOnce() {
        var p = NotificationPolicy()
        #expect(userTurn(&p, answer: "Done.").count == 1)
        let again = posts(p.handle(.turnCompleted(TurnEvent(threadId: "t1", botId: "b1", turnId: "turn1", trigger: "user", status: "completed")), ctx()))
        #expect(again.isEmpty)
    }

    @Test func prefsSurviveSaving() {
        var prefs = NotificationPrefs()
        prefs.answers = false
        prefs.badge = false
        let back = NotificationPrefs(rawValue: prefs.rawValue)
        #expect(back == prefs)
        let partial = NotificationPrefs(rawValue: #"{"sound":false}"#)
        #expect(partial?.sound == false)
        #expect(partial?.enabled == true)
        #expect(NotificationPrefs(rawValue: "not json") == nil)
    }

    @Test func deepLinkTargets() {
        let toItem = DeepLink.bot("b1", item: "i9").url
        #expect(toItem.absoluteString == "acorn://bot/b1?item=i9")
        #expect(DeepLink(url: toItem) == .bot("b1", item: "i9"))
        #expect(DeepLink(url: URL(string: "acorn://bot/pip")!) == .bot("pip"))
        #expect(DeepLink.approval("ap1").url.absoluteString == "acorn://approval/ap1")
        #expect(DeepLink(url: URL(string: "acorn://approval/ap1")!) == .approval("ap1"))
        #expect(DeepLink(url: DeepLink.inbox.url) == .inbox)
    }

    @Test func replayIsTheSeqUpToHello() {
        #expect(EventStream.isReplay(seq: 40, replayUpTo: 42))
        #expect(EventStream.isReplay(seq: 42, replayUpTo: 42))
        #expect(!EventStream.isReplay(seq: 43, replayUpTo: 42))
        #expect(!EventStream.isReplay(seq: nil, replayUpTo: 42))
        #expect(!EventStream.isReplay(seq: 5, replayUpTo: nil))
    }
}
