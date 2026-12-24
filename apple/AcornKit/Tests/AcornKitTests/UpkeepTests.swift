import Foundation
import Testing
@testable import AcornKit
import AcornFixtures

/// Answers by method and path; anything else comes from the fixtures.
nonisolated private struct Answers: HTTPTransport {
    actor Log {
        var calls: [(String, [String: Any])] = []
        func add(_ call: String, _ body: Data?) {
            calls.append((call, body.flatMap { try? JSONSerialization.jsonObject(with: $0) as? [String: Any] } ?? [:]))
        }
        func keys() -> [String] { calls.map(\.0) }
        func body(_ call: String) -> [String: String] { (calls.last { $0.0 == call }?.1 ?? [:]).mapValues { "\($0)" } }
    }
    let log = Log()
    var json: [String: String]

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        let url = request.url!
        let call = request.httpMethod! + " " + url.path + (url.query.map { "?" + $0 } ?? "")
        await log.add(call, request.httpBody)
        if let text = json[request.httpMethod! + " " + url.path] {
            return (Data(text.utf8), HTTPURLResponse(url: url, statusCode: 200, httpVersion: nil, headerFields: nil)!)
        }
        return try await QueuedEchoTransport().send(request)
    }
}

private let overview = """
{"backups":[{"id":"b2","kind":"auto","createdAt":"2026-12-22T03:30:00Z","size":1000,"locked":false,
  "manifest":{"createdAt":"2026-12-22T03:30:00Z","serverName":"Home","hostname":"h","version":"1","schemaVersion":3,"totals":{"bots":2,"messages":9,"secrets":1},"files":4,"bytes":9,"hasKey":true,"keyId":"x"}},
 {"id":"b1","kind":"brand-new-kind","createdAt":"2026-12-21T03:30:00Z","size":5,"locked":true,"manifest":null}],
 "settings":{"every":"daily","time":"03:30","weekday":0,"keep":7,"maxBytes":10737418240},"nextAt":"2026-12-23T03:30:00Z",
 "disk":{"total":100,"free":3,"level":"low","warnBelow":5},"used":1005,"job":{"kind":"restore","step":"Check","progress":0.5,"startedAt":"2026-12-22T03:30:00Z","canCancel":false},
 "last":null,"lastRestore":{"kind":"restore","at":"2026-12-22T03:30:00Z","ok":true,"backupId":"b2","message":"Done","safetyId":"s1"}}
"""

@Suite("Backups, history, reach and file search")
@MainActor
struct UpkeepTests {
    @Test func anOverviewIsRead() throws {
        let o = try AcornJSON.decoder.decode(BackupOverview.self, from: Data(overview.utf8))
        #expect(o.backups.map(\.kind) == [.auto, .manual]) // a kind of a newer server
        #expect(o.backups[0].manifest?.totals.bots == 2)
        #expect(o.backups[0].manifest?.totals.groups == 0)
        #expect(o.backups[1].locked && o.backups[1].manifest == nil)
        #expect(o.job?.canCancel == false && o.job?.kind == .restore)
        #expect(o.lastRestore?.safetyId == "s1" && o.last == nil)
    }

    @Test func theDiskWarningComesWithTheOverviewAndTheEvent() async throws {
        let store = AcornStore(account: Fixtures.account, transport: Answers(json: ["GET /api/backups": overview]))
        try await store.refreshBackups()
        #expect(store.disk?.level == .low)
        store.apply(.serverDisk(ServerDisk(total: 100, free: 50, level: .ok, warnBelow: 5)))
        #expect(store.disk?.level == .ok)
    }

    /// The first `hello` only says where this app starts; another restore
    /// means that what the app holds may be newer than the truth.
    @Test func anotherRestoreMakesTheAppReadEverythingAgain() async throws {
        let transport = Answers(json: ["GET /api/backups": overview])
        let store = AcornStore(account: Fixtures.account, transport: transport)
        await store.refreshAll()
        func reads() async -> Int { await transport.log.keys().filter { $0.hasPrefix("GET /api/bots") }.count }
        let start = await reads()
        store.noticeRestore("r1")
        store.noticeRestore("r1")
        try await Task.sleep(for: .milliseconds(150))
        #expect(await reads() == start)
        store.noticeRestore("r2")
        for _ in 0..<40 where await reads() == start { try await Task.sleep(for: .milliseconds(50)) }
        #expect(await reads() > start)
    }

    @Test func aRestoreIsConfirmedInTheRequest() async throws {
        let transport = Answers(json: ["POST /api/backups/b2/restore": overview])
        _ = try await AcornStore(account: Fixtures.account, transport: transport).api.restoreBackup("b2")
        #expect(await transport.log.body("POST /api/backups/b2/restore")["confirm"] == "1")
    }

