import AcornFixtures
import Foundation
import Testing
@testable import AcornKit

private func space() -> SharedSpace { SharedSpace(root: FileManager.default.temporaryDirectory.appendingPathComponent("acorn-system-\(UUID().uuidString)")) }

@Suite("App lock policy")
struct AppLockPolicyTests {
    let start = Date(timeIntervalSince1970: 1_800_000_000)

    func locked(_ s: AppLockSettings, after seconds: Double, left: Bool = true, starting: Bool = false, uptime: Double? = nil) -> Bool {
        AppLockPolicy.needsUnlock(s, mark: AppLockMark(at: start, uptime: 1000, left: left), appIsStarting: starting,
                                  now: start + seconds, uptime: 1000 + (uptime ?? seconds))
    }

    @Test func offNeverLocks() { #expect(!locked(AppLockSettings(isOn: false), after: 1e6)) }

    @Test func locksAfterTheDelay() {
        let s = AppLockSettings(isOn: true, delay: .fiveMinutes)
        #expect(!locked(s, after: 299))
        #expect(locked(s, after: 300))
        #expect(locked(AppLockSettings(isOn: true, delay: .now), after: 0))
    }

    @Test func withoutAMarkItLocks() { #expect(AppLockPolicy.needsUnlock(AppLockSettings(isOn: true, delay: .hour), mark: nil)) }

    /// Setting the clock back, or a restart, must not open the lock.
    @Test func theClockCannotBeCheated() {
        let s = AppLockSettings(isOn: true, delay: .fiveMinutes)
        #expect(locked(s, after: -3600, uptime: 7200))
        #expect(locked(s, after: 60, uptime: 7200)) // clock set to one minute later
        #expect(locked(s, after: 60, uptime: -900)) // started again
    }

    /// In front, the mark is renewed; an old one is from an app that crashed.
    @Test func anAppInFrontIsOpenWhileItsMarkIsFresh() {
        let s = AppLockSettings(isOn: true, delay: .now)
        #expect(!locked(s, after: 40, left: false))
        #expect(locked(s, after: 95, left: false))
        #expect(locked(s, after: 1, left: false, starting: true))
    }

    @Test func anUnknownDelayIsNeverLonger() throws {
        let s = try AcornJSON.decoder.decode(AppLockSettings.self, from: Data(#"{"isOn":true,"delaySeconds":600}"#.utf8))
        #expect(s.delay == .fiveMinutes)
        #expect(s.hidesContent)
        #expect(s.hidesOutside)
    }

    @Test func settingsSurviveALostAppGroup() throws {
        let group = space().root, own = space().root
        SharedSpace(root: group, ownCopy: own).write(SharedSettings(lock: AppLockSettings(isOn: true)), to: .settings)
        #expect(SharedSpace(root: own, isShared: false).settings.lock.isOn)
        try FileManager.default.removeItem(at: group)
        #expect(SharedSpace(root: group, ownCopy: own).settings.lock.isOn)
    }
}

/// A made-up server that notes what it gets.
final class ScriptedServer: HTTPTransport, FileTransport, @unchecked Sendable {
    private let lock = NSLock()
    private var _calls: [String] = []
    private var _bodies: [Data] = []
    private var answers: [String: [(Int, String)]] = [:]
    private var _offline = false

    var calls: [String] { lock.withLock { _calls } }
    var bodies: [Data] { lock.withLock { _bodies } }
    var offline: Bool { get { lock.withLock { _offline } } set { lock.withLock { _offline = newValue } } }

    /// Answers of a path come in order; the last one stays.
    func on(_ call: String, _ status: Int = 200, _ body: String) { lock.withLock { answers[call, default: []].append((status, body)) } }

    private func answer(_ r: URLRequest, body: Data?) throws -> (Data, HTTPURLResponse) {
        let call = "\(r.httpMethod ?? "GET") \(r.url!.path)"
        let (status, text): (Int, String) = try lock.withLock {
            _calls.append(call)
            if let body { _bodies.append(body) }
            if _offline { throw URLError(.cannotConnectToHost) }
            guard var list = answers[call], let first = list.first else { return (404, "{}") }
            if list.count > 1 { list.removeFirst(); answers[call] = list }
            if first.0 == 0 { throw URLError(.networkConnectionLost) }
            return first
        }
        return (Data(text.utf8), HTTPURLResponse(url: r.url!, statusCode: status, httpVersion: nil, headerFields: nil)!)
    }

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) { try answer(request, body: request.httpBody) }
    func upload(_ request: URLRequest, file: URL, progress: @escaping @Sendable (Double) -> Void) async throws -> (Data, HTTPURLResponse) {
        progress(0.5)
        return try answer(request, body: try Data(contentsOf: file))
    }
}

private let account = ServerAccount(serverURL: URL(string: "http://box:7777")!, token: "t", deviceId: "d", serverName: "box")

private func item(_ id: String, seq: Int = 1, kind: String = "user_message", turn: String? = nil, status: String = "done", text: String = "", data: String = "{}") -> String {
    """
    {"id":"\(id)","threadId":"t1","seq":\(seq),"turnId":\(turn.map { "\"\($0)\"" } ?? "null"),"kind":"\(kind)","author":{"type":"user"},"createdAt":"2026-12-22T10:00:00Z","updatedAt":"2026-12-22T10:00:00Z","status":"\(status)","text":"\(text)","data":\(data)}
    """
}

@Suite("Shared items")
struct ShareOutboxTests {
    let chat = GlanceChat(id: "b1", name: "Juniper", avatars: [], threadId: "t1")

    func saved(_ s: SharedSpace, files: Int = 0, text: String = "Hello") throws -> ShareItem {
        let box = ShareOutbox(space: s), stage = try box.stage()
        var list: [ShareFile] = []
        for i in 0..<files { list.append(try stage.add(Data("file \(i)".utf8), name: "n\(i).txt")) }
        let i = ShareItem(id: stage.id, accountId: account.id, chat: chat, text: text, files: list)
        try box.save(i, from: stage)
        return i
    }

    func sender(_ s: SharedSpace, _ server: ScriptedServer) -> ShareSender {
        ShareSender(space: s, credentials: InMemoryCredentialStore([account]), transport: server, files: server)
    }

    @Test func sendsFilesThenTheMessageOnce() async throws {
        let s = space(), server = ScriptedServer()
        let i = try saved(s, files: 2)
        server.on("POST /api/uploads", 201, #"{"id":"u1","name":"n0.txt","mimeType":"text/plain","size":6,"url":"/api/uploads/u1"}"#)
        server.on("POST /api/uploads", 201, #"{"id":"u2","name":"n1.txt","mimeType":"text/plain","size":6,"url":"/api/uploads/u2"}"#)
        server.on("POST /api/threads/t1/messages", 201, item("m1"))
        #expect(await sender(s, server).send(i.id) == .sent("m1"))
        #expect(server.calls == ["POST /api/uploads", "POST /api/uploads", "POST /api/threads/t1/messages"])
        let body = String(decoding: server.bodies[2], as: UTF8.self)
        #expect(body.contains(#""clientId":"\#(i.id)""#) && body.contains("u1") && body.contains("u2"))
        #expect(String(decoding: server.bodies[0], as: UTF8.self).contains("filename=\"n0.txt\"\r\nContent-Type: text/plain\r\n\r\nfile 0\r\n--"))
        let box = ShareOutbox(space: s)
        #expect(box.items().isEmpty)
        #expect(box.recents.used["b1"] != nil)
        #expect(try FileManager.default.contentsOfDirectory(atPath: box.scratch.path).isEmpty)
    }

    @Test func staysWhileTheServerIsAwayAndGoesOutLater() async throws {
        let s = space(), server = ScriptedServer()
        let a = try saved(s, files: 1), b = try saved(s, text: "Second")
        server.offline = true
        let first = await sender(s, server).sendWaiting()
        #expect(first.count == 1) // the second would fail the same way
        #expect(ShareOutbox(space: s).items().map(\.id).sorted() == [a.id, b.id].sorted())
        #expect(ShareOutbox(space: s).item(a.id)?.isWaiting == true)
        server.offline = false
        server.on("GET /api/threads/t1/items", 200, #"{"items":[],"hasMore":false}"#)
        server.on("POST /api/uploads", 201, #"{"id":"u1","name":"n0.txt","mimeType":"text/plain","size":6,"url":"/x"}"#)
        server.on("POST /api/threads/t1/messages", 201, item("m1"))
        #expect(await sender(s, server).sendWaiting().count == 2)
        #expect(ShareOutbox(space: s).items().isEmpty)
    }

    /// The answer got lost, the message did not: an older server must not get it twice.
    @Test func aLostAnswerSendsNothingTwice() async throws {
        let s = space(), server = ScriptedServer()
        let i = try saved(s)
        server.on("POST /api/threads/t1/messages", 0, "")
        guard case .waiting = await sender(s, server).send(i.id) else { Issue.record("should wait"); return }
        server.on("GET /api/threads/t1/items", 200, "{\"items\":[\(item("m9", data: #"{"clientId":"\#(i.id)"}"#))],\"hasMore\":false}")
        #expect(await sender(s, server).send(i.id) == .sent("m9"))
        #expect(server.calls.filter { $0.hasSuffix("/messages") }.count == 1)
    }

    @Test func aRefusalStaysForTheUser() async throws {
        let s = space(), server = ScriptedServer()
        let i = try saved(s)
        server.on("POST /api/threads/t1/messages", 404, #"{"error":{"code":"not_found","message":"This bot is gone."}}"#)
        guard case .refused(let e) = await sender(s, server).send(i.id) else { Issue.record("should be refused"); return }
        #expect(e.message == "This bot is gone.")
        let left = try #require(ShareOutbox(space: s).item(i.id))
        #expect(!left.isWaiting)
        #expect(await sender(s, server).sendWaiting().isEmpty)
    }

    @Test func onlyOneProcessSends() throws {
        let s = space(), i = try saved(s), box = ShareOutbox(space: s)
        let mine = try #require(box.claim(i.id))
        #expect(box.claim(i.id) == nil)
        // The other process ended without a word.
        let later = try #require(box.claim(i.id, now: Date() + 61))
        mine.release()
        later.release()
        #expect(box.claim(i.id) != nil)
    }

    @Test func signingOutTakesItsItemsAway() throws {
        let s = space()
        _ = try saved(s)
        ShareOutbox(space: s).removeAll(account: "other")
        #expect(ShareOutbox(space: s).items().count == 1)
        ShareOutbox(space: s).removeAll(account: account.id)
        #expect(ShareOutbox(space: s).items().isEmpty)
    }

    @Test func tooLargeAndFoldersAreRefusedInWords() throws {
        let stage = try ShareOutbox(space: space()).stage()
        let big = FileManager.default.temporaryDirectory.appendingPathComponent("big-\(UUID().uuidString)")
        FileManager.default.createFile(atPath: big.path, contents: nil)
        let h = try FileHandle(forWritingTo: big)
        try h.truncate(atOffset: UInt64(APIClient.maxUploadBytes + 1)) // takes no space
        try h.close()
        defer { try? FileManager.default.removeItem(at: big) }
        #expect { try stage.add(copying: big) } throws: { ($0 as? AcornError)?.code == "share_too_large" }
        #expect { try stage.add(copying: stage.folder) } throws: { ($0 as? AcornError)?.code == "share_folder" }
    }

    @Test func tidyKeepsWhatIsInUse() throws {
        let s = space(), box = ShareOutbox(space: s)
        let i = try saved(s), open = try box.stage()
        box.tidy()
        #expect(FileManager.default.fileExists(atPath: open.folder.path))
        box.tidy(now: Date() + 90_000)
        #expect(!FileManager.default.fileExists(atPath: open.folder.path))
        #expect(box.item(i.id) != nil)
    }

    @Test func messageFromWhatIsShared() {
        let url = URL(string: "https://example.com/a")!
        #expect(ShareContent(links: [.init(url: url, title: "Page")]).message(note: " Read this ") == "Read this\n\nPage\nhttps://example.com/a")
        #expect(ShareContent(texts: ["See https://example.com/a"], links: [.init(url: url)]).message(note: "") == "See https://example.com/a")
        #expect(ShareContent().message(note: "") == "")
    }

    @Test func recentChatsComeFirst() {
        let chats = ["a", "b", "c"].map { GlanceChat(id: $0, name: $0, avatars: []) }
        var r = ShareRecents()
        r.note("c", at: Date(timeIntervalSince1970: 1))
        r.note("b", at: Date(timeIntervalSince1970: 2))
        #expect(r.split(chats).recent.map(\.id) == ["b", "c"])
        #expect(r.split(chats).others.map(\.id) == ["a"])
        #expect(r.split(chats, recent: 1).others.map(\.id) == ["a", "c"])
    }

    @Test func aFileNameCannotAddAHeader() { #expect(MultipartFile.safe("a\"\r\nX: 1") == "a' X: 1") }
}

@Suite("Glance")
struct GlanceTests {
    @MainActor private func store() async -> AcornStore {
        let store = AcornStore(account: Fixtures.account, transport: FixtureTransport())
        await store.refreshAll()
        return store
    }

    @Test @MainActor func isMadeFromTheStore() async throws {
        let store = await store(), g = store.glance
        #expect(g.chats.count == store.bots.count + store.groups.count)
        #expect(g.approvals.count == store.pendingApprovals.count)
        for a in store.pendingApprovals { #expect(g.chats.first { $0.threadId == a.threadId }?.state ?? .waiting == .waiting) }
        #expect(try AcornJSON.decoder.decode(Glance.self, from: AcornJSON.encoder.encode(g)).looksLike(g))
        #expect(!String(decoding: try AcornJSON.encoder.encode(g), as: UTF8.self).contains(store.account.token))
    }

    @Test func eachStateOfTheLoader() async throws {
        let s = space(), server = ScriptedServer(), signedIn = InMemoryCredentialStore([account])
        func load(_ c: InMemoryCredentialStore? = nil) async -> GlanceResult { await GlanceLoader(space: s, credentials: c ?? signedIn, transport: server).load() }
        #expect(await load(InMemoryCredentialStore()) == .signedOut)
        server.offline = true
        #expect(await load() == .unreachable)
        server.offline = false
        server.on("GET /api/bots", 200, "[]")
        server.on("GET /api/approvals", 200, "[]")
        guard case .ready(_, isLive: true) = await load() else { Issue.record("should be live"); return }
        server.offline = true
        guard case .ready(_, isLive: false) = await load() else { Issue.record("should use the saved one"); return }
        s.write(SharedSettings(lock: AppLockSettings(isOn: true)), to: .settings)
        let before = server.calls.count
        #expect(await load() == .hidden)
        #expect(server.calls.count == before)
    }

    @Test func aRefusedDeviceIsNotOffline() async {
        let server = ScriptedServer()
        server.on("GET /api/bots", 401, #"{"error":{"code":"unauthorized","message":"no"}}"#)
        server.on("GET /api/approvals", 401, #"{"error":{"code":"unauthorized","message":"no"}}"#)
        #expect(await GlanceLoader(space: space(), credentials: InMemoryCredentialStore([account]), transport: server).load() == .refused)
    }

    @Test func routineLinks() {
        #expect(DeepLink(url: DeepLink.routine("r1").url) == .routine("r1"))
        #expect(DeepLink(url: DeepLink.routines.url) == .routines)
    }

    @Test func workStateKeepsItsBotAndItsStart() throws {
        let a = GlanceChat(id: "a", name: "A", avatars: [], state: .working), b = GlanceChat(id: "b", name: "B", avatars: [], state: .working)
        let start = Date(timeIntervalSince1970: 100)
        let one = try #require(WorkState.make(chats: [b], approvals: [], startedAt: { _ in start }, hides: false))
        let two = try #require(WorkState.make(chats: [a, b], approvals: [], startedAt: { _ in nil }, previous: one, hides: false))
        #expect(two.chatId == "b" && two.startedAt == start && two.others == 1)
        let hidden = try #require(WorkState.make(chats: [a], approvals: [], startedAt: { _ in nil }, hides: true))
        #expect(hidden.name == nil && hidden.chatId == nil && hidden.avatar == nil && hidden.detail == nil)
        #expect(WorkState.make(chats: [], approvals: [], startedAt: { _ in nil }, hides: false) == nil)
    }
}

@Suite("Questions from Siri")
struct BotServiceTests {
    let chat = GlanceChat(id: "b1", name: "Juniper", avatars: [], threadId: "t1")

    private func reply(_ items: [String]) throws -> BotService.Reply? {
        try BotService.reply(in: AcornJSON.decoder.decode([Item].self, from: Data("[\(items.joined(separator: ","))]".utf8)), to: "q")
    }

    @Test func readsTheOutcomeOfItsOwnTurn() throws {
        let q = item("q", turn: "T"), end = item("s", seq: 9, kind: "turn_summary", turn: "T", data: #"{"durationMs":1,"toolCalls":0,"brain":{"kind":"acp"}}"#)
        #expect(try reply([item("q", status: "queued")]) == nil)
        #expect(try reply([q, item("a", seq: 2, kind: "assistant_message", turn: "T", text: "Half")]) == nil)
        #expect(try reply([q, item("x", seq: 2, kind: "assistant_message", turn: "other", text: "No"), end]) == .done)
        #expect(try reply([q, item("a", seq: 2, kind: "assistant_message", turn: "T", text: "Let me look"), item("b", seq: 3, kind: "assistant_message", turn: "T", text: "42"), end]) == .answer("42", item: "b"))
        #expect(try reply([q, item("e", seq: 2, kind: "error", turn: "T", text: "No credit"), end]) == .failed("No credit"))
        #expect(try reply([item("q", status: "cancelled")]) != nil)
    }

    @Test func aLongAnswerIsNotWaitedForForEver() async throws {
        let server = ScriptedServer()
        server.on("POST /api/threads/t1/messages", 201, item("q", status: "queued"))
        server.on("GET /api/threads/t1/items", 200, "{\"items\":[\(item("q", status: "queued"))]}")
        var s = BotService(account: account, transport: server)
        s.pause = .milliseconds(5)
        #expect(try await s.ask("Hi", chat: chat, waiting: .milliseconds(60)) == .working)
        #expect(!server.calls.contains { $0.contains("approvals") })
    }
}
