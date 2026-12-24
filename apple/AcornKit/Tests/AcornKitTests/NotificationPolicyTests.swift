import Foundation
import Testing
@testable import AcornKit

/// Local notifications: which live events become a system notification.
struct NotificationPolicyTests {
    static let now = Date(timeIntervalSince1970: 1_800_000_000)

    func ctx(focused: String? = nil, replayed: Bool = false, prefs: NotificationPrefs = NotificationPrefs()) -> NotificationPolicy.Context {
        NotificationPolicy.Context(now: Self.now, replayed: replayed, focusedBotId: focused, prefs: prefs,
                                   botName: { ["b1": "Pip", "b2": "Scout"][$0] },
                                   botIdForThread: { ["t1": "b1", "t2": "b2"][$0] })
    }

    func item(_ id: String, _ kind: ItemKind, turn: String?, text: String?, thread: String = "t1", data: JSONValue? = nil,
              at: Date = NotificationPolicyTests.now) -> Item {
        Item(id: id, threadId: thread, seq: 1, turnId: turn, kind: kind, author: Author(type: kind == .userMessage ? .user : .bot),
             createdAt: at, status: .done, text: text, data: data)
    }

    func approval(_ id: String, bot: String = "b1", kind: String = "execute", state: String = "pending", title: String = "Run a command",
                  preview: String? = "ls -la", at: Date = NotificationPolicyTests.now) -> ApprovalRequest {
        var json: [String: Any] = ["id": id, "botId": bot, "threadId": "t1", "itemId": "item-" + id, "turnId": "turn1", "title": title,
                                   "kind": kind, "risk": "low", "options": [], "state": state, "createdAt": RFC3339.format(at)]
        if let preview { json["preview"] = preview }
        return decode(json)
    }

    func note(_ id: String, bot: String? = "b1", title: String = "Build is green", body: String = "All 96 tests pass.", read: Bool = false,
              item: String? = "i9", at: Date = NotificationPolicyTests.now) -> AcornNotification {
        var json: [String: Any] = ["id": id, "title": title, "body": body, "read": read, "createdAt": RFC3339.format(at)]
        if let bot { json["botId"] = bot }
        if let item { json["itemId"] = item }
        return decode(json)
    }

    func decode<T: Decodable>(_ json: [String: Any]) -> T {
        try! AcornJSON.decoder.decode(T.self, from: JSONSerialization.data(withJSONObject: json))
    }

    func posts(_ actions: [NotificationPolicy.Action]) -> [LocalAlert] {
        actions.compactMap { if case .post(let a) = $0 { return a } else { return nil } }
    }

    /// A user turn of bot b1 that streams `answer` and completes.
    func userTurn(_ policy: inout NotificationPolicy, turn: String = "turn1", answer: String, trigger: String = "user",
                  status: String = "completed", context: NotificationPolicy.Context? = nil) -> [LocalAlert] {
        let c = context ?? ctx()
        _ = policy.handle(.turnStarted(TurnEvent(threadId: "t1", botId: "b1", turnId: turn, trigger: trigger)), c)
        _ = policy.handle(.itemCreated(item("u-" + turn, .userMessage, turn: turn, text: "hi")), c)
        _ = policy.handle(.itemCreated(item("a-" + turn, .assistantMessage, turn: turn, text: "")), c)
        _ = policy.handle(.itemDelta(ItemDelta(itemId: "a-" + turn, threadId: "t1", seq: 1, textDelta: answer)), c)
        return posts(policy.handle(.turnCompleted(TurnEvent(threadId: "t1", botId: "b1", turnId: turn, trigger: trigger, status: status)), c))
    }

    // MARK: Approvals and questions

