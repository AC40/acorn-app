import AcornFixtures
import Foundation
import Testing
@testable import AcornKit
@testable import AcornUI

@Suite("List keys and history")
struct ChatListUITests {
    @Test func historyGoesBackAndForward() {
        var h = NavHistory()
        let t = Date(timeIntervalSince1970: 0)
        h.visit(from: .inbox, to: .bot("a"), at: t)
        h.visit(from: .bot("a"), to: .bot("b"), at: t + 10)
        #expect(h.step(back: true, from: .bot("b")) { _ in true } == .bot("a"))
        #expect(h.step(back: true, from: .bot("a")) { _ in true } == .inbox)
        #expect(h.step(back: true, from: .inbox) { _ in true } == nil)
        #expect(h.step(back: false, from: .inbox) { _ in true } == .bot("a"))
        h.visit(from: .bot("a"), to: .library(.files), at: t + 20)
        #expect(!h.canStep(back: false, from: .library(.files)) { _ in true })
    }

    @MainActor @Test func aChatInAMenuSaysWhatIsNew() async throws {
        let store = await Stage.app().store!
        func mark(_ state: BotState, _ detail: String? = nil, unread: Int = 0) -> String? {
            store.mark(of: .group(BotGroup(id: "g", name: "Trip", memberIds: [], threadId: "tg", status: GroupStatus(state: state, detail: detail), createdAt: .now, updatedAt: .now, unreadCount: unread)))
        }
        #expect(mark(.idle) == nil)
        #expect(mark(.idle, unread: 1) == "1 unread")
        #expect(mark(.working, unread: 3) == "3 unread")
        #expect(mark(.waitingApproval, unread: 3) == "Waiting for your approval")
        #expect(mark(.waitingApproval, BotStatus.asksDetail) == "Waiting for your answer")
    }

    @MainActor @Test func noRowMovesUnderThePointer() async throws {
        let app = await Stage.app(), store = app.store!
        func rows() -> [String] { app.chatLayout.parts.filter { $0.kind != .pinned }.flatMap(\.visible).map(\.id) }
        let before = rows()
        let last = try #require(store.bots.last { before.contains($0.id) && $0.id != before.first })
        var news = last
        news.lastActivityAt = .now.addingTimeInterval(600)
        app.pointerOverSidebar(true)
        store.upsertBot(news)
        #expect(rows() == before)
        app.pointerOverSidebar(false)
        #expect(rows() != before)
    }

    #if os(macOS)
    @MainActor @Test func quitAsksOnlyWhenWorkIsLost() async throws {
        let app = await Stage.app()
        var asked: [String] = []
        #expect(QuitQuestion.reply(app) { asked.append($0.informativeText); return true } == .terminateNow)
        #expect(asked.isEmpty)
        app.botUsingThisMac = { "Clover" }
        #expect(QuitQuestion.reply(app) { asked.append($0.informativeText); return false } == .terminateCancel)
        #expect(asked == ["Clover is using this Mac and has to stop."])
        #expect(QuitQuestion.reply(app) { _ in true } == .terminateNow)
    }
    #endif

    @Test func historySkipsWhatIsGoneOrOnlyPassed() {
        var h = NavHistory()
        let t = Date(timeIntervalSince1970: 0)
        h.visit(from: .inbox, to: .bot("a"), at: t)
        h.visit(from: .bot("a"), to: .bot("b"), at: t + 0.2)
        h.visit(from: .bot("b"), to: .bot("c"), at: t + 5)
        #expect(h.back == [.inbox, .bot("b")])
        #expect(h.step(back: true, from: .bot("c")) { $0 != .bot("b") } == .inbox)
    }
}

