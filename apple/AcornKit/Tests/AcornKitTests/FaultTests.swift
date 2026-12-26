import Foundation
import Testing
@testable import AcornKit
import AcornFixtures

/// What went wrong without a word, and what must hold.
@Suite("Faults")
@MainActor
struct FaultTests {
    /// Answers by the whole address, and remembers what was asked.
    nonisolated final class Server: HTTPTransport, @unchecked Sendable {
        private let lock = NSLock()
        private var asked: [String] = []
        private let answer: @Sendable (String, String, Int) -> String?
        init(_ answer: @escaping @Sendable (_ method: String, _ url: String, _ n: Int) -> String?) { self.answer = answer }
        var calls: [String] { lock.withLock { asked } }

        func send(_ r: URLRequest) async throws -> (Data, HTTPURLResponse) {
            let method = r.httpMethod ?? "GET", url = r.url!.absoluteString
            let n = lock.withLock { asked.append(method + " " + url); return asked.count }
            guard let body = answer(method, url, n) else { throw URLError(.networkConnectionLost) }
            return (Data(body.utf8), HTTPURLResponse(url: r.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!)
        }
    }

    nonisolated static func item(_ id: String, _ seq: Int, status: String = "done") -> String {
        #"{"id":"\#(id)","threadId":"thr_pip","seq":\#(seq),"kind":"user_message","author":{"type":"user"},"createdAt":"2026-12-22T10:00:00Z","updatedAt":"2026-12-22T10:00:00Z","status":"\#(status)","text":"\#(id)","data":{}}"#
    }
    nonisolated static func page(_ items: [String], more: Bool = false) -> String { "{\"items\":[\(items.joined(separator: ","))],\"hasMore\":\(more)}" }

    /// The made-up server, with one path that is down, or answers late.
    nonisolated final class Uneven: HTTPTransport, @unchecked Sendable {
        let path: String, isDown: Bool, refuses: Bool
        private let asked = AsyncStream<Void>.makeStream(), open = AsyncStream<Void>.makeStream()
        init(_ path: String, isDown: Bool = false, refuses: Bool = false) { (self.path, self.isDown, self.refuses) = (path, isDown, refuses) }

        func send(_ r: URLRequest) async throws -> (Data, HTTPURLResponse) {
            guard r.url!.path == path else { return try await FixtureTransport().send(r) }
            if isDown { throw URLError(.timedOut) }
            let answer = refuses ? (Data(), HTTPURLResponse(url: r.url!, statusCode: 409, httpVersion: nil, headerFields: nil)!) : try await FixtureTransport().send(r)
            asked.continuation.yield()
            for await _ in open.stream { break }
            return answer
        }
        /// Comes back when the path was asked and its answer is on hold.
        func wasAsked() async { for await _ in asked.stream { break } }
        func letGo() { open.continuation.yield() }
    }

    /// The answer was made before the events came, and arrives after them.
    @Test func aLateAnswerDoesNotUndoAnEvent() async throws {
        let server = Uneven("/api/bots")
        let store = AcornStore(account: Fixtures.account, transport: server)
        server.letGo()
        await store.refreshAll()
        await server.wasAsked()
        var changed = try #require(store.bots.first)
        changed.name = "Changed"
        let gone = try #require(store.bots.last).id

        let reading = Task { await store.refreshAll() }
        await server.wasAsked()
        store.apply(.botUpdated(changed))
        store.apply(.botDeleted(id: gone))
        server.letGo()
        await reading.value
        #expect(store.bot(changed.id)?.name == "Changed")
        #expect(store.bot(gone) == nil && store.bots.count > 1)
    }

    /// One list that did not come is said, and does not keep the others away.
    @Test func aListThatDidNotComeIsAnError() async {
        let store = AcornStore(account: Fixtures.account, transport: Uneven("/api/approvals", isDown: true))
        var kept = 0
        store.onRefreshed = { kept += 1 }
        await store.refreshAll()
        #expect(store.lastError?.isConnectivity == true)
        #expect(store.hasLoaded && !store.bots.isEmpty && store.approvals.isEmpty && kept == 1)
    }

    /// Something else answers at the address: the chats of the last time stay.
    @Test func anAddressWithoutAcornIsAnError() async {
        struct NothingHere: HTTPTransport {
            func send(_ r: URLRequest) async throws -> (Data, HTTPURLResponse) {
                (Data(), HTTPURLResponse(url: r.url!, statusCode: 404, httpVersion: nil, headerFields: nil)!)
            }
        }
        let store = AcornStore(account: Fixtures.account, transport: NothingHere())
        var kept = 0
        store.onRefreshed = { kept += 1 }
        await store.refreshAll()
        #expect(store.lastError?.status == 404)
        #expect(!store.hasLoaded && kept == 0)
    }

    /// A server that does not know one address, in its own words.
    nonisolated private struct Without: HTTPTransport {
        let path: String
        func send(_ r: URLRequest) async throws -> (Data, HTTPURLResponse) {
            guard r.url!.path == path else { return try await FixtureTransport().send(r) }
            let body = #"{"error":{"code":"not_found","message":"There is no such API endpoint.","hint":"Update the app or the server so both speak the same protocol."}}"#
            return (Data(body.utf8), HTTPURLResponse(url: r.url!, statusCode: 404, httpVersion: nil, headerFields: nil)!)
        }
    }

    /// It is said once, and all else is there.
    @Test(arguments: ["chat-list", "tasks", "skills", "pages", "groups", "apple", "turn-settings"])
    func aListTheServerDoesNotKnowIsAnError(_ list: String) async {
        let store = AcornStore(account: Fixtures.account, transport: Without(path: "/api/" + list))
        await store.refreshAll()
        #expect(store.lastError == .olderServer)
        #expect(store.hasLoaded && !store.bots.isEmpty && !store.approvals.isEmpty)
        #expect(Feature.allCases.allSatisfy(store.has))
    }

    /// Server 0.2.0. The app asks for this by itself at every start, so nobody hears of it.
    @Test func aServerWithoutTheFeaturesListHasEveryFeature() async {
        let store = AcornStore(account: Fixtures.account, transport: Without(path: "/api/features"))
        store.featureStates = nil
        await store.refreshAll()
        #expect(store.lastError == nil, "\(store.lastError?.message ?? "")")
        #expect(store.hasLoaded && !store.bots.isEmpty && Feature.allCases.allSatisfy(store.has))
    }

    /// A thing that is gone has the same status and the same code.
    @Test func aThingThatIsGoneIsNoOlderServer() {
        let gone = AcornError.answer(status: 404, body: Data(#"{"error":{"code":"not_found","message":"That bot does not exist.","hint":"It may have been deleted. Refresh and try again."}}"#.utf8))
        #expect(gone.status == 404 && gone.code == "not_found" && gone != .olderServer)
        // Something else than Acorn answers.
        #expect(AcornError.answer(status: 404, body: Data("<html>".utf8)) != .olderServer)
    }

    /// A meeting stays in the list when the server does not know the address.
    @Test func whatTheServerDoesNotKnowIsNotGone() async throws {
        let meeting = MeetingFixtures.meeting("mtg_kitchen")
        let meetings = AcornStore(account: Fixtures.account, transport: Without(path: "/api/meetings/" + meeting.id)).meetings
        meetings.apply(.meetingUpdated(meeting))
        await #expect(throws: AcornError.olderServer) { try await meetings.open(meeting.id) }
        #expect(meetings.meetings.map(\.id) == [meeting.id])
    }

    /// A new connection and the `resync` on it ask for the same.
    @Test func twoResyncsAtOnceReadOnce() async {
        let server = Server { _, _, _ in nil }
        let store = AcornStore(account: Fixtures.account, transport: server)
        async let a: Void = store.resync()
        async let b: Void = store.resync()
        _ = await (a, b)
        #expect(server.calls.filter { $0.hasSuffix("/api/bots") }.count == 1)
        await store.resync()
        #expect(server.calls.filter { $0.hasSuffix("/api/bots") }.count == 2)
    }

    @Test func aPlusInAPathStaysAPlus() throws {
        let api = APIClient(baseURL: Fixtures.serverURL, token: "a+b", transport: FixtureTransport())
        let url = try #require(api.makeRequest(.get, "/api/files", query: [URLQueryItem(name: "path", value: "/C++ notes&more.md")]).url)
        #expect(url.query(percentEncoded: true) == "path=/C%2B%2B%20notes%26more.md")
    }

    /// A proxy writes addresses into its log: the token stays in the header.
    @Test func theSocketAddressHasNoToken() {
        let api = APIClient(baseURL: Fixtures.serverURL, token: "a+b", transport: FixtureTransport())
        #expect(api.webSocketURL(since: 4)?.absoluteString == "ws://home-server:7777/api/ws?since=4")
        #expect(api.webSocketURL(since: nil)?.absoluteString == "ws://home-server:7777/api/ws")
    }

    @Test func theTokenGoesToThisServerOnly() async throws {
        let server = Server { _, _, _ in "bytes" }
        let api = APIClient(baseURL: Fixtures.serverURL, token: "t", transport: server)
        #expect(try await api.download(serverPath: "/api/uploads/a%20b.png") == Data("bytes".utf8))
        for path in ["https://evil.example/x.png", "http://home-server:8080/x.png", "https://home-server:7777/x.png", "", "x.png"] {
            await #expect(throws: AcornError.self, "\(path)") { try await api.download(serverPath: path) }
        }
        _ = try await api.download(serverPath: "//evil.example/x.png")
        #expect(server.calls == ["GET http://home-server:7777/api/uploads/a%20b.png", "GET http://home-server:7777//evil.example/x.png"])
    }

    @Test func aHugeNumberIsNoCrash() {
        #expect(JSONValue.number(1e300).intValue == nil)
        #expect(JSONValue.number(-3.7).intValue == -3)
    }

    /// The server leaves out what is not in the request: "all bots" and an
    /// empty list have to be said.
    @Test func aConnectionSaysWhatWasTakenAway() throws {
        let data = try AcornJSON.encoder.encode(ConnectionInput(name: "x", transport: .http, url: "https://x.example", headers: [], botIds: nil))
        let json = try #require(JSONSerialization.jsonObject(with: data) as? [String: Any])
        #expect(json["botIds"] is NSNull)
        #expect((json["headers"] as? [Any])?.isEmpty == true)
        #expect(json["command"] == nil)
    }

    @Test func aSecretSaysThatItsNotesAreGone() throws {
        let data = try AcornJSON.encoder.encode(SecretInput(name: "KEY", label: "", value: nil, description: "", botIds: ["b"]))
        let json = try #require(JSONSerialization.jsonObject(with: data) as? [String: Any])
        #expect(json["description"] as? String == "" && json["value"] == nil)
    }

    /// The page must not say "No skills yet" when it could not ask.
    @Test func skillsThatCannotBeReadAreAnError() async throws {
        let store = AcornStore(account: Fixtures.account, transport: Server { _, _, n in n == 1 ? nil : #"[{"name":"b"},{"name":"a"}]"# })
        await #expect(throws: (any Error).self) { try await store.loadSkills() }
        try await store.loadSkills()
        #expect(store.skills.map(\.name) == ["a", "b"])
    }

    /// The server puts an entry over the old one in its place: a value that
    /// became a secret has to say that the value is gone.
    @Test func aHeaderSaysWhichPartIsGone() throws {
        let data = try AcornJSON.encoder.encode([NameValue(name: "A", secretRef: "KEY"), NameValue(name: "B", value: "1")])
        let json = try #require(JSONSerialization.jsonObject(with: data) as? [[String: Any]])
        #expect(json[0]["value"] is NSNull && json[0]["secretRef"] as? String == "KEY")
        #expect(json[1]["secretRef"] is NSNull && json[1]["value"] as? String == "1")
    }

    /// While the connection was down a waiting message got its turn and a new
    /// place, and answers came before it. None of them may be left out.
    @Test func catchUpLeavesNoGap() async {
        let server = Server { _, url, n in
            if n == 1 { return Self.page([Self.item("a", 1), Self.item("q", 2, status: "queued")]) }
            // What is new, in two parts, then the newest page.
            if url.contains("after=2") { return Self.page([Self.item("b", 3), Self.item("c", 4)], more: true) }
            if url.contains("after=4") { return Self.page([Self.item("q", 5), Self.item("d", 6)]) }
            return Self.page([Self.item("c", 4), Self.item("q", 5), Self.item("d", 6)])
        }
        let store = AcornStore(account: Fixtures.account, transport: server)
        let t = ThreadStore(threadId: "thr_pip", botId: "bot_pip", store: store)
        await t.loadInitial()
        #expect(t.items.map(\.id) == ["a", "q"])
        await t.catchUp()
        #expect(t.items.map(\.id) == ["a", "b", "c", "q", "d"])
        #expect(t.items.map(\.seq) == [1, 3, 4, 5, 6])
    }

    /// The connection breaks in the middle: the next time goes on from there.
    @Test func catchUpGoesOnWhereItStopped() async {
        let server = Server { _, url, n in
            switch n {
            case 1: return Self.page([Self.item("a", 1), Self.item("q", 2, status: "queued")])
            case 2: return Self.page([Self.item("b", 3)], more: true)
            case 3: return nil
            default: return url.contains("after=3") ? Self.page([Self.item("c", 4), Self.item("q", 5)]) : Self.page([Self.item("q", 5)])
            }
        }
        let store = AcornStore(account: Fixtures.account, transport: server)
        let t = ThreadStore(threadId: "thr_pip", botId: "bot_pip", store: store)
        await t.loadInitial()
        await t.catchUp()
        await t.catchUp()
        #expect(t.items.map(\.id) == ["a", "b", "c", "q"])
    }

    /// Every piece of an answer this device does not have asks for it.
    @Test func piecesOfAnUnknownAnswerReadItOnce() async {
        let server = Server { _, _, _ in Self.page([Self.item("a", 1)]) }
        let store = AcornStore(account: Fixtures.account, transport: server)
        let t = ThreadStore(threadId: "thr_pip", botId: "bot_pip", store: store)
        await t.loadInitial()
        for _ in 0..<5 { t.apply(.itemDelta(ItemDelta(itemId: "b", threadId: "thr_pip", seq: 2, textDelta: "x"))) }
        await t.catchUp()
        // The first page, then two requests for the pieces and two for the last line.
        #expect(server.calls.count == 5)
    }

    /// Scrolling up and a jump to an old message at the same time.
    @Test func twoReadersOfOlderItemsShareOnePage() async throws {
        let server = Server { _, url, _ in
            if url.contains("before=100") { return Self.page([Self.item("s50", 50)], more: true) }
            if url.contains("before=50") { return Self.page([Self.item("s1", 1)]) }
            return Self.page([Self.item("s100", 100)], more: true)
        }
        let store = AcornStore(account: Fixtures.account, transport: server)
        let t = ThreadStore(threadId: "thr_pip", botId: "bot_pip", store: store)
        await t.loadInitial()
        async let scroll: Void = t.loadOlder()
        async let jump = t.loadUntil(seq: 1)
        #expect(try await jump == "s1")
        try await scroll
        #expect(t.items.map(\.seq) == [1, 50, 100])
        #expect(server.calls.count == 3)
    }

    private func item(_ id: String, _ seq: Int, status: String = "done") throws -> Item {
        try AcornJSON.decoder.decode(Item.self, from: Data(Self.item(id, seq, status: status).utf8))
    }

    @Test func aMessageThatCameWhileTheFirstPageLoadedStays() async throws {
        let server = Uneven("/api/threads/thr_pip/items")
        let store = AcornStore(account: Fixtures.account, transport: server)
        let t = ThreadStore(threadId: "thr_pip", botId: "bot_pip", store: store)
        let loading = Task { await t.loadInitial() }
        await server.wasAsked()
        t.upsert(try item("new", 99_999))
        server.letGo()
        await loading.value
        #expect(t.loaded && t.items.count > 1 && t.items.last?.id == "new")
    }

    /// The server does not take a message out of the queue: it is back, and
    /// what came meanwhile is still there.
    @Test func aMessageThatCouldNotBeRemovedComesBackAlone() async throws {
        let server = Uneven("/api/threads/thr_pip/queue/q", refuses: true)
        let store = AcornStore(account: Fixtures.account, transport: server)
        let t = ThreadStore(threadId: "thr_pip", botId: "bot_pip", store: store)
        t.upsert(try item("q", 1, status: "queued"))
        let removing = Task { try await t.removeQueued("q") }
        await server.wasAsked()
        #expect(t.items.isEmpty)
        t.upsert(try item("b", 2))
        server.letGo()
        await #expect(throws: AcornError.self) { try await removing.value }
        #expect(t.items.map(\.id) == ["q", "b"])
    }

    nonisolated struct Slow: ComputerExecutor {
        func perform(_ request: ComputerRequest) async throws -> JSONValue {
            try await Task.sleep(for: .seconds(request.action == "shell" ? 60 : 0))
            return .null
        }
    }

    @Test func stopEndsTheWorkWhereItIsDone() async throws {
        let server = Server { _, _, _ in "{}" }
        let store = AcornStore(account: Fixtures.account, transport: server)
        store.computerExecutor = Slow()
        store.setComputerCapabilities(ComputerCapabilities(enabled: true, screen: true, accessibility: true, shell: true, appleScript: true, displayName: "Mac"))
        func ask(_ id: String, bot: String, _ action: String, thread: String) {
            store.apply(.computerRequest(ComputerRequest(requestId: id, botId: bot, botName: bot, action: action, params: [:], threadId: thread)))
        }
        ask("1", bot: "pip", "shell", thread: "thr_group")
        ask("2", bot: "pip", "click", thread: "thr_task")
        ask("3", bot: "scout", "click", thread: "thr_scout")
        try await until("the clicks are over") { store.activeComputerRequests.count == 1 }
        // The clicks are over, but the task goes on with its next step.
        await store.stopComputerUse(by: ["pip"])
        let cancelled = Set(server.calls.filter { $0.hasSuffix("/cancel") }.map { $0.split(separator: "/").dropLast().last.map(String.init) ?? "" })
        #expect(cancelled == ["thr_group", "thr_task"])
        try await until("nothing runs") { store.activeComputerRequests.isEmpty }
        // An hour later a second Stop leaves the old threads alone.
        ask("4", bot: "pip", "click", thread: "thr_old")
        try await until("nothing runs") { store.activeComputerRequests.isEmpty }
        await store.stopComputerUse(by: ["pip"], now: Date().addingTimeInterval(3600))
        #expect(!server.calls.contains { $0.contains("thr_old") })
    }

    @Test func recordingsAndSharedItemsFollowTheNewSignIn() throws {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: dir) }
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        let kept = RecordingJob.Record(id: "r1", source: .file, accountId: "old", title: "Talk", startedAt: Date(), endedAt: Date(), file: "a.m4a")
        try AcornJSON.encoder.encode([kept]).write(to: dir.appendingPathComponent("jobs.json"))
        RecordingDesk(directory: dir).hand(from: "old", to: "new")
        #expect(RecordingDesk(directory: dir).jobs.map(\.accountId) == ["new"])

        let space = SharedSpace(root: dir.appendingPathComponent("share")), box = ShareOutbox(space: space)
        let stage = try box.stage()
        try box.save(ShareItem(id: stage.id, accountId: "old", chat: GlanceChat(id: "b1", name: "Pip", avatars: [], threadId: "t1"), text: "Hello", files: []), from: stage)
        box.hand(from: "old", to: "new")
        #expect(box.items().map(\.accountId) == ["new"])
    }
}
