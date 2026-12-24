import Foundation
import Testing
@testable import AcornKit
import AcornFixtures

@Suite("Arranged bot list")
struct ChatListTests {
    static let now = Date(timeIntervalSince1970: 1_800_000_000)

    func bot(_ id: String, unread: Int = 0) throws -> ChatEntry {
        var b = try AcornJSON.decoder.decode([Bot].self, from: Fixtures.data("bots"))[0]
        b.id = id; b.name = id; b.threadId = "t-" + id; b.unreadCount = unread
        return .bot(b)
    }

    func ids(_ l: ChatLayout, _ kind: ChatLayout.Kind) -> [String] { l.parts.first { $0.kind == kind }?.entries.map(\.id) ?? [] }

    @Test func partsAndOrder() throws {
        let chats = try ["a", "b", "c", "d", "e", "f"].map { try bot($0) }
        let list = ChatList(pins: ["c", "a", "gone"], sections: [ChatSection(id: "s1", name: "Work", folded: true), ChatSection(id: "s2", name: "Home")],
                            chats: ["b": ChatPlace(sectionId: "s1"), "d": ChatPlace(hidden: true), "e": ChatPlace(snoozedUntil: Self.now + 60),
                                    "f": ChatPlace(sectionId: "removed")])
        let l = ChatLayout(chats: chats, list: list, now: Self.now)
        #expect(l.parts.map(\.kind) == [.pinned, .section("s1"), .section("s2"), .rest, .snoozed, .hidden])
        #expect(ids(l, .pinned) == ["c", "a"])
        #expect(ids(l, .section("s1")) == ["b"])
        #expect(ids(l, .rest) == ["f"])
        // Folded parts have no numbers.
        #expect(l.visible.map(\.id) == ["c", "a", "f"])
        #expect(ChatLayout(chats: chats, list: list, now: Self.now, showsSnoozed: true).visible.map(\.id) == ["c", "a", "f", "e"])
        // The snooze is over.
        #expect(ids(ChatLayout(chats: chats, list: list, now: Self.now + 61), .rest) == ["e", "f"])
    }

    @Test func approvalsShowInASnooze() throws {
        let list = ChatList(pins: ["a"], chats: ["a": ChatPlace(snoozedUntil: Self.now + 60)])
        let l = ChatLayout(chats: [try bot("a"), try bot("b")], list: list, now: Self.now, needsUser: ["a"])
        #expect(ids(l, .pinned) == ["a"])
        #expect(ids(l, .snoozed).isEmpty)
    }

    @Test func unreadOnly() throws {
        let chats = [try bot("a"), try bot("b", unread: 2), try bot("c"), try bot("d"), try bot("e", unread: 1)]
        let list = ChatList(sections: [ChatSection(id: "s", name: "Work", folded: true), ChatSection(id: "empty", name: "Empty")],
                            chats: ["b": ChatPlace(sectionId: "s"), "e": ChatPlace(hidden: true)])
        let l = ChatLayout(chats: chats, list: list, now: Self.now, needsUser: ["d"], unreadOnly: true, keep: ["c"])
        // A folded section opens, so that what is unread is seen; the open chat and approvals stay.
        #expect(l.visible.map(\.id) == ["b", "c", "d"])
        #expect(!l.parts.contains { $0.kind == .section("empty") })
    }

    @Test func orderStandsStill() throws {
        let a = try bot("a"), b = try bot("b"), c = try bot("c")
        let held = ChatLayout(chats: [a, b], list: ChatList(), now: Self.now)
        let now = ChatLayout(chats: [c, b, a], list: ChatList(), now: Self.now).ordered(like: held)
        #expect(now.visible.map(\.id) == ["a", "b", "c"])
    }

    @Test func patchSaysNullOnlyWhenAsked() throws {
        func json(_ p: ChatPlacePatch) throws -> String { String(decoding: try AcornJSON.encoder.encode(p), as: UTF8.self) }
        #expect(try json(ChatPlacePatch(pinned: true)) == #"{"pinned":true}"#)
        #expect(try json(ChatPlacePatch(snoozedUntil: .some(nil))) == #"{"snoozedUntil":null}"#)
        #expect(try json(ChatPlacePatch(sectionId: .some(nil))) == #"{"sectionId":null}"#)
    }

    @Test func patchShowsAtOnce() {
        var l = ChatList(pins: ["a"], sections: [ChatSection(id: "s", name: "Work")])
        l = ChatPlacePatch(sectionId: .some("s")).applied(to: l, id: "a")
        #expect(l.pins.isEmpty && l.place("a").sectionId == "s")
        l = ChatPlacePatch(hidden: true).applied(to: l, id: "a")
        l = ChatPlacePatch(pinned: true).applied(to: l, id: "a")
        #expect(l.pins == ["a"] && !l.place("a").hidden)
    }