    /// A mail goes out only after its whole text was on screen, so the
    /// notification opens the card and offers no "Allow once".
    @Test func sendingHasNoAllowInTheNotification() {
        var p = NotificationPolicy()
        for (tool, offers) in [("mail_send", false), ("message_send", false), ("calendar_event_create", true)] {
            var a = approval("ap-" + tool, kind: "apple")
            a.tool = tool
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

    // MARK: Notes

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

    // MARK: Answers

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

    @Test func quietRoutineAnswerNeverNotifies() {
        var p = NotificationPolicy()
        let c = ctx()
        // Even in a turn the user started (Test button), a quiet answer is not news.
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

    // MARK: Errors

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
        // The failed turn does not also announce its half answer.
        let done = posts(p.handle(.turnCompleted(TurnEvent(threadId: "t1", botId: "b1", turnId: "e", trigger: "user", status: "error")), c))
        #expect(done.isEmpty)
    }

    // MARK: Never

    @Test func nothingForTheThreadTheUserIsReading() {
        var p = NotificationPolicy()
        let c = ctx(focused: "b1")
        #expect(posts(p.handle(.approvalRequested(approval("ap1")), c)).isEmpty)
        #expect(posts(p.handle(.notification(note("n1")), c)).isEmpty)
        #expect(userTurn(&p, answer: "Done.", context: c).isEmpty)
        // Another bot still notifies.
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
        let old = Self.now.addingTimeInterval(-NotificationPolicy.maxAge - 1)
        #expect(posts(p.handle(.approvalRequested(approval("ap1", at: old)), ctx())).isEmpty)
        #expect(posts(p.handle(.notification(note("n1", at: old)), ctx())).isEmpty)
        #expect(posts(p.handle(.itemCreated(item("err1", .error, turn: nil, text: "x", at: old)), ctx())).isEmpty)
        let recent = Self.now.addingTimeInterval(-60)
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

    @Test func mutedBotIsQuiet() {
        var prefs = NotificationPrefs()
        prefs.setNotifies(false, botId: "b1")
        var p = NotificationPolicy()
        #expect(posts(p.handle(.approvalRequested(approval("ap1")), ctx(prefs: prefs))).isEmpty)
        #expect(posts(p.handle(.approvalRequested(approval("ap2", bot: "b2")), ctx(prefs: prefs))).count == 1)
        prefs.setNotifies(true, botId: "b1")
        #expect(posts(p.handle(.approvalRequested(approval("ap3")), ctx(prefs: prefs))).count == 1)
    }

    // MARK: De-duplication

    @Test func sameNewsIsPostedOnce() {
        var p = NotificationPolicy()
        #expect(posts(p.handle(.approvalRequested(approval("ap1")), ctx())).count == 1)
        // The server sends the request again (an update while still pending).
        #expect(posts(p.handle(.approvalRequested(approval("ap1")), ctx())).isEmpty)
        #expect(posts(p.handle(.notification(note("n1")), ctx())).count == 1)
        #expect(posts(p.handle(.notification(note("n1")), ctx())).isEmpty)
        #expect(posts(p.handle(.itemCreated(item("err1", .error, turn: nil, text: "x")), ctx())).count == 1)
        #expect(posts(p.handle(.itemUpdated(item("err1", .error, turn: nil, text: "x")), ctx())).isEmpty)
        #expect(p.hasPosted("approval.ap1"))
    }

    @Test func aTurnCompletesOnce() {
        var p = NotificationPolicy()
        #expect(userTurn(&p, answer: "Done.").count == 1)
        let again = posts(p.handle(.turnCompleted(TurnEvent(threadId: "t1", botId: "b1", turnId: "turn1", trigger: "user", status: "completed")), ctx()))
        #expect(again.isEmpty)
    }

    // MARK: Prefs and links

    @Test func prefsSurviveSaving() {
        var prefs = NotificationPrefs()
        prefs.answers = false
        prefs.badge = false
        prefs.setNotifies(false, botId: "b2")
        let back = NotificationPrefs(rawValue: prefs.rawValue)
        #expect(back == prefs)
        // An older or partial value keeps the defaults for what it lacks.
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