@Suite("Library pins")
struct LibraryPrefsTests {
    @Test func pinsFoldsAndOrder() throws {
        var p = LibraryPrefs()
        #expect(p.pinned == [.routines, .meetings, .tasks, .files, .pages, .skills, .usage])
        #expect(p.more.isEmpty)
        #expect(p.visible == p.pinned)
        p.setPinned(.usage, false)
        p.setPinned(.skills, false)
        p.setPinned(.usage, true)
        p.setPinned(.routines, false)
        #expect(p.pinned == [.meetings, .tasks, .files, .pages, .usage])
        p.showsMore = true
        #expect(p.visible == [.meetings, .tasks, .files, .pages, .usage, .routines, .skills])
        p.folded = true
        #expect(p.visible.isEmpty)

        let d = try #require(UserDefaults(suiteName: "library-test-\(UUID())"))
        #expect(LibraryPrefs.load(d) == LibraryPrefs())
        p.save(d)
        #expect(LibraryPrefs.load(d) == p)
        p.pins = []
        p.save(d)
        #expect(LibraryPrefs.load(d).pinned.isEmpty)
    }

    @Test func aNewPageIsPinnedOnce() throws {
        let d = try #require(UserDefaults(suiteName: "library-test-\(UUID())"))
        d.set(["files"], forKey: LibraryPrefs.pinsKey)
        d.set(LibraryPage.allCases.map(\.rawValue).filter { $0 != "meetings" }, forKey: LibraryPrefs.knownKey)
        var p = LibraryPrefs.load(d)
        #expect(p.pinned == [.meetings, .files])
        p.setPinned(.meetings, false)
        p.save(d)
        #expect(LibraryPrefs.load(d).pinned == [.files])
    }

