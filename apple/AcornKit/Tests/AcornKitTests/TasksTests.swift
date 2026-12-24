import Testing
import Foundation
@testable import AcornKit
import AcornFixtures

@Suite("Background tasks")
@MainActor
struct TasksTests {
    static func json(_ id: String, state: String = "running", minute: Int = 0, extra: String = "") -> String {
        #"{"id":"\#(id)","batchId":"x1","botId":"b1","workerId":"b2","threadId":"th-\#(id)","cardItemId":"c1","kind":"agent","title":"Job \#(id)","prompt":"Do it","startedBy":"bot","report":"all","state":"\#(state)","result":null,"error":null,"createdAt":"2026-12-22T10:00:00Z","updatedAt":"2026-12-22T10:0\#(minute):00Z","startedAt":"2026-12-22T10:00:00Z","finishedAt":null,"steps":2\#(extra)}"#
    }
    func event(_ type: String, _ data: String) throws -> ServerEvent {
        try AcornJSON.decoder.decode(EventEnvelope.self, from: Data(#"{"type":"\#(type)","seq":1,"data":\#(data)}"#.utf8)).event
    }
    func store() -> AcornStore { AcornStore(account: Fixtures.account, transport: FixtureTransport(fresh: true)) }

    @Test func eventsKeepTasksCurrent() throws {
        let s = store()
        for id in ["t1", "t2", "t3"] { s.apply(try event("task.updated", Self.json(id))) }
        #expect(s.tasks.map(\.id) == ["t3", "t2", "t1"])
        #expect(s.openTasks(chat: "b1").map(\.id) == ["t1", "t2", "t3"])
        #expect(s.tasks(ids: ["t2", "t1", "gone"]).map(\.id) == ["t2", "t1"])
        s.apply(try event("task.updated", Self.json("t1", state: "done", minute: 5, extra: #","activity":"x""#)))
        // An older answer that comes late does not bring it back to life.
        s.apply(try event("task.updated", Self.json("t1", state: "running", minute: 3)))
        #expect(s.task("t1")?.state == .done && s.openTasks.count == 2)
        #expect(s.isBusy(ownerId: "t2") && !s.isBusy(ownerId: "t1"))
        s.apply(try event("task.deleted", #"{"id":"t2"}"#))
        s.apply(try event("task.updated", Self.json("t2", minute: 9)))
        #expect(s.task("t2") == nil && s.deletedTasks == ["t2"])
    }

    /// The first event can carry a finer time than the ones after it.
    @Test func liveUpdatesAreNotTakenForOldOnes() throws {
        let s = store()
        let at = { (time: String, activity: String) in Self.json("t1", extra: #","activity":"\#(activity)""#).replacingOccurrences(of: "10:00:00Z\",\"startedAt", with: "\(time)Z\",\"startedAt") }
        s.apply(try event("task.updated", at("10:00:08.220731", "")))
        s.apply(try event("task.updated", at("10:00:08.22", "step 2")))
        s.apply(try event("task.updated", at("10:00:08.22", "step 3")))
        #expect(s.task("t1")?.line == "step 3")
    }

    @Test func groupTasksBelongToTheGroup() throws {
        let s = store()
        s.apply(try event("task.updated", Self.json("t1", extra: #","groupId":"g1""#)))
        #expect(s.openTasks(chat: "b1").isEmpty && s.openTasks(chat: "g1").count == 1)
    }

    @Test func lines() throws {
        func task(_ state: String, _ extra: String = "") throws -> BotTask {
            guard case .taskUpdated(let t) = try event("task.updated", Self.json("t", state: state, extra: extra)) else { throw CancellationError() }
            return t
        }
        #expect(try task("running").line == "Starting…")
        #expect(try task("running", #","activity":"Reading a.txt""#).line == "Reading a.txt")
        #expect(try task("waiting").line == "Needs your answer")
        #expect(try task("stopped", #","stoppedBy":"user""#).line == "Stopped by you")
        var done = try task("done")
        done.result = "\n---\n## **Best** price\nmore"
        #expect(done.line == "Best price")
        var failed = try task("failed")
        #expect(failed.line == "Failed")
        failed.exitCode = 3
        #expect(failed.line == "Ended with code 3")
        // A state from a newer server does not break the app.
        #expect(try task("dreaming").state == .running)
        #expect(done.duration(now: done.startedAt!.addingTimeInterval(90)) == 90)
    }

    @Test func itemsDecode() throws {
        func item(_ kind: String, _ data: String) throws -> Item {
            try AcornJSON.decoder.decode(Item.self, from: Data(#"{"id":"i","threadId":"t","seq":1,"kind":"\#(kind)","author":{"type":"bot","id":"b1"},"createdAt":"2026-12-22T10:00:00Z","status":"done","text":"x","data":\#(data)}"#.utf8))
        }
        guard case .tasks(let c) = try item("tasks", #"{"batchId":"x1","taskIds":["t1","t2"],"startedBy":"bot"}"#).payload else { Issue.record("no card"); return }
        #expect(c.taskIds == ["t1", "t2"])
        let r = try item("task_results", #"{"batchId":"x1","taskIds":["t1"],"done":1,"failed":0,"stopped":0}"#)
        guard case .taskResults(let d) = r.payload else { Issue.record("no results"); return }
        #expect(d.done == 1 && !AcornStore.isNews(r))
    }

    @Test func standInHasTheTasksThreadAndTheWorkersFace() throws {
        let s = store()
        s.apply(try event("task.updated", Self.json("t1", extra: #","activity":"Reading","canSteer":true"#)))
        let b = s.standIn(for: s.task("t1")!)
        #expect(b.id == "t1" && b.threadId == "th-t1" && b.status.state == .working && b.status.canSteer && b.status.detail == "Reading")
        #expect(s.thread(for: b).botId == "t1")
    }

    // MARK: Notifications

    func policyCtx(task: Bool = false) -> NotificationPolicy.Context {
        .init(botName: { _ in "Pip" }, botIdForThread: { $0 == "chat" ? "b1" : nil }, taskForThread: { task && $0 == "th-t1" ? "Compare hotels" : nil })
    }
    func alerts(trigger: String, thread: String, forUser: Bool?, _ c: NotificationPolicy.Context) -> [LocalAlert] {
        var p = NotificationPolicy()
        var start = TurnEvent(threadId: thread, botId: "b1", turnId: "x", trigger: trigger)
        start.forUser = forUser
        _ = p.handle(.turnStarted(start), c)
        _ = p.handle(.itemCreated(Item(id: "a", threadId: thread, seq: 1, turnId: "x", kind: .assistantMessage, author: Author(type: .bot),
                                       createdAt: Date(), status: .done, text: "Hotel B is best")), c)
        return p.handle(.turnCompleted(TurnEvent(threadId: thread, botId: "b1", turnId: "x", trigger: trigger, status: "completed")), c)
            .compactMap { if case .post(let a) = $0 { a } else { nil } }
    }

    @Test func resultsNotifyTheUserOnly() {
        #expect(alerts(trigger: "task_results", thread: "chat", forUser: true, policyCtx()).map(\.body) == ["Hotel B is best"])
        #expect(alerts(trigger: "task_results", thread: "chat", forUser: false, policyCtx()).isEmpty)
        // What a task says in its own thread is not news.
        #expect(alerts(trigger: "user", thread: "th-t1", forUser: true, policyCtx(task: true)).isEmpty)
        #expect(alerts(trigger: "task", thread: "th-t1", forUser: true, policyCtx(task: true)).isEmpty)
    }

    @Test func link() {
        let l = DeepLink.task("01AB")
        #expect(l.url.absoluteString == "acorn://task/01AB" && DeepLink(url: l.url) == l)
    }
}
