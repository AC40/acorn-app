import Testing
import Foundation
@testable import AcornKit
import AcornFixtures

/// A server that can be away, refuse, or lose its answer.
nonisolated final class ShakyServer: HTTPTransport, @unchecked Sendable {
    enum Mode { case up, away, stopping, refuse, loseAnswer }
    private let lock = NSLock()
    private var _mode = Mode.up
    private var _got: [[String: Any]] = []
    private var _tasks: [[String: Any]] = []
    private var _uploads = 0
    var mode: Mode {
        get { lock.withLock { _mode } }
        set { lock.withLock { _mode = newValue } }
    }
    /// The messages the server has taken, each `clientId` once.
    var texts: [String] { lock.withLock { _got.map { $0["text"] as? String ?? "" } } }
    var bodies: [[String: Any]] { lock.withLock { _got } }
    var tasks: [[String: Any]] { lock.withLock { _tasks } }
    var uploads: Int { lock.withLock { _uploads } }

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        let url = request.url!
        let mode = mode
        if mode == .away { throw URLError(.cannotConnectToHost) }
        if url.path == "/api/uploads" {
            let n = lock.withLock { _uploads += 1; return _uploads }
            return try reply(url, ["id": "up-\(n)", "name": "a.txt", "mimeType": "text/plain", "size": 3, "url": "/api/uploads/up-\(n)"])
        }
        if request.httpMethod == "POST", url.path == "/api/tasks" {
            let sent = try JSONSerialization.jsonObject(with: request.httpBody!) as! [String: Any]
            if mode == .refuse {
                return try reply(url, ["error": ["code": "invalid_input", "message": "No.", "hint": "Change it."]], status: 400)
            }
            let n = lock.withLock { _tasks.append(sent); return _tasks.count }
            return try reply(url, ["id": "task-\(n)", "botId": sent["botId"] ?? "scout", "threadId": "task-thread-\(n)",
                                   "kind": "agent", "title": sent["title"] ?? "Task", "prompt": sent["prompt"] ?? "",
                                   "state": "queued", "createdAt": "2026-12-23T10:00:00Z", "updatedAt": "2026-12-23T10:00:00Z"], status: 201)
        }
        guard request.httpMethod == "POST", url.path.hasSuffix("/messages") || url.path.hasSuffix("/side") else { return try await FixtureTransport().send(request) }
        let sent = try JSONSerialization.jsonObject(with: request.httpBody!) as! [String: Any]
        if mode == .refuse {
            return try reply(url, ["error": ["code": "invalid_input", "message": "No.", "hint": "Change it."]], status: 400)
        }
        if mode == .stopping {
            return try reply(url, ["error": ["code": "stopping", "message": "The server is stopping."]], status: 503)
        }
        let seq = lock.withLock {
            if !_got.contains(where: { $0["clientId"] as? String == sent["clientId"] as? String }) { _got.append(sent) }
            return 9000 + _got.count
        }
        if mode == .loseAnswer {
            self.mode = .up
            throw URLError(.networkConnectionLost)
        }
        let side = url.path.hasSuffix("/side")
        let item: [String: Any] = ["id": "srv-\(sent["clientId"]!)", "threadId": side ? "side-1" : url.pathComponents[3], "seq": seq, "kind": "user_message",
                               "author": ["type": "user"], "createdAt": "2026-12-18T12:00:00Z", "updatedAt": "2026-12-18T12:00:00Z",
                               "status": "queued", "text": sent["text"] ?? "",
                               "data": ["attachments": [], "voice": false, "clientId": sent["clientId"] ?? ""]]
        guard side else { return try reply(url, item) }
        return try reply(url, ["item": item, "side": ["id": "s1", "botId": url.pathComponents[3], "threadId": "side-1", "createdAt": "2026-12-18T12:00:00Z",
                                                      "status": ["state": "idle", "queue": []]]], status: 201)
    }

    private func reply(_ url: URL, _ json: [String: Any], status: Int = 200) throws -> (Data, HTTPURLResponse) {
        (try JSONSerialization.data(withJSONObject: json),
         HTTPURLResponse(url: url, statusCode: status, httpVersion: "HTTP/1.1", headerFields: ["Content-Type": "application/json"])!)
    }
}