    @Test func aFileSearchAsksForTheWords() async throws {
        let hit = #"{"hits":[{"name":"a.md","path":"/notes/a.md","isDir":false,"size":3,"modifiedAt":"2026-12-22T03:30:00Z","mimeType":"text/markdown","line":4,"snippet":"the budget"}],"truncated":true}"#
        let transport = Answers(json: ["GET /api/files/search": hit])
        let page = try await AcornStore(account: Fixtures.account, transport: transport).api.searchFiles(root: .shared, "bud get", contents: true)
        #expect(page.truncated && page.hits.first?.line == 4 && page.hits.first?.entry.path == "/notes/a.md")
        #expect(await transport.log.keys().last?.contains("q=bud%20get&contents=true") == true)
    }

    @Test func theReachSaysWhatIsLeftOut() throws {
        let json = #"{"budget":12000,"used":9549,"always":["m1"],"leftOut":[{"id":"m2","botId":"b1","kind":"core","content":"Long","pinned":false,"createdAt":"2026-12-22T03:30:00Z","updatedAt":"2026-12-22T03:30:00Z","size":4000}],"searchOnly":3}"#
        let r = try AcornJSON.decoder.decode(MemoryReach.self, from: Data(json.utf8))
        #expect(r.leftOut.first?.id == "m2" && r.leftOut.first?.size == 4000 && r.searchOnly == 3)
    }

    @Test func aVersionNamesItsWriter() throws {
        let json = #"[{"version":2,"text":"b","author":{"kind":"bot","id":"b1","name":"Ada"},"restoredFrom":1,"createdAt":"2026-12-22T03:30:00Z"},{"version":1,"text":"a","author":{"kind":"someone"},"createdAt":"2026-12-22T03:30:00Z"}]"#
        let v = try AcornJSON.decoder.decode([InstructionVersion].self, from: Data(json.utf8))
        #expect(v[0].author.name == "Ada" && v[0].restoredFrom == 1 && v[1].author.kind == .unknown)
    }
}

/// VoiceOver: what is said about the chat on screen.
@Suite("Announcements")
struct AnnouncementTests {
    let base = NotificationPolicyTests()

    func turn(_ p: inout AnnouncementPolicy, _ ctx: NotificationPolicy.Context, active: Bool = true) -> [Announcement] {
        var out = p.handle(.turnStarted(TurnEvent(threadId: "t1", botId: "b1", turnId: "x", trigger: "user")), ctx, appIsActive: active)
        out += p.handle(.itemCreated(base.item("a", .assistantMessage, turn: "x", text: "")), ctx, appIsActive: active)
        for word in ["It ", "is ", "**done**."] {
            out += p.handle(.itemDelta(ItemDelta(itemId: "a", threadId: "t1", seq: 1, textDelta: word)), NotificationPolicy.Context(), appIsActive: active)
        }
        #expect(out.isEmpty, "streamed words are not announced")
        return p.handle(.turnCompleted(TurnEvent(threadId: "t1", botId: "b1", turnId: "x", trigger: "user", status: "completed")), ctx, appIsActive: active)
    }

    @Test func aCompleteAnswerOfTheOpenChatIsSaidOnce() {
        var p = AnnouncementPolicy()
        #expect(turn(&p, base.ctx(focused: "b1")) == [Announcement("Pip answered: It is done.")])
    }

    @Test func otherChatsAreLeftToTheNotifications() {
        var p = AnnouncementPolicy()
        #expect(turn(&p, base.ctx(focused: "b2")).isEmpty)
        #expect(p.handle(.approvalRequested(base.approval("q")), base.ctx(focused: "b2"), appIsActive: true).isEmpty)
    }

    @Test func aRequestInterruptsEvenWithNotificationsOff() {
        var off = NotificationPrefs()
        off.enabled = false
        var p = AnnouncementPolicy()
        let here = p.handle(.approvalRequested(base.approval("q1")), base.ctx(focused: "b1", prefs: off), appIsActive: true)
        #expect(here.count == 1 && here[0].isUrgent && here[0].text.hasPrefix("Pip needs your OK"))
        // Another chat: no notification will say it, so this does, while the app is in front.
        #expect(p.handle(.approvalRequested(base.approval("q2")), base.ctx(prefs: off), appIsActive: true).count == 1)
        #expect(p.handle(.approvalRequested(base.approval("q3")), base.ctx(prefs: off), appIsActive: false).isEmpty)
    }

    @Test func anErrorIsSaidAndAReplayIsNot() {
        var p = AnnouncementPolicy()
        let e = p.handle(.itemCreated(base.item("e", .error, turn: nil, text: "No key")), base.ctx(focused: "b1"), appIsActive: true)
        #expect(e == [Announcement("Pip stopped with an error: No key", isUrgent: true)])
        #expect(p.handle(.itemCreated(base.item("e2", .error, turn: nil, text: "No key")), base.ctx(focused: "b1", replayed: true), appIsActive: true).isEmpty)
    }
}
