import Foundation
import Testing
@testable import AcornKit
import AcornFixtures

@Suite("Inbox order")
struct InboxDigestTests {
    static let utc: Calendar = { var c = Calendar(identifier: .gregorian); c.timeZone = TimeZone(identifier: "UTC")!; return c }()

    func note(_ id: String, _ title: String, at time: String, bot: String? = "b1", read: Bool = true) throws -> AcornNotification {
        var json: [String: Any] = ["id": id, "title": title, "body": "", "createdAt": time, "read": read]
        if let bot { json["botId"] = bot }
        return try AcornJSON.decoder.decode(AcornNotification.self, from: JSONSerialization.data(withJSONObject: json))
    }

    @Test func newNotesComeFirstWhateverTheirDay() throws {
        let d = InboxDigest([try note("a", "Old", at: "2026-12-20T08:00:00Z", read: false),
                             try note("b", "Late", at: "2026-12-21T08:00:00Z")], calendar: Self.utc)
        #expect(d.new.map(\.newest.id) == ["a"])
        #expect(d.earlier.flatMap(\.stacks).map(\.newest.id) == ["b"])
    }

    @Test func runsOfOneDayStackNewestFirst() throws {
        let d = InboxDigest([try note("1", "Check-in", at: "2026-12-21T17:45:00Z"), try note("x", "Weather", at: "2026-12-21T19:00:00Z"),
                             try note("2", "Check-in", at: "2026-12-21T20:30:00Z"), try note("3", "Check-in", at: "2026-12-21T22:30:00Z"),
                             try note("0", "Check-in", at: "2026-12-20T22:30:00Z")], calendar: Self.utc)
        #expect(d.earlier.map { $0.stacks.map { $0.notes.map(\.id) } } == [[["3", "2", "1"], ["x"]], [["0"]]])
    }

    @Test func sameTitleFromAnotherBotStaysApart() throws {
        let d = InboxDigest([try note("1", "Report", at: "2026-12-21T08:00:00Z", bot: "b1"), try note("2", "Report", at: "2026-12-21T09:00:00Z", bot: "b2"),
                             try note("3", "Report", at: "2026-12-21T10:00:00Z", bot: nil)], calendar: Self.utc)
        #expect(d.earlier[0].stacks.count == 3)
    }

    @Test func aStackKeepsItsIdWhenANewerNoteJoins() throws {
        let first = try note("1", "Check-in", at: "2026-12-21T08:00:00Z", read: false)
        let before = InboxDigest([first], calendar: Self.utc)
        let after = InboxDigest([first, try note("2", "Check-in", at: "2026-12-22T08:00:00Z", read: false)], calendar: Self.utc)
        #expect(before.new.map(\.id) == after.new.map(\.id))
        #expect(after.new[0].unreadIds == ["2", "1"])
    }

    @Test func nothingGivesNothing() {
        let d = InboxDigest([])
        #expect(d.new.isEmpty && d.earlier.isEmpty)
    }
}

/// Keeps what was posted; answers from the fixtures.
private actor Posted {
    var bodies: [String: [[String: Any]]] = [:]
    func add(_ path: String, _ body: Data?) {
        let json = body.flatMap { try? JSONSerialization.jsonObject(with: $0) as? [String: Any] } ?? [:]
        bodies[path, default: []].append(json)
    }
    func strings(_ path: String, _ key: String) -> [String] {
        (bodies[path] ?? []).flatMap { body in (body[key] as? [String]) ?? (body[key] as? String).map { [$0] } ?? [] }
    }
    func reply(_ path: String) -> [String: String] {
        (bodies[path]?.last?["replyTo"] as? [String: Any])?.compactMapValues { $0 as? String } ?? [:]
    }
}

