import Foundation
import Testing
@testable import AcornKit
import AcornFixtures

/// Group chats: decoding, the store's lists and events, links and notifications.
struct GroupTests {
    static let groupJSON = #"""
    {"id":"g1","name":"Trip to Lisbon","memberIds":["bot_pip","bot_scout"],"maxAnswers":3,"threadId":"tg1",
     "status":{"state":"idle","botId":null,"detail":null,"queueLength":0,"currentTurnId":null},
     "createdAt":"2026-12-18T18:30:30.451Z","updatedAt":"2026-12-18T18:30:30.451Z","unreadCount":2,
     "lastItemPreview":"Pip: Lisbon in May","lastActivityAt":"2026-12-18T18:31:00Z"}
    """#

    func group() throws -> BotGroup { try AcornJSON.decoder.decode(BotGroup.self, from: Data(Self.groupJSON.utf8)) }

    func envelope(_ json: String) throws -> EventEnvelope { try AcornJSON.decoder.decode(EventEnvelope.self, from: Data(json.utf8)) }

    @Test func groupAndEventsDecode() throws {
        let g = try group()
        #expect(g.memberIds == ["bot_pip", "bot_scout"] && g.maxAnswers == 3 && g.threadId == "tg1" && g.unreadCount == 2)
        #expect(g.status.state == .idle && g.status.botId == nil)
        let updated = try envelope(#"{"type":"group.updated","seq":4,"data":"# + Self.groupJSON + "}")
        if case .groupUpdated(let e) = updated.event { #expect(e.id == "g1") } else { Issue.record("group.updated") }
        let deleted = try envelope(#"{"type":"group.deleted","data":{"id":"g1"}}"#)
        #expect(deleted.event == .groupDeleted(id: "g1"))
        let status = try envelope(#"{"type":"group.status","data":{"groupId":"g1","status":{"state":"working","botId":"bot_scout","detail":"1 more to answer","queueLength":1,"currentTurnId":"t9"}}}"#)
        if case .groupStatus(let s) = status.event {
            #expect(s.groupId == "g1" && s.status.botId == "bot_scout" && s.status.state == .working && s.status.queueLength == 1)
        } else { Issue.record("group.status") }
        // A search hit in a group's thread names it; a bot's has no group.
        let hit = try AcornJSON.decoder.decode(SearchHit.self, from: Data(#"""
        {"botId":"bot_pip","threadId":"tg1","itemId":"i1","seq":2,"kind":"assistant_message","author":{"type":"bot","id":"bot_pip","name":"Pip"},
         "snippet":"Lisbon","ranges":[],"createdAt":"2026-12-18T18:31:00Z","groupId":"g1","groupName":"Trip to Lisbon"}
        """#.utf8))
        #expect(hit.groupId == "g1" && hit.groupName == "Trip to Lisbon")
    }

    @Test @MainActor func storeKeepsGroupsWithBotsByActivity() async throws {
        let store = Fixtures.store()
        await store.refreshAll()
        var g = try group()
        g.lastActivityAt = Date.distantFuture
        store.apply(.groupUpdated(g))
        #expect(store.groups.map(\.id) == ["g1"])
        #expect(store.chats.first?.id == "g1")
        #expect(store.chats.count == store.bots.count + 1)
        #expect(store.members(of: g).map(\.handle) == ["pip", "scout"])
        #expect(store.groups(of: "bot_scout").map(\.id) == ["g1"])
        #expect(store.group(threadId: "tg1")?.id == "g1")

        // A member's turn: the group's status says who answers; its thread counts as busy.
        store.apply(.groupStatus(GroupStatusEvent(groupId: "g1", status: GroupStatus(state: .thinking, botId: "bot_scout"))))
        #expect(store.group("g1")?.status.botId == "bot_scout")
        #expect(store.isBusy(ownerId: "g1"))

        // A member's answer is news for the group: preview with its name, activity, top of the list.
        let at = Date().addingTimeInterval(3600 * 24 * 365 * 50)
        let answer = Item(id: "a1", threadId: "tg1", seq: 3, turnId: "t9", kind: .assistantMessage,
                          author: Author(type: .bot, id: "bot_scout", name: "Scout"), createdAt: at, status: .done, text: "Flights are cheap.")
        store.apply(.itemCreated(answer))
        #expect(store.group("g1")?.lastItemPreview == "Scout: Flights are cheap.")
        #expect(store.group("g1")?.lastActivityAt == at)

        // Reading the thread clears its count.
        store.setRead(botId: "g1", seq: 3, unread: 0)
        #expect(store.group("g1")?.unreadCount == 0)

        // The stand-in lets a bot's thread views show the group.
        let standIn = store.standIn(for: try #require(store.group("g1")))
        #expect(standIn.id == "g1" && standIn.threadId == "tg1" && standIn.name == "Trip to Lisbon" && standIn.status.state == .thinking)
        #expect(store.thread(for: try #require(store.group("g1"))).threadId == "tg1")

        store.apply(.groupDeleted(id: "g1"))
        #expect(store.groups.isEmpty && store.group("g1") == nil)
    }

    @Test @MainActor func snapshotKeepsGroupsAndReadsOldCaches() throws {
        let store = Fixtures.store()
        store.apply(.groupUpdated(try group()))
        let data = try AcornJSON.encoder.encode(store.snapshot)
        let back = try AcornJSON.decoder.decode(AcornStore.Snapshot.self, from: data)
        #expect(back.groups?.map(\.id) == ["g1"])
        // A cache from before groups.
        let old = try AcornJSON.decoder.decode(AcornStore.Snapshot.self, from: Data(#"{"bots":[],"approvals":[],"notifications":[],"routines":[],"brains":{"agents":[],"providers":[]}}"#.utf8))
        let fresh = Fixtures.store()
        fresh.restore(old)
        #expect(fresh.groups.isEmpty)
    }

    @Test func groupLinks() {
        #expect(DeepLink(url: URL(string: "acorn://group/g1")!) == .group("g1"))
        let link = DeepLink.group("g1", item: "i9")
        #expect(link.url.absoluteString == "acorn://group/g1?item=i9")
        #expect(DeepLink(url: link.url) == link)
    }

    // MARK: Notifications

    func ctx(focused: String? = nil) -> NotificationPolicy.Context {
        NotificationPolicy.Context(now: NotificationPolicyTests.now, focusedBotId: focused,
                                   botName: { ["b1": "Pip", "b2": "Scout"][$0] },
                                   botIdForThread: { ["t1": "b1"][$0] },
                                   groupForThread: { $0 == "tg" ? .init(id: "g1", name: "Trip") : nil })
    }

    func groupTurn(_ p: inout NotificationPolicy, bot: String = "b2", turn: String = "gt1", answer: String, c: NotificationPolicy.Context) -> [NotificationPolicy.Action] {
        _ = p.handle(.turnStarted(TurnEvent(threadId: "tg", botId: bot, turnId: turn, trigger: "group")), c)
        _ = p.handle(.itemCreated(Item(id: "a-" + turn, threadId: "tg", seq: 2, turnId: turn, kind: .assistantMessage,
                                       author: Author(type: .bot, id: bot), createdAt: NotificationPolicyTests.now, status: .done, text: answer)), c)
        return p.handle(.turnCompleted(TurnEvent(threadId: "tg", botId: bot, turnId: turn, trigger: "group", status: "completed")), c)
    }

    func posts(_ actions: [NotificationPolicy.Action]) -> [LocalAlert] {
        actions.compactMap { if case .post(let a) = $0 { return a } else { return nil } }
    }

    @Test func memberAnswerNotifiesAsTheGroup() {
        var p = NotificationPolicy()
        let a = posts(groupTurn(&p, answer: "Flights are cheap.", c: ctx()))
        #expect(a.count == 1)
        #expect(a.first?.title == "Scout in Trip")
        #expect(a.first?.botId == "g1")
        #expect(a.first?.link == .group("g1", item: "a-gt1"))
    }

    @Test func openGroupIsQuiet() {
        var p = NotificationPolicy()
        #expect(posts(groupTurn(&p, answer: "Flights are cheap.", c: ctx(focused: "g1"))).isEmpty)
        // The member's own thread being open does not hide the group's news.
        var q = NotificationPolicy()
        #expect(posts(groupTurn(&q, answer: "Flights are cheap.", c: ctx(focused: "b2"))).count == 1)
    }

    @Test func approvalInAGroupNamesIt() throws {
        var p = NotificationPolicy()
        let json: [String: Any] = ["id": "ap1", "botId": "b2", "threadId": "tg", "itemId": "it1", "turnId": "gt1", "title": "Run a command",
                                   "kind": "execute", "risk": "low", "options": [], "state": "pending", "createdAt": RFC3339.format(NotificationPolicyTests.now)]
        let a = try AcornJSON.decoder.decode(ApprovalRequest.self, from: JSONSerialization.data(withJSONObject: json))
        let alert = posts(p.handle(.approvalRequested(a), ctx())).first
        #expect(alert?.title == "Scout in Trip needs your OK")
        #expect(alert?.botId == "g1")
        #expect(alert?.link == .approval("ap1"))
    }
}
