import Foundation
import SwiftUI
import Testing
@testable import AcornUI
import AcornKit
import AcornFixtures

@Suite("Background tasks in the app")
@MainActor
struct TaskViewTests {
    static func task(_ id: String, _ state: String, group: String? = nil, minute: Int = 1) throws -> BotTask {
        let g = group.map { #","groupId":"\#($0)""# } ?? ""
        let json = #"{"id":"\#(id)","batchId":"x","botId":"bot_pip","workerId":"bot_pip","threadId":"th-\#(id)","cardItemId":"c1","kind":"agent","title":"Job \#(id)","prompt":"Do it","startedBy":"bot","state":"\#(state)","createdAt":"2026-12-22T10:00:00Z","updatedAt":"2026-12-22T10:0\#(minute):00Z","startedAt":"2026-12-22T10:00:00Z","steps":0\#(g)}"#
        return try AcornJSON.decoder.decode(BotTask.self, from: Data(json.utf8))
    }
    func app(_ tasks: [BotTask]) async -> AppModel {
        let store = Fixtures.store()
        await Fixtures.load(store)
        for t in tasks { store.apply(.taskUpdated(t)) }
        return AppModel(store: store)
    }

    @Test func words() throws {
        let t = { (s: String...) in try s.enumerated().map { try Self.task("\($0)", $1) } }
        #expect(try TaskWords.open(t("running")) == "1 task running")
        #expect(try TaskWords.open(t("running", "running", "waiting", "queued")) == "2 tasks running · 1 needs you · 1 waiting to start")
        #expect(try TaskWords.summary(t("done", "running", "waiting")) == "1 of 3 finished · 1 needs you")
        #expect(try TaskWords.summary(t("done", "done")) == "All done")
        #expect(try TaskWords.summary(t("done", "failed", "stopped")) == "1 done · 1 failed · 1 stopped")
        #expect(TaskClock.format(8) == "8s" && TaskClock.format(185) == "3m 05s" && TaskClock.format(4800) == "1h 20m")
    }

    @Test func stepFollowsToolCallSetting() throws {
        var t = try Self.task("t1", "running")
        #expect(t.line(.hidden) == "Starting…" && t.line(.line) == "Starting…")
        t.activity = "t3_code: t3_thread_wait"
        t.steps = 3
        #expect(t.line(.steps) == "t3_code: t3_thread_wait")
        #expect(t.line(.line) == "Working · 3 steps")
        #expect(t.line(.hidden) == "Working")
        t.kind = .command
        #expect(t.line(.hidden) == "t3_code: t3_thread_wait")
        t.kind = .agent
        t.state = .waiting
        #expect(t.line(.hidden) == "Needs your answer")
    }

    @Test func opensBesideItsChat() async throws {
        let t = try Self.task("t1", "running")
        let app = await app([t])
        app.open(task: t)
        #if os(macOS)
        app.selection = .inbox
        app.open(task: t)
        #expect(app.selection == .bot("bot_pip") && app.openTask == "t1" && app.showsSidePanel)
        app.showsInspector = false
        app.selection = .bot("bot_scout")
        #expect(app.openTask == nil && !app.showsSidePanel)
        app.selection = .library(.tasks)
        app.open(task: t)
        #expect(app.selection == .library(.tasks) && app.openTask == "t1")
        #else
        #expect(app.phonePath == [.chat("bot_pip"), .task("t1")] && app.phoneTab == .bots)
        app.open(task: t)
        #expect(app.phonePath == [.chat("bot_pip"), .task("t1")])
        app.botsChanged(from: ["bot_pip"], to: ["bot_pip"])
        #expect(app.phonePath == [.chat("bot_pip"), .task("t1")])
        #endif
    }

    @Test func theCardReplacesTheCallThatMadeIt() {
        let call = { (tool: String, s: ItemStatus) in
            Item(id: tool, threadId: "t", seq: 1, kind: .toolCall, author: Author(type: .bot, id: "b"), createdAt: Date(), status: s, text: "x",
                 data: .object(["toolCallId": .string("1"), "title": .string("acorn: \(tool)"), "kind": .string("other"), "status": .string("completed"),
                                "server": .string("acorn"), "tool": .string(tool)]))
        }
        #expect(ThreadLayout.rows(for: [call("task_start", .done)]).isEmpty)
        #expect(ThreadLayout.rows(for: [call("task_start", .error)]).count == 1 && ThreadLayout.rows(for: [call("task_start", .streaming)]).count == 1)
        #expect(ThreadLayout.rows(for: [call("task_list", .done)]).count == 1)
    }

    @Test func aRequestAskedAgainShowsOnce() {
        let ask = { (id: String, s: ItemStatus, text: String) in Item(id: id, threadId: "t", seq: 1, kind: .approval, author: Author(type: .system), createdAt: Date(), status: s, text: text) }
        #expect(ThreadLayout.askedAgain([ask("1", .cancelled, "Make"), ask("2", .cancelled, "Make"), ask("3", .streaming, "Make")]) == ["1", "2"])
        #expect(ThreadLayout.askedAgain([ask("1", .cancelled, "Make"), ask("2", .done, "Other"), ask("3", .done, "Other")]).isEmpty)
    }

    @Test func unreadResultsStayHidden() {
        let item = { (s: ItemStatus) in Item(id: "r", threadId: "t", seq: 1, kind: .taskResults, author: Author(type: .system), createdAt: Date(), status: s, text: "x") }
        #expect(ThreadLayout.rows(for: [item(.queued)]).isEmpty && ThreadLayout.rows(for: [item(.cancelled)]).isEmpty)
        #expect(ThreadLayout.rows(for: [item(.done)]).count == 1)
    }

    #if os(macOS)
    @Test(arguments: [("running", "Stop"), ("failed", "Try Again")])
    func theMenuBesideTheMainButtonDoesNotRepeatIt(state: String, main: String) async throws {
        let task = try Self.task("t1", state)
        let app = await app([task])
        let store = try #require(app.store)
        func items(besideMainButton: Bool) -> [NSMenuItem] {
            let menu = NSHostingMenu(rootView: TaskMenuItems(task: task, inside: true, besideMainButton: besideMainButton).environment(app).environment(store))
            menu.update()
            return menu.items
        }
        #expect(items(besideMainButton: false).contains { $0.title == main })
        let beside = items(besideMainButton: true)
        #expect(beside.contains { $0.title == "Show in Chat" })
        #expect(!beside.contains { $0.title == main })
        #expect(beside.last?.isSeparatorItem == false)
    }
    #endif
}