nonisolated private struct RecordingTransport: HTTPTransport {
    let posted: Posted
    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        if request.httpMethod == "POST" { await posted.add(request.url!.lastPathComponent, request.httpBody) }
        // Two items of routine runs: one in the bot's own thread, one in a group.
        let threads = ["/api/items/run1": "thr_pip", "/api/items/run2": "thr_group"]
        if let thread = threads[request.url!.path] {
            return (Data(#"{"id":"run","threadId":"\#(thread)","seq":1,"kind":"routine_run","author":{"type":"system"},"createdAt":"2026-12-21T08:00:00Z","updatedAt":"2026-12-21T08:00:00Z","status":"done","data":{}}"#.utf8),
                    HTTPURLResponse(url: request.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!)
        }
        return try await QueuedEchoTransport().send(request)
    }
}

@Suite("Replies from the inbox")
@MainActor
struct InboxReplyTests {
    func note(item: String?, bot: String = "bot_pip") throws -> AcornNotification {
        var json: [String: Any] = ["id": "n1", "botId": bot, "title": "Check-in", "body": "1. **What did you do?**", "createdAt": "2026-12-21T08:00:00Z", "read": false]
        if let item { json["itemId"] = item }
        return try AcornJSON.decoder.decode(AcornNotification.self, from: JSONSerialization.data(withJSONObject: json))
    }

    @Test func aRoutineNoteIsQuotedAndTheEntrySettled() async throws {
        let posted = Posted()
        let store = AcornStore(account: Fixtures.account, transport: RecordingTransport(posted: posted))
        await store.refreshAll()
        try await store.reply(to: note(item: "run1"), text: "A lot", settling: ["n1", "n0"])
        await store.outbox.flush()
        #expect(await posted.strings("messages", "text") == ["A lot"])
        let ref = await posted.reply("messages")
        #expect(ref["itemId"] == "run1")
        #expect(ref["quote"] == "1. What did you do?")
        #expect(await posted.strings("read", "ids") == ["n1", "n0"])
    }

    /// Nothing to point at: no item, one of a group's thread, one the server does not have.
    @Test(arguments: [nil, "run2", "gone"]) func aNoteWithoutAMessageIsNamedInTheReply(item: String?) async throws {
        let posted = Posted()
        let store = AcornStore(account: Fixtures.account, transport: RecordingTransport(posted: posted))
        await store.refreshAll()
        try await store.reply(to: note(item: item), text: "A lot")
        await store.outbox.flush()
        #expect(await posted.strings("messages", "text") == ["> Check-in\n\nA lot"])
        #expect(await posted.strings("read", "ids") == ["n1"])
    }

    @Test func aDeletedBotGivesAnErrorAndSendsNothing() async throws {
        let posted = Posted()
        let store = AcornStore(account: Fixtures.account, transport: RecordingTransport(posted: posted))
        await store.refreshAll()
        await #expect(throws: AcornError.self) { try await store.reply(to: note(item: "x", bot: "gone"), text: "Hi") }
        #expect(await posted.strings("messages", "text").isEmpty)
    }
}

@Suite("Notes read in their chat")
@MainActor
struct NotesReadInChatTests {
    func note(_ id: String, bot: String, item: String? = nil, snoozedUntil: String? = nil) throws -> AcornNotification {
        var json: [String: Any] = ["id": id, "botId": bot, "title": "News", "body": "", "createdAt": "2026-12-21T08:00:00Z", "read": false]
        if let item { json["itemId"] = item }
        if let snoozedUntil { json["snoozedUntil"] = snoozedUntil }
        return try AcornJSON.decoder.decode(AcornNotification.self, from: JSONSerialization.data(withJSONObject: json))
    }

    func unread(_ store: AcornStore) -> Set<String> { Set(store.notifications.filter { !$0.read }.map(\.id)) }

    @Test func openingTheBotsChatReadsItsNotes() async throws {
        let posted = Posted()
        let store = AcornStore(account: Fixtures.account, transport: RecordingTransport(posted: posted))
        await store.refreshAll()
        #expect(unread(store) == ["ntf_1"])
        let fern = try #require(store.bot("bot_fern"))
        await store.readNotes(seenIn: store.thread(for: fern))?.value
        #expect(unread(store).isEmpty)
        #expect(await posted.strings("read", "ids") == ["ntf_1"])
        #expect(store.inboxCount == store.pendingApprovals.count)
    }

    @Test func anotherChatLeavesThemAlone() async throws {
        let posted = Posted()
        let store = AcornStore(account: Fixtures.account, transport: RecordingTransport(posted: posted))
        await store.refreshAll()
        let pip = try #require(store.bot("bot_pip"))
        #expect(store.readNotes(seenIn: store.thread(for: pip)) == nil)
        #expect(unread(store) == ["ntf_1"])
    }

    @Test func aNoteAboutAnItemIsReadWhereThatItemIs() async throws {
        let posted = Posted()
        let store = AcornStore(account: Fixtures.account, transport: RecordingTransport(posted: posted))
        await store.refreshAll()
        store.replaceNotification(try note("n_item", bot: "bot_fern", item: "itm_pip_001"))
        let thread = store.thread(for: try #require(store.bot("bot_pip")))
        await thread.loadInitial()
        await store.readNotes(seenIn: thread)?.value
        #expect(unread(store) == ["ntf_1"])
        #expect(await posted.strings("read", "ids") == ["n_item"])
    }

    @Test func aSnoozedNoteWaitsForItsTime() async throws {
        let posted = Posted()
        let store = AcornStore(account: Fixtures.account, transport: RecordingTransport(posted: posted))
        await store.refreshAll()
        store.replaceNotification(try note("n_later", bot: "bot_fern", snoozedUntil: "2999-01-01T00:00:00Z"))
        await store.readNotes(seenIn: store.thread(for: try #require(store.bot("bot_fern"))))?.value
        #expect(unread(store) == ["n_later"])
    }
}