    @Test func aFoldedHeaderCountsEveryPageInIt() async throws {
        let store = Fixtures.store()
        await store.meetings.load()
        let task = #"{"id":"t1","batchId":"x1","botId":"bot_pip","workerId":"bot_pip","threadId":"th","cardItemId":"c1","kind":"agent","title":"Look","prompt":"Do it","startedBy":"bot","report":"all","state":"running","createdAt":"2026-12-17T09:40:00Z","updatedAt":"2026-12-17T09:40:00Z","steps":2}"#
        store.apply(try AcornJSON.decoder.decode(EventEnvelope.self, from: Data(#"{"type":"task.updated","seq":1,"data":\#(task)}"#.utf8)).event)
        let meetings = LibraryPage.meetings.count(store), tasks = LibraryPage.tasks.count(store)
        #expect(meetings > 0 && tasks > 0)
        #expect(LibraryPage.allCases.count(store) == meetings + tasks)
        #expect([LibraryPage.files, .meetings].count(store) == meetings)
        let news = LibraryPage.allCases.news(store)
        #expect(news.contains("meeting") && news.contains("open task"))
        #expect([LibraryPage.files].news(store).isEmpty)
    }
}

@Suite("Rows of the chat list and new bots")
struct ChatRowTests {
    @Test func aGroupSaysThatItsTasksRun() throws {
        let store = Fixtures.store()
        let group = BotGroup(id: "g1", name: "Trip", memberIds: ["bot_pip", "bot_scout"], threadId: "thr_g", createdAt: .now, updatedAt: .now)
        let calm = store.spoken(.group(group), unread: 2)
        #expect(calm.hasPrefix("Trip, group of 2 bots") && calm.hasSuffix("2 unread") && !calm.contains("background"))
        let task = #"{"id":"t1","batchId":"x1","botId":"bot_pip","groupId":"g1","workerId":"bot_pip","threadId":"th","cardItemId":"c1","kind":"agent","title":"Look","prompt":"Do it","startedBy":"bot","report":"all","state":"running","createdAt":"2026-12-17T09:40:00Z","updatedAt":"2026-12-17T09:40:00Z","steps":2}"#
        store.apply(try AcornJSON.decoder.decode(EventEnvelope.self, from: Data(#"{"type":"task.updated","seq":1,"data":\#(task)}"#.utf8)).event)
        #expect(store.spoken(.group(group), unread: 0).contains("1 background task"))
    }

    nonisolated struct NoRoutines: HTTPTransport {
        func send(_ r: URLRequest) async throws -> (Data, HTTPURLResponse) {
            let fails = r.url!.path == "/api/routines"
            let bot = try JSONSerialization.data(withJSONObject: (JSONSerialization.jsonObject(with: Fixtures.data("bots")) as! [Any])[0])
            let refusal = Data(#"{"error":{"code":"invalid","message":"No such time."}}"#.utf8)
            return (fails ? refusal : bot, HTTPURLResponse(url: r.url!, statusCode: fails ? 400 : 200, httpVersion: nil, headerFields: nil)!)
        }
    }

    @Test func aRoutineOfTheTemplateThatFailsIsNamed() async throws {
        let store = AcornStore(account: Fixtures.account, transport: NoRoutines())
        let bot = try await store.createBot(BotInput(name: "Pip", avatar: Fixtures.bot("pip").avatar), routines: [RoutineInput(botId: "", name: "Morning mail", prompt: "Read it", triggers: [])])
        #expect(store.bots.map(\.id) == [bot.id])
        #expect(store.lastError?.message.contains("Morning mail") == true)
    }
}

@Suite("Pins as tiles")
struct PinGridTests {
    let steps = PinSteps(above: .inbox, pins: ["a", "b", "c", "d", "e"].map { .bot($0) }, below: .bot("x"), columns: 3)

    @Test func arrowsGoThroughTheTiles() {
        #expect(steps.step(.down, from: .inbox) == .bot("a"))
        #expect(steps.step(.right, from: .bot("a")) == .bot("b"))
        #expect(steps.step(.left, from: .bot("a")) == nil)
        #expect(steps.step(.down, from: .bot("b")) == .bot("e"))
        #expect(steps.step(.down, from: .bot("c")) == .bot("e"))
        #expect(steps.step(.down, from: .bot("d")) == .bot("x"))
        #expect(steps.step(.up, from: .bot("e")) == .bot("b"))
        #expect(steps.step(.up, from: .bot("b")) == .inbox)
        #expect(steps.step(.up, from: .bot("x")) == .bot("d"))
        #expect(steps.step(.up, from: .inbox) == nil)
        #expect(steps.step(.down, from: .bot("x")) == nil)
        #expect(PinSteps(above: .inbox, pins: [], below: .bot("x"), columns: 3).step(.down, from: .inbox) == nil)
    }

    @Test func columnsFollowTheWidth() {
        #expect(PinGrid.columns(in: 194, tile: 62, spacing: 4) == 3)
        #expect(PinGrid.columns(in: 193, tile: 62, spacing: 4) == 2)
        #expect(PinGrid.columns(in: 10, tile: 62, spacing: 4) == 1)
    }

    @Test func theStatusLeadsToTheOldestRequest() async throws {
        let store = Fixtures.store()
        await Fixtures.load(store, threadsFor: [])
        let open = try #require(store.pendingApprovals.first)
        var newer = open
        newer.id = "apr_newer"
        newer.createdAt = open.createdAt + 60
        store.apply(.approvalRequested(newer))
        var bot = try #require(store.bot(open.botId))
        bot.threadId = open.threadId
        bot.status.state = .waitingApproval
        #expect(store.pendingApprovals(thread: open.threadId).contains { $0.id == newer.id })
        #expect(store.waitingApproval(in: .bot(bot))?.id == open.id)
        bot.status.state = .thinking
        #expect(store.waitingApproval(in: .bot(bot)) == nil)
    }

    @Test func aChatKnowsTheRequestsOfItsOpenTasks() throws {
        let store = Fixtures.store()
        let bot = try TaskViewTests.task("a", "waiting"), group = try TaskViewTests.task("b", "waiting", group: "g1"), done = try TaskViewTests.task("c", "done")
        for t in [bot, group, done] { store.apply(.taskUpdated(t)) }
        for (i, t) in [bot, bot, group, done].enumerated() {
            store.apply(.approvalRequested(try ApprovalStackTests.req("r\(i)", ["threadId": t.threadId, "botId": t.botId])))
        }
        #expect(store.pendingApprovals(tasksOf: bot.botId).map(\.id) == ["r1", "r0"])
        #expect(store.pendingApprovals(tasksOf: "g1").map(\.id) == ["r2"])
        #expect(store.pendingApprovals(tasksOf: "nobody").isEmpty)
        var answered = try #require(store.pendingApprovals(tasksOf: bot.botId).first)
        answered.state = .allowed
        store.apply(.approvalResolved(answered))
        #expect(store.pendingApprovals(tasksOf: bot.botId).map(\.id) == ["r0"])
    }
}
