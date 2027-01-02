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

    private func alert(_ a: ApprovalRequest, rows: Int = 10) -> LocalAlert? {
        var p = NotificationPolicy()
        p.rowsShown = rows
        return posts(p.handle(.approvalRequested(a), ctx())).first
    }

    @Test func sendingHasNoAllowInTheNotification() {
        for (tool, offers) in [("message_send", false), ("calendar_event_create", true)] {
            var a = approval("ap-" + tool, kind: "apple", ["shownInFull": true])
            a.tool = tool
            #expect(alert(a)?.canAllow == offers && alert(a)?.approvalId == a.id)
        }
    }

    @Test func aWebsiteHasNoAllowInTheNotification() {
        let a = alert(approval("ap2", kind: "site", title: "Allow example.com", preview: "example.com", ["shownInFull": true]))
        #expect(a?.canAllow == false && a?.approvalId == "ap2")
    }

    @Test(arguments: [("computer", ["tool": "computer_act", "server": "acorn"]), ("execute", [:]), ("edit", [:]), ("mcp", ["tool": "create_page", "server": "notion"])] as [(String, [String: String])])
    func whatDoesNotFitHasNoAllowInTheNotification(kind: String, more: [String: String]) {
        var more = more as [String: Any]
        more["shownInFull"] = true
        for (count, offers) in [(2, true), (20, false)] {
            let a = approval("long", kind: kind, preview: (1...count).map { "\($0). press “Send” in Mail" }.joined(separator: "\n"), more)
            #expect(alert(a)?.canAllow == offers && alert(a)?.approvalId == "long")
            #expect(alert(a)?.body.contains("\(count). press") == offers)
        }
    }

    @Test(arguments: [("execute", nil, true), ("execute", false, false), ("edit", nil, false), ("edit", true, true), ("mcp", nil, false), ("mcp", false, false), ("mcp", true, true)] as [(String, Bool?, Bool)])
    func whatTheServerCallsPartlyShownHasNoAllow(kind: String, isShown: Bool?, offers: Bool) {
        #expect(alert(approval("part", kind: kind, isShown.map { ["shownInFull": $0] } ?? [:]))?.canAllow == offers)
    }

    @Test func highRiskLastingAndOwnSettingsHaveNoAllow() {
        for more in [["risk": "high"], ["server": "acorn", "tool": "routine_watch_command"], ["server": "acorn", "tool": "routine_event", "kind": "fetch"],
                     ["server": "acorn", "tool": "group_create", "kind": "acorn"], ["server": "acorn", "tool": "skill_create", "kind": "acorn"]] {
            #expect(alert(approval("no", (more as [String: Any]).merging(["shownInFull": true]) { $1 }))?.canAllow == false, "\(more)")
        }
    }

    @Test(arguments: [(3, 70, true), (3, 71, false), (10, 200, true)]) func aLongLineCountsAsSeveral(rows: Int, length: Int, offers: Bool) {
        #expect(alert(approval("row", preview: String(repeating: "x", count: length)), rows: rows)?.canAllow == offers)
    }

    @Test(arguments: [("x", 256, true), ("x", 257, false), ("ü", 200, false)]) func whatIOSWouldCutHasNoAllow(letter: String, length: Int, offers: Bool) {
        let start = "Run a command\n"
        let a = alert(approval("edge", preview: String(repeating: letter, count: length - start.count)))
        #expect(a?.canAllow == offers)
        #expect((a?.body.count ?? 0) <= 256)
    }

    @Test(arguments: [(9, true), (10, false)]) func moreLinesThanIOSShowsHaveNoAllow(lines: Int, offers: Bool) {
        #expect(alert(approval("lines", preview: (1...lines).map { "echo \($0)" }.joined(separator: "\n")))?.canAllow == offers)
    }

    @Test func textThatEndsWithDotsIsNotTakenForCutText() {
        #expect(alert(approval("dots", preview: "echo wait…"))?.canAllow == true)
    }

    @Test func changesAreReadInTheApp() {
        let a = approval("ch", kind: "acorn", preview: nil, ["changes": [["label": "Prompt", "before": "Read the mail", "after": "Delete the mail"]]])
        #expect(alert(a)?.canAllow == false && alert(a)?.approvalId == "ch")
    }

    @Test func everyWarningIsInTheNotificationThatCanAllow() {
        let warnings = [["kind": "leaves", "text": "Goes to example.com"], ["kind": "irreversible", "text": "Can't be undone"]]
        let short = alert(approval("w", ["warnings": warnings]))
        #expect(short?.body == "Can't be undone. Run a command\nls -la\nGoes to example.com" && short?.canAllow == true)
        let long = alert(approval("w", preview: String(repeating: "x", count: 250), ["warnings": warnings]))
        #expect(long?.canAllow == false)
    }

    @Test func approvalRequestNotifiesWithActions() {
        var p = NotificationPolicy()
        let alerts = posts(p.handle(.approvalRequested(approval("ap1")), ctx()))
        #expect(alerts.count == 1)
        let a = alerts[0]
        #expect(a.kind == .approval)
        #expect(a.title == "Pip needs your OK")
        #expect(a.body == "Run a command\nls -la")
        #expect(a.approvalId == "ap1" && a.canAllow)
        #expect(a.botId == "b1")
        #expect(a.id == "approval.ap1")
        #expect(a.link == .approval("ap1"))
    }

    @Test func aSeriousWarningIsNeverCutOff() {
        var p = NotificationPolicy()
        let a = approval("ap3", preview: String(repeating: "rm -rf x; ", count: 100), ["warnings": [["kind": "irreversible", "text": "Can't be undone"]]])
        let alert = posts(p.handle(.approvalRequested(a), ctx())).first
        #expect(alert?.approvalId == "ap3" && alert?.canAllow == false)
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

    private func reminder(_ requests: [ApprovalRequest], device: String = "here") -> ServerEvent {
        .approvalReminder(ApprovalReminder(deviceId: device, requests: requests))
    }

    private func here(focused: String? = nil, replayed: Bool = false, prefs: NotificationPrefs = NotificationPrefs()) -> NotificationPolicy.Context {
        var c = ctx(focused: focused, replayed: replayed, prefs: prefs)
        c.deviceId = "here"
        c.now = testNow.addingTimeInterval(15 * 60)
        return c
    }

    @Test func aReminderIsTheFirstAlertAgain() {
        var p = NotificationPolicy()
        let first = posts(p.handle(.approvalRequested(approval("ap1")), ctx())).first
        let again = posts(p.handle(reminder([approval("ap1")]), here())).first
        #expect(again?.subtitle == "Still waiting")
        #expect(again?.id == first?.id && again?.approvalId == first?.approvalId && again?.body == first?.body && again?.link == first?.link)
    }

    @Test func aReminderOffersAllowAndLeadsToTheSamePlaceLikeTheFirstAlert() {
        let cut = approval("cut", thread: "task", preview: String(repeating: "rm -rf x; ", count: 100)), whole = approval("whole", thread: "task")
        for (request, offers) in [(cut, false), (whole, true)] {
            var p = NotificationPolicy(), now = ctx(), later = here()
            p.rowsShown = 10
            now.taskForThread = { $0 == "task" ? "Create issues" : nil }
            later.taskForThread = now.taskForThread
            let first = posts(p.handle(.approvalRequested(request), now)).first, again = posts(p.handle(reminder([request]), later)).first
            #expect(first?.canAllow == offers && again?.canAllow == offers)
            #expect(again?.link == .approval(request.id) && again?.link == first?.link && again?.reply == nil)
            #expect(again?.subtitle == "Still waiting · Create issues")
        }
        var p = NotificationPolicy()
        #expect(posts(p.handle(reminder([cut, whole]), here())).first?.canAllow == false)
    }

    @Test func severalRequestsShareOneReminderUntilAllHaveTheirAnswer() {
        var p = NotificationPolicy()
        let alerts = posts(p.handle(reminder([approval("a"), approval("b"), approval("q", bot: "b2", kind: "question")]), here()))
        #expect(alerts.count == 1)
        #expect(alerts.first?.title == "3 requests still wait for you")
        #expect(alerts.first?.body == "Pip needs your OK\nScout asks you")
        #expect(alerts.first?.approvalId == nil && alerts.first?.reply == nil && alerts.first?.link == .inbox)
        #expect(p.handle(.approvalResolved(approval("a", state: "allowed")), ctx()) == [.remove(["approval.a"])])
        #expect(p.handle(.approvalResolved(approval("b", state: "denied")), ctx()) == [.remove(["approval.b"])])
        #expect(p.handle(.approvalResolved(approval("q", kind: "question", state: "expired")), ctx()) == [.remove(["approval.q", "reminder"])])
    }

    @Test func aReminderComesOnlyWhereTheFirstAlertWould() {
        var off = NotificationPrefs()
        off.approvals = false
        var muted = here()
        muted.isMuted = { $0 == "b1" }
        for c in [here(focused: "b1"), here(replayed: true), here(prefs: off), muted] {
            var p = NotificationPolicy()
            #expect(p.handle(reminder([approval("a")]), c).isEmpty)
        }
        var p = NotificationPolicy()
        #expect(p.handle(reminder([approval("a")], device: "another"), here()).isEmpty)
    }

    @Test func questionsAndAnswersTakeAReplyAndNothingElseDoes() {
        var p = NotificationPolicy()
        #expect(posts(p.handle(.approvalRequested(approval("q", kind: "question")), ctx())).first?.reply == AlertReply(threadId: "t1", questionId: "q"))
        #expect(userTurn(&p, answer: "Done.").first?.reply == AlertReply(threadId: "t1"))
        #expect(posts(p.handle(.approvalRequested(approval("a")), ctx())).first?.reply == nil)
        #expect(posts(p.handle(.approvalRequested(approval("s", kind: "secret_request")), ctx())).first?.reply == nil)
        #expect(posts(p.handle(.notification(note("n")), ctx())).first?.reply == nil)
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
