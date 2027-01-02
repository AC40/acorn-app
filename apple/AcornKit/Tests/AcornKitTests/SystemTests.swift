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

    @Test func theClockCannotBeCheated() {
        let s = AppLockSettings(isOn: true, delay: .fiveMinutes)
        #expect(locked(s, after: -3600, uptime: 7200))
        #expect(locked(s, after: 60, uptime: 7200))
        #expect(locked(s, after: 60, uptime: -900))
    }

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
        SharedSpace(root: group, ownCopy: own).writeSettingsFromApp(SharedSettings(lock: AppLockSettings(isOn: true)))
        #expect(SharedSpace(root: own, isShared: false).settings.lock.isOn)
        try FileManager.default.removeItem(at: group)
        #expect(SharedSpace(root: group, ownCopy: own).settings.lock.isOn)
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
        #expect(first.count == 1)
        #expect(ShareOutbox(space: s).items().map(\.id).sorted() == [a.id, b.id].sorted())
        #expect(ShareOutbox(space: s).item(a.id)?.isWaiting == true)
        server.offline = false
        server.on("POST /api/uploads", 201, #"{"id":"u1","name":"n0.txt","mimeType":"text/plain","size":6,"url":"/x"}"#)
        server.on("POST /api/threads/t1/messages", 201, item("m1"))
        #expect(await sender(s, server).sendWaiting().count == 2)
        #expect(ShareOutbox(space: s).items().isEmpty)
    }

    @Test func aRepeatHasTheSameId() async throws {
        let s = space(), server = ScriptedServer()
        let i = try saved(s)
        server.on("POST /api/threads/t1/messages", fails: .networkConnectionLost)
        server.on("POST /api/threads/t1/messages", 200, item("m9"))
        guard case .waiting = await sender(s, server).send(i.id) else { Issue.record("should wait"); return }
        #expect(await sender(s, server).send(i.id) == .sent("m9"))
        #expect(server.calls == ["POST /api/threads/t1/messages", "POST /api/threads/t1/messages"])
        #expect(server.bodies.allSatisfy { String(decoding: $0, as: UTF8.self).contains(#""clientId":"\#(i.id)""#) })
    }

    @Test func aFileTheServerLostGoesUpAgain() async throws {
        let s = space(), server = ScriptedServer(), upload = "POST /api/uploads", message = "POST /api/threads/t1/messages"
        let i = try saved(s, files: 1)
        for id in ["u1", "u2"] { server.on(upload, 201, #"{"id":"\#(id)","name":"n0.txt","mimeType":"text/plain","size":6,"url":"/x"}"#) }
        server.on(message, fails: .networkConnectionLost)
        server.on(message, 400, #"{"error":{"code":"invalid_input","message":"No such file."}}"#)
        server.on(message, 201, item("m1"))
        guard case .waiting = await sender(s, server).send(i.id) else { Issue.record("should wait"); return }
        #expect(await sender(s, server).send(i.id) == .sent("m1"))
        #expect(server.calls == [upload, message, message, upload, message])
        #expect(String(decoding: try #require(server.bodies.last), as: UTF8.self).contains("u2"))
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

    @Test func aSenderDoesNotBringBackAnItemTheUserRemoved() throws {
        let s = space(), i = try saved(s), box = ShareOutbox(space: s)
        box.unlist(i.id)
        box.updateIfPresent(i)
        #expect(box.items().isEmpty)
    }

    @Test func tooLargeAndFoldersAreRefusedInWords() throws {
        let stage = try ShareOutbox(space: space()).stage()
        let big = FileManager.default.temporaryDirectory.appendingPathComponent("big-\(UUID().uuidString)")
        FileManager.default.createFile(atPath: big.path, contents: nil)
        let h = try FileHandle(forWritingTo: big)
        try h.truncate(atOffset: UInt64(APIClient.maxUploadBytes + 1))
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

    @Test func aControlGetsNoNameAndLoadsNoneWhileNamesAreHidden() async {
        func hidden(_ chosen: String?) async -> ControlBot {
            await ControlBot.find(chosen: chosen, hidesNames: true) {
                Issue.record("The names were loaded")
                return [GlanceChat(id: "a", name: "Ada", avatars: [])]
            }
        }
        #expect(await hidden("a") == .nameless("a"))
        #expect(await hidden(nil) == .nobody)
    }

    @Test func aControlShowsTheChosenBotOrTheFirstOne() async {
        let team = GlanceChat(id: "g", isGroup: true, name: "Team", avatars: []), ada = GlanceChat(id: "a", name: "Ada", avatars: []), bo = GlanceChat(id: "b", name: "Bo", avatars: [])
        let chats = [team, ada, bo]
        func find(_ chosen: String?) async -> ControlBot { await ControlBot.find(chosen: chosen, hidesNames: false) { chats } }
        #expect(await find("b") == .named(bo))
        #expect(await find("gone") == .asChosen)
        #expect(await find(nil) == .named(ada))
        let offline = await ControlBot.find(chosen: "b", hidesNames: false) { throw CancellationError() }
        #expect(offline == .asChosen)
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

    @Test func aFileNameCannotAddAHeader() async throws {
        let server = ScriptedServer(), name = "a\"\r\nX: 1", file = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        server.on("POST /api/uploads", 201, #"{"id":"u1","name":"a","mimeType":"text/plain","size":2,"url":"/x"}"#)
        let api = APIClient(baseURL: account.serverURL, transport: server)
        try Data("Hi".utf8).write(to: file)
        _ = try await api.upload(fileName: name, mimeType: "text/plain", data: Data("Hi".utf8))
        _ = try await api.upload(file: file, name: name, mimeType: "text/plain", scratch: FileManager.default.temporaryDirectory, by: server)
        #expect(server.bodies.count == 2)
        for body in server.bodies {
            let lines = String(decoding: body, as: UTF8.self).components(separatedBy: "\r\n")
            #expect(lines.count == 7 && lines[1] == #"Content-Disposition: form-data; name="file"; filename="a' X: 1""# && lines[4] == "Hi")
        }
    }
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
        server.on("GET /api/groups", 200, "[]")
        server.on("GET /api/routines", 200, "[]")
        server.on("GET /api/chat-list", 200, "{}")
        guard case .ready(_, isLive: true) = await load() else { Issue.record("should be live"); return }
        server.offline = true
        guard case .ready(_, isLive: false) = await load() else { Issue.record("should use the saved one"); return }
        s.writeSettingsFromApp(SharedSettings(lock: AppLockSettings(isOn: true)))
        let before = server.calls.count
        #expect(await load() == .hidden)
        #expect(server.calls.count == before)
    }

    @Test func aLockTurnedOnDuringTheFetchHidesTheAnswer() async {
        struct LocksMeanwhile: HTTPTransport {
            let space: SharedSpace, server: ScriptedServer
            func send(_ r: URLRequest) async throws -> (Data, HTTPURLResponse) {
                space.writeSettingsFromApp(SharedSettings(lock: AppLockSettings(isOn: true)))
                return try await server.send(r)
            }
        }
        let s = space(), server = ScriptedServer()
        for (path, body) in ["bots": "[]", "approvals": "[]", "groups": "[]", "routines": "[]", "chat-list": "{}"] { server.on("GET /api/\(path)", 200, body) }
        let loader = GlanceLoader(space: s, credentials: InMemoryCredentialStore([account]), transport: LocksMeanwhile(space: s, server: server))
        #expect(await loader.load() == .hidden)
        #expect((s.read(.glance) as Glance?) == nil)
    }

    @Test(arguments: ["groups", "routines", "chat-list"]) func aListThatCannotBeReadKeepsTheSavedGlance(_ broken: String) async throws {
        let s = space(), server = ScriptedServer()
        s.write(Glance(accountId: account.id, chats: [GlanceChat(id: "g1", isGroup: true, name: "Team", avatars: [])]), to: .glance)
        for (path, body) in ["bots": "[]", "approvals": "[]", "groups": "[]", "routines": "[]", "chat-list": "{}"] {
            server.on("GET /api/\(path)", path == broken ? 503 : 200, body)
        }
        let result = await GlanceLoader(space: s, credentials: InMemoryCredentialStore([account]), transport: server).load()
        guard case .ready(let g, isLive: false) = result else { Issue.record("\(result)"); return }
        #expect(g.chats.map(\.id) == ["g1"])
        #expect((s.read(.glance) as Glance?)?.chats.map(\.id) == ["g1"])
    }

    @Test func aClosedKeychainIsNotSignedOut() async {
        struct Closed: CredentialStore {
            func readAccounts() throws -> [ServerAccount] { throw AcornError(code: "keychain_-25308", message: "No.") }
            func saveAccounts(_ accounts: [ServerAccount]) {}
        }
        #expect(await GlanceLoader(space: space(), credentials: Closed(), transport: ScriptedServer()).load() == .unreachable)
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

    private func chat(_ id: String, _ state: GlanceChat.State = .working, isGroup: Bool = false, avatars: [Avatar] = []) -> GlanceChat {
        GlanceChat(id: id, isGroup: isGroup, name: id.uppercased(), avatars: avatars, state: state, detail: "Reads \(id)")
    }

    private func work(_ chats: [GlanceChat], after previous: WorkState? = nil, approvals: [GlanceApproval] = [], start: Date? = nil) -> WorkState? {
        WorkState.make(chats: chats, approvals: approvals, startedAt: { _ in start }, previous: previous)
    }

    @Test func aBotKeepsItsPlaceAndItsStart() throws {
        let start = Date(timeIntervalSince1970: 100)
        let one = try #require(work([chat("b")], start: start))
        #expect(one.detail == "Reads b" && one.link == .bot("b"))
        let two = try #require(work([chat("a"), chat("b")], after: one))
        #expect(two.bots.map(\.chatId) == ["b", "a"] && two.bots[0].startedAt == start && two.detail == nil)
        #expect(work([chat("g", isGroup: true)])?.link == .group("g"))
        #expect(work([]) == nil && work([chat("a", .idle)]) == nil)
    }

    @Test func waitingComesFirstThenWorkingThenDone() throws {
        let first = try #require(work([chat("a"), chat("b"), chat("c")]))
        let asks = GlanceApproval(id: "x", chatId: "c", botName: "C", avatar: nil, text: "send it", createdAt: Date())
        let then = try #require(work([chat("a", .idle), chat("b"), chat("c", .waiting)], after: first, approvals: [asks]))
        #expect(then.bots.map(\.chatId) == ["c", "b", "a"])
        #expect(then.bots.map(\.phase) == [.waiting, .working, .done])
        #expect(then.bots.map(\.link) == [.bot("c"), .bot("b"), .bot("a")])
    }

    @Test func newWorkJoinsWhatIsDone() throws {
        let done = try #require(work([chat("a", .idle)], after: work([chat("a")], start: Date(timeIntervalSince1970: 100))))
        #expect(done.isDone)
        let joined = try #require(work([chat("a", .idle), chat("b")], after: done))
        #expect(joined.bots.map(\.phase) == [.working, .done] && !joined.isDone)
        let again = Date(timeIntervalSince1970: 500)
        #expect(work([chat("a")], after: done, start: again)?.bots.map(\.startedAt) == [again])
        #expect(work([], after: done) == nil)
    }

    @Test func moreThanFourBotsBecomeThreeAndACount() throws {
        let four = try #require(work(["a", "b", "c", "d"].map { chat($0) })).forActivity(hides: false)
        #expect(four.bots.count == 4 && four.rest == 0)
        let six = try #require(work(["a", "b", "c", "d", "e", "f"].map { chat($0) })).forActivity(hides: false)
        #expect(six.bots.count == 3 && six.rest == 3)
    }

    @Test func hiddenWorkSaysNothingAboutTheBots() throws {
        let asks = GlanceApproval(id: "x", chatId: "b", botName: "B", avatar: nil, text: "send it", createdAt: Date())
        for chats in [[chat("a")], [chat("a"), chat("b", .waiting)]] {
            let full = try #require(work(chats, approvals: [asks]))
            let hidden = full.forActivity(hides: true)
            #expect(hidden.detail == nil && hidden.count == chats.count)
            #expect(hidden.bots.allSatisfy { $0.name == nil && $0.chatId == nil && $0.avatar == nil })
            #expect(hidden.bots.map(\.phase) == full.bots.map(\.phase))
        }
    }

    @Test func theLargestStateFitsIntoAnActivity() throws {
        let heavy = Avatar(colors: Array(repeating: "#AABBCC", count: 9), seed: .max, shape: "hummingbird", picture: Data(repeating: 7, count: 48 << 10))
        let family = String(repeating: "👨‍👩‍👧‍👦", count: 200)
        for n in [1, 4, 9] {
            let chats = (0..<n).map { GlanceChat(id: UUID().uuidString + "\($0)", name: family, avatars: [heavy], state: .waiting, detail: family) }
            let s = try #require(work(chats)).forActivity(hides: false)
            #expect(try JSONEncoder().encode(s).count < WorkState.maxBytes - 256)
            let whole = s.withAvatars(from: Glance(accountId: "", chats: chats))
            #expect(whole.bots.allSatisfy { $0.avatar == heavy })
        }
    }

    @Test func anActivityOfAnOlderAppIsStillReadable() throws {
        let old = #"{"phase":"working","chatId":"b","isGroup":false,"name":"B","detail":"Reads","startedAt":100,"seenAt":200,"others":2}"#
        let s = try JSONDecoder().decode(WorkState.self, from: Data(old.utf8))
        #expect(s.bots.map(\.chatId) == ["b"] && s.count == 1 && s.detail == "Reads" && s.seenAt == Date(timeIntervalSinceReferenceDate: 200))
        #expect(try JSONDecoder().decode(WorkState.self, from: JSONEncoder().encode(s)) == s)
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