@Suite("Outbox")
@MainActor
struct OutboxTests {
    let server = ShakyServer()
    let folder = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString).appendingPathComponent(Outbox.folderName)

    private func open() async throws -> (AcornStore, ThreadStore) {
        let mode = server.mode
        server.mode = .up
        let store = AcornStore(account: Fixtures.account, transport: server)
        store.outboxDirectory = folder
        store.outbox.backoff.base = 0.05
        await store.refreshAll()
        let thread = store.thread(for: try #require(store.bot("scout")))
        await thread.loadInitial()
        server.mode = mode
        return (store, thread)
    }

    private func stage(_ thread: ThreadStore, _ id: String) -> LocalSend.Stage? {
        guard case .userMessage(let d)? = thread.items.first(where: { $0.clientId == id })?.payload else { return nil }
        return d.local?.stage
    }

    @Test func sends() async throws {
        let (store, thread) = try await open()
        let m = try thread.post(MessageDraft(text: " hello "))
        #expect(stage(thread, m.id) == .sending)
        try await until("sent") { store.outbox.messages.isEmpty }
        #expect(server.texts == ["hello"])
        #expect(thread.items.filter { $0.clientId == m.id }.map(\.id) == ["srv-\(m.id)"])
        #expect(try FileManager.default.contentsOfDirectory(atPath: folder.path).filter { $0.hasSuffix(".json") }.isEmpty)
    }

    /// Written while the server is away: they wait, survive a restart and
    /// go out once each, in order.
    @Test func waitsAndSurvivesARestart() async throws {
        server.mode = .away
        var (store, thread) = try await open()
        store.outbox.backoff.base = 60
        for t in ["one", "two", "three"] { try thread.post(MessageDraft(text: t)) }
        // The files keep milliseconds: the times must differ by more than that.
        let times = store.outbox.messages.map(\.createdAt)
        #expect(zip(times, times.dropFirst()).allSatisfy { $1.timeIntervalSince($0) > 0.001 })
        try await until("all wait") { store.outbox.messages.allSatisfy { $0.send.stage == .waiting } }
        #expect(thread.items.suffix(3).map(\.text) == ["one", "two", "three"])
        #expect(thread.queued.allSatisfy { !$0.isLocal })
        store.stop()

        (store, thread) = try await open()
        #expect(thread.items.suffix(3).map(\.text) == ["one", "two", "three"])
        #expect(server.texts.isEmpty)
        server.mode = .up
        store.outbox.wake()
        try await until("sent") { store.outbox.messages.isEmpty }
        #expect(server.texts == ["one", "two", "three"])
        #expect(!thread.items.contains { $0.isLocal })
    }

    /// Questions on the side wait too. The first one opens the side thread,
    /// and the others follow it there.
    @Test func sideQuestionsWait() async throws {
        server.mode = .away
        var (store, _) = try await open()
        store.outbox.backoff.base = 60
        let bot = try #require(store.bot("scout"))
        let quote = MessageQuote(file: QuotedFile(root: "shared", path: "/a.txt", fromLine: 1, toLine: 1), text: "a")
        try store.thread(for: store.side(of: bot.id)).post(MessageDraft(text: "one", quotes: [DraftQuote(quote)]))
        try store.thread(for: store.side(of: bot.id)).post(MessageDraft(text: "two"))
        try await until("both wait") { store.outbox.messages.allSatisfy { $0.send.stage == .waiting } }
        store.stop()

        (store, _) = try await open()
        let draft = store.thread(for: store.side(of: bot.id))
        #expect(draft.items.map(\.text) == ["one", "two"])
        server.mode = .up
        store.outbox.wake()
        try await until("sent") { store.outbox.messages.isEmpty }
        #expect(server.texts == ["one", "two"])
        #expect((server.bodies[0]["quotes"] as? [Any])?.count == 1)
        #expect(draft.items.isEmpty)
        #expect(store.side(of: bot.id).threadId == "side-1")
        #expect(store.thread(for: store.side(of: bot.id)).items.map(\.text) == ["one", "two"])
    }

    /// The server is tried again without any event that says it is back.
    @Test func triesAgainByItself() async throws {
        server.mode = .away
        let (store, thread) = try await open()
        try thread.post(MessageDraft(text: "later"))
        try await until("waits") { store.outbox.messages.first?.send.stage == .waiting }
        server.mode = .up
        try await until("sent") { store.outbox.messages.isEmpty }
        #expect(server.texts == ["later"])
    }

    /// A server that stops: the message waits without an error, also while
    /// nobody answers, and goes out once.
    @Test func waitsForAServerThatStops() async throws {
        server.mode = .stopping
        let (store, thread) = try await open()
        let m = try thread.post(MessageDraft(text: "after the restart"))
        try await until("waits") { stage(thread, m.id) == .waiting }
        server.mode = .away
        #expect(store.lastError == nil && server.texts.isEmpty)
        server.mode = .up
        try await until("sent") { store.outbox.messages.isEmpty }
        #expect(server.texts == ["after the restart"])
        #expect(store.lastError == nil)
    }

    /// The server took it, but the answer was lost: the repeat has the same
    /// id, so there is one message.
    @Test func lostAnswerSendsOnce() async throws {
        let (store, thread) = try await open()
        server.mode = .loseAnswer
        let m = try thread.post(MessageDraft(text: "once"))
        try await until("sent") { store.outbox.messages.isEmpty }
        #expect(server.texts == ["once"])
        #expect(server.bodies.first?["clientId"] as? String == m.id)
        #expect(thread.items.filter { $0.clientId == m.id }.count == 1)
    }

    /// A refused message stays with everything in it, lets the next one
    /// pass, and can be sent again, changed or deleted.
    @Test func refusedLosesNothing() async throws {
        let (store, thread) = try await open()
        let quoted = try #require(thread.items.first { $0.kind == .assistantMessage })
        let file = try store.outbox.add(name: "a.txt", mimeType: "text/plain", data: Data("abc".utf8))
        let draft = MessageDraft(text: "@scout look", mentions: [Mention(kind: .bot, id: "b", label: "scout")], files: [file],
                                 replyTo: ReplyRef(item: quoted))
        server.mode = .refuse
        let m = try thread.post(draft)
        try await until("refused") { store.outbox.messages.first?.send.stage == .failed }
        #expect(store.outbox.messages.first?.send.message == "No.")
        #expect(stage(thread, m.id) == .failed)
        server.mode = .up
        try thread.post(MessageDraft(text: "next"))
        try await until("the next one passes") { server.texts == ["next"] && store.outbox.messages.count == 1 }
        #expect(store.outbox.messages.map(\.id) == [m.id])

        store.outbox.resend(m.id)
        try await until("sent") { store.outbox.messages.isEmpty }
        let body = try #require(server.bodies.last)
        #expect(body["text"] as? String == "@scout look")
        #expect((body["attachments"] as? [[String: Any]])?.count == 1)
        #expect((body["mentions"] as? [Any])?.count == 1)
        #expect((body["replyTo"] as? [String: Any])?["itemId"] as? String == quoted.id)
        #expect(server.uploads == 1)

        server.mode = .refuse
        let again = try thread.post(draft)
        try await until("refused again") { store.outbox.messages.first?.send.stage == .failed }
        let back = try #require(store.outbox.take(again.id))
        #expect(back.text == draft.text && back.mentions == draft.mentions && back.replyTo == draft.replyTo && back.files.count == 1)
        #expect(!thread.items.contains { $0.clientId == again.id })
    }

    /// A message that cannot be kept is not taken: it stays in the field.
    @Test func aFullDiskIsSaid() async throws {
        let (store, _) = try await open()
        let file = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try Data().write(to: file)
        let other = AcornStore(account: Fixtures.account, transport: server)
        other.outboxDirectory = file.appendingPathComponent(Outbox.folderName) // a file is no folder
        let thread = other.thread(for: try #require(store.bot("scout")))
        #expect(throws: (any Error).self) { try thread.post(MessageDraft(text: "hello")) }
        #expect(other.outbox.messages.isEmpty && thread.items.isEmpty && server.texts.isEmpty)
    }

    /// The server went back to a backup: a message it never took still shows.
    @Test func aRefusedMessageOutlivesARestoredBackup() async throws {
        let (store, thread) = try await open()
        store.apply(.hello(HelloEvent(deviceId: "d", eventSeq: 1, restoreId: nil)))
        server.mode = .refuse
        let m = try thread.post(MessageDraft(text: "hello"))
        try await until("refused") { stage(thread, m.id) == .failed }
        store.apply(.hello(HelloEvent(deviceId: "d", eventSeq: 1, restoreId: "r1")))
        #expect(thread.items.map(\.clientId) == [m.id])
        try await until("loaded again") { thread.loaded }
        #expect(stage(thread, m.id) == .failed)
    }

    /// Sent while a file uploads: it waits for the file, and the file is
    /// uploaded once.
    @Test func waitsForItsFiles() async throws {
        let (store, thread) = try await open()
        let file = try store.outbox.add(name: "a.txt", mimeType: "text/plain", data: Data("abc".utf8))
        async let early = store.outbox.upload(file)
        let m = try thread.post(MessageDraft(text: "with file", files: [file]))
        #expect(stage(thread, m.id) == .uploading)
        _ = try await early
        try await until("sent") { store.outbox.messages.isEmpty }
        #expect(server.uploads == 1)
        #expect((server.bodies.first?["attachments"] as? [[String: Any]])?.first?["id"] as? String == "up-1")
        #expect(store.outbox.data(of: file) == nil)
    }

    @Test func quotes() async throws {
        let (store, thread) = try await open()
        let item = try #require(thread.items.first { $0.kind == .assistantMessage })
        let part = MessageQuote(ReplyRef(item: item, quote: "a part"))
        // One part without a comment is a plain reply.
        try thread.post(MessageDraft(text: "why?", quotes: [DraftQuote(part)]))
        try await until("sent") { store.outbox.messages.isEmpty }
        #expect(server.bodies.last?["quotes"] == nil)
        #expect((server.bodies.last?["replyTo"] as? [String: Any])?["quote"] as? String == "a part")

        var commented = part
        commented.comment = " is it? "
        let lines = MessageQuote(file: QuotedFile(root: "shared", path: "/x/notes.md", fromLine: 4, toLine: 9), text: "line four")
        let draft = MessageDraft(text: "", quotes: [DraftQuote(commented), DraftQuote(lines)])
        #expect(draft.canSend)
        #expect(!MessageDraft(quotes: [DraftQuote(lines)]).canSend)
        try thread.post(draft)
        try await until("sent") { store.outbox.messages.isEmpty }
        let sent = try #require(server.bodies.last?["quotes"] as? [[String: Any]])
        #expect(sent.count == 2)
        #expect(sent[0]["comment"] as? String == "is it?")
        #expect((sent[1]["file"] as? [String: Any])?["fromLine"] as? Int == 4)
        #expect(lines.file?.lines == "lines 4–9")
    }

    @Test func draftsAddBelowEachOther() {
        let a = MessageDraft(text: "one", files: [DraftFile(name: "a", mimeType: "text/plain", size: 1)])
        let b = MessageDraft(text: "  ", files: [DraftFile(name: "b", mimeType: "text/plain", size: 1)])
        #expect(a.adding(MessageDraft()) == a && MessageDraft().adding(a) == a)
        let both = a.adding(b)
        #expect(both.text == "one" && both.files.map(\.name) == ["a", "b"])
    }

    /// Started without a server: the list is unknown, not empty, and the next
    /// load brings it.
    @Test func startsWithoutAServer() async throws {
        server.mode = .away
        let store = AcornStore(account: Fixtures.account, transport: server)
        var refreshed = 0
        store.onRefreshed = { refreshed += 1 }
        await store.refreshAll()
        #expect(!store.hasLoaded && store.bots.isEmpty && refreshed == 0)
        server.mode = .up
        await store.resync()
        #expect(store.hasLoaded && !store.bots.isEmpty && refreshed == 1)

        // A thread opened while the server is away loads when it is back.
        let thread = store.thread(for: try #require(store.bot("scout")))
        server.mode = .away
        await thread.loadInitial()
        #expect(!thread.loaded && thread.loadError != nil)
        server.mode = .up
        await store.resync()
        #expect(thread.loaded && thread.loadError == nil && !thread.items.isEmpty)
    }

    /// The system may end the app while something stands in the message
    /// field; what was sent does not come back.
    @Test func openDraftSurvivesARestart() async throws {
        let (store, thread) = try await open()
        let file = try store.outbox.add(name: "a.txt", mimeType: "text/plain", data: Data("abc".utf8))
        thread.draft = MessageDraft(text: "half a tho")
        thread.draft = MessageDraft(text: "half a thought", files: [file])
        let kept = folder.appendingPathComponent("drafts.json")
        try await until("the draft is kept") { (try? String(contentsOf: kept, encoding: .utf8))?.contains("half a thought") == true }

        let (again, same) = try await open()
        #expect(same.draft.text == "half a thought" && same.draft.files.map(\.id) == [file.id])
        again.outbox.removeLeftovers(keep: Array(again.openDrafts.drafts.values))
        #expect(again.outbox.data(of: file) != nil)
        #expect(again.outbox.messages.isEmpty)
        same.draft = MessageDraft()
        let (last, empty) = try await open()
        #expect(empty.draft.isEmpty && last.openDrafts.drafts.isEmpty)
    }

    /// Several quotes and comments of a server item, and an old item without.
    @Test func decodesQuotes() throws {
        let json = #"{"attachments":[],"voice":false,"quotes":[{"itemId":"x","seq":3,"author":{"type":"bot","id":"b","name":"Scout"},"excerpt":"e","quote":"q","comment":"c"},{"itemId":"","seq":0,"author":{"type":"system"},"excerpt":"l","quote":"l","file":{"root":"shared","path":"/a.md","name":"a.md","fromLine":2,"toLine":2}}]}"#
        let d = try AcornJSON.decoder.decode(UserMessageData.self, from: Data(json.utf8))
        #expect(d.quotes.count == 2 && d.quotes[0].comment == "c" && d.quotes[1].file?.lines == "line 2")
        #expect(try AcornJSON.decoder.decode(UserMessageData.self, from: Data("{}".utf8)).quotes.isEmpty)
    }
}