    @Test func snoozeTimes() throws {
        var cal = Calendar(identifier: .gregorian)
        cal.timeZone = try #require(TimeZone(identifier: "Europe/Berlin"))
        func at(_ day: Int, _ hour: Int) throws -> Date { try #require(cal.date(from: DateComponents(year: 2026, month: 12, day: day, hour: hour))) }
        // Tuesday 22 December, 10:00.
        let tuesday = SnoozeChoice.offered(at: try at(22, 10), calendar: cal)
        #expect(tuesday.map(\.choice) == [.hour, .tonight, .tomorrow, .monday])
        #expect(tuesday.map(\.date) == [try at(22, 11), try at(22, 18), try at(23, 9), try at(28, 9)])
        // In the evening there is no "tonight", on Sunday "Monday" is tomorrow.
        #expect(SnoozeChoice.offered(at: try at(27, 20), calendar: cal).map(\.choice) == [.hour, .tomorrow])
        // On a Monday it is the next one.
        #expect(SnoozeChoice.monday.date(from: try at(28, 10), calendar: cal) == cal.date(from: DateComponents(year: 2027, month: 1, day: 4, hour: 9)))
    }

    @Test func eventsDecode() throws {
        func event(_ s: String) throws -> ServerEvent { try AcornJSON.decoder.decode(EventEnvelope.self, from: Data(s.utf8)).event }
        guard case .chatListUpdated(let l) = try event(#"{"type":"chat_list.updated","seq":1,"data":{"pins":["a"],"sections":[],"chats":{"a":{"muted":true}}}}"#) else {
            Issue.record("no list"); return
        }
        #expect(l.isPinned("a") && l.place("a").muted && !l.place("b").muted)
        #expect(try event(#"{"type":"notification.deleted","seq":1,"data":{"id":"n"}}"#) == .notificationDeleted(id: "n"))
        #expect(try event(#"{"type":"deleted.changed","seq":1,"data":{}}"#) == .deletedChanged)
    }

    /// A kind of deleted thing this app does not know must not lose the list.
    @Test func deletedThingsDecode() throws {
        let json = #"[{"kind":"bot","id":"b","name":"Ada","detail":"@ada","deletedAt":"2026-12-01T10:00:00Z","purgeAt":null},{"kind":"later","id":"x","name":"X","detail":"","deletedAt":"2026-12-01T10:00:00Z"}]"#
        let list = try AcornJSON.decoder.decode([DeletedThing].self, from: Data(json.utf8))
        #expect(list.map(\.kind) == [.bot, .unknown] && list[0].purgeAt == nil)
    }
}

@Suite("Notes, mute and snooze in notifications")
struct QuietPolicyTests {
    static let now = ChatListTests.now

    func ctx(muted: Bool = false, snoozed: Bool = false, unread: Int = 0) -> NotificationPolicy.Context {
        var c = NotificationPolicy.Context(now: Self.now, botName: { _ in "Pip" }, botIdForThread: { _ in "b" })
        c.isMuted = { _ in muted }
        c.isSnoozed = { _ in snoozed }
        c.unread = { _ in unread }
        c.chatName = { _ in "Pip" }
        return c
    }

    func note(returned: Date? = nil, snoozed: Date? = nil, created: Date = now) -> AcornNotification {
        AcornNotification(id: "n", botId: "b", title: "Report", body: "Ready", itemId: nil, createdAt: created, read: false, snoozedUntil: snoozed, returnedAt: returned)
    }

    func approval() throws -> ApprovalRequest {
        let json: [String: Any] = ["id": "a", "botId": "b", "threadId": "t", "itemId": "i", "turnId": "u", "title": "Run", "kind": "execute", "risk": "low", "options": [],
                                   "state": "pending", "createdAt": RFC3339.format(Self.now)]
        return try AcornJSON.decoder.decode(ApprovalRequest.self, from: JSONSerialization.data(withJSONObject: json))
    }

    func posts(_ a: [NotificationPolicy.Action]) -> [LocalAlert] { a.compactMap { if case .post(let x) = $0 { x } else { nil } } }

    @Test func snoozedLetsApprovalsThrough() throws {
        var p = NotificationPolicy()
        #expect(posts(p.handle(.notification(note()), ctx(snoozed: true))).isEmpty)
        #expect(posts(p.handle(.approvalRequested(try approval()), ctx(snoozed: true))).count == 1)
        #expect(posts(p.handle(.approvalRequested(try approval()), ctx(muted: true))).isEmpty)
    }

    @Test func snoozedNoteComesBackOnce() {
        var p = NotificationPolicy()
        #expect(posts(p.handle(.notification(note()), ctx())).count == 1)
        #expect(p.handle(.notificationUpdated(note(snoozed: Self.now + 60)), ctx()) == [.remove(["note.n"])])
        let back = note(returned: Self.now, created: Self.now - 9000)
        #expect(posts(p.handle(.notificationUpdated(back), ctx())).map(\.id) == ["note.n"])
        #expect(p.handle(.notificationUpdated(back), ctx()).isEmpty)
    }

    @Test func endOfASnoozeIsToldWhenMessagesWait() {
        let list = ChatList(chats: ["b": ChatPlace(returnedAt: Self.now)])
        var p = NotificationPolicy()
        #expect(p.handle(.chatListUpdated(list), ctx(unread: 0)).isEmpty)
        #expect(posts(p.handle(.chatListUpdated(list), ctx(unread: 2))).first?.body == "Back from snooze with 2 unread messages")
        #expect(p.handle(.chatListUpdated(list), ctx(unread: 2)).isEmpty)
        // An old one, in a list that changed for another reason.
        #expect(p.handle(.chatListUpdated(ChatList(chats: ["c": ChatPlace(returnedAt: Self.now - 600)])), ctx(unread: 2)).isEmpty)
    }
}
