#if os(macOS)
import AcornFixtures
import AcornKit
import AppKit
import SwiftUI
import Testing
@testable import AcornUI

@MainActor
@Suite("Requests in a window", .serialized)
struct ApprovalKeysTests {
    nonisolated final class Server: HTTPTransport, @unchecked Sendable {
        private let lock = NSLock()
        private var asked: [String] = []
        private var refuses = false
        var answered: [String] { lock.withLock { asked } }
        func refuse(_ on: Bool) { lock.withLock { refuses = on } }
        func send(_ r: URLRequest) async throws -> (Data, HTTPURLResponse) {
            guard r.httpMethod == "POST", r.url!.pathComponents.dropLast().last == "approvals" else { return try await FixtureTransport().send(r) }
            let fails = lock.withLock { asked.append(r.url!.lastPathComponent); return refuses }
            return (Data(), HTTPURLResponse(url: r.url!, statusCode: fails ? 500 : 204, httpVersion: nil, headerFields: nil)!)
        }
    }

    private let server = Server()
    private let store: AcornStore
    private let app: AppModel

    init() {
        store = AcornStore(account: Fixtures.account, transport: server)
        app = AppModel(store: store)
    }

    private func bot() async throws -> Bot {
        await store.refreshAll()
        for var a in store.pendingApprovals {
            a.state = .denied
            store.apply(.approvalResolved(a))
        }
        for task in store.tasks { store.apply(.taskDeleted(id: task.id)) }
        return try #require(store.bot("fern"))
    }

    private func task(_ id: String, of bot: Bot) throws -> BotTask {
        let json = ["id": id, "botId": bot.id, "workerId": bot.id, "threadId": "thread-" + id, "kind": "agent", "title": "Task " + id, "state": "waiting",
                    "createdAt": "2026-12-20T10:00:00Z", "updatedAt": "2026-12-20T10:00:00Z"]
        let task = try AcornJSON.decoder.decode(BotTask.self, from: JSONSerialization.data(withJSONObject: json))
        store.apply(.taskUpdated(task))
        return task
    }

    private func ask(_ id: String, _ bot: Bot, thread: String) throws {
        store.apply(.approvalRequested(try ApprovalStackTests.req(id, ["botId": bot.id, "threadId": thread])))
    }

    private func show(_ page: some View, width: CGFloat = 760) -> BarWindow {
        let size = CGSize(width: width, height: 700), window = BarWindow(size: size, styleMask: [.borderless])
        window.contentView = NSHostingView(rootView: page.environment(store).environment(app))
        window.setContentSize(size)
        window.orderUnseen()
        return window
    }

    private func commandReturn(isHeld: Bool = false, in window: NSWindow) throws -> NSEvent {
        try #require(NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: .command, timestamp: 0, windowNumber: window.windowNumber,
                                      context: nil, characters: "\r", charactersIgnoringModifiers: "\r", isARepeat: isHeld, keyCode: 36))
    }

    private func press(in window: NSWindow) async throws {
        let key = try commandReturn(in: window)
        try await until("the window takes the key") { window.performKeyEquivalent(with: key) }
    }

    private func holds(_ request: String) -> Bool { app.approvalKeys.holder?.request == request }

    @Test func theRequestOfATaskStaysWhenANewerOneArrives() async throws {
        let bot = try await bot()
        let first = try task("one", of: bot), second = try task("two", of: bot)
        try ask("r1", bot, thread: first.threadId)
        let window = show(ThreadView(bot: bot))
        defer { window.orderOut(nil) }
        try await until("the first request has the keys") { holds("r1") }
        try ask("r2", bot, thread: second.threadId)
        try ask("r3", bot, thread: bot.threadId)
        await Snapshot.spin(0.5)
        #expect(holds("r1"))
        try await press(in: window)
        try await until("the server is asked") { !server.answered.isEmpty }
        #expect(server.answered == ["r1"])
        try await until("the next one has the keys") { holds("r3") || holds("r2") }
    }

    @Test func aTaskThatIsOpenedBesideTheChatTakesTheKeysFromTheChat() async throws {
        let bot = try await bot()
        let first = try task("one", of: bot), second = try task("two", of: bot)
        try ask("r1", bot, thread: first.threadId)
        try ask("r2", bot, thread: second.threadId)
        func page(open: Bool) -> some View {
            HStack(spacing: 0) {
                ThreadView(bot: bot)
                if open { ThreadView(task: first, standIn: store.standIn(for: first), takesCommands: false) }
            }
            .environment(store).environment(app)
        }
        let window = show(page(open: false), width: 1200)
        defer { window.orderOut(nil) }
        try await until("the newest has the keys") { holds("r2") }
        window.contentView = NSHostingView(rootView: page(open: true))
        try await until("the open task has the keys") { holds("r1") }
        try await press(in: window)
        try await until("the server is asked") { !server.answered.isEmpty }
        #expect(server.answered == ["r1"])
    }

    @Test func aSideQuestionAndATaskDoNotShareTheKeys() async throws {
        let bot = try await bot(), side = SideChat(id: "side", botId: bot.id, threadId: "thread-side")
        let work = try task("one", of: bot)
        try ask("r1", bot, thread: work.threadId)
        let window = show(HStack(spacing: 0) { ThreadView(bot: bot); ThreadView(side: side, standIn: store.standIn(for: side)) }, width: 1200)
        defer { window.orderOut(nil) }
        try await until("the task has the keys") { holds("r1") }
        try ask("r2", bot, thread: side.threadId)
        await Snapshot.spin(0.5)
        #expect(holds("r1"))
        try await press(in: window)
        try await until("the server is asked") { !server.answered.isEmpty }
        await Snapshot.spin(0.3)
        #expect(server.answered == ["r1"])
        try await until("the side question has the keys") { holds("r2") }
        try await press(in: window)
        try await until("the server is asked again") { server.answered == ["r1", "r2"] }
    }

    @Test func aHeldKeyAnswersOnlyOnce() async throws {
        let list = try [ApprovalStackTests.req("r1"), ApprovalStackTests.req("r2", ["botId": "b2"])]
        let window = show(VStack { ApprovalList(approvals: list) }.approvalKeys(for: list, in: app.approvalKeys).frame(width: 520), width: 520)
        defer { window.orderOut(nil) }
        try await until("a card has the keys") { holds("r1") }
        let held = try commandReturn(isHeld: true, in: window), current = ApprovalKeys.event
        try await until("the window takes the held key") {
            ApprovalKeys.event = { held }
            defer { ApprovalKeys.event = current }
            return ApprovalKeys.isHeldDown && window.performKeyEquivalent(with: held)
        }
        await Snapshot.spin(0.3)
        #expect(server.answered.isEmpty)
        try await press(in: window)
        try await until("the server is asked") { server.answered == ["r1"] }
    }

    @Test func aLateClickDoesNotAnswerTheCardThatCameUnderIt() async throws {
        func page(_ id: String, pause: Duration) throws -> some View {
            let list = [try ApprovalStackTests.req(id)]
            return VStack { ApprovalList(approvals: list) }.approvalKeys(for: list)
                .frame(width: 520, height: 700, alignment: .topLeading).environment(store).environment(app).environment(\.lateClickPause, pause)
        }
        let window = show(Color.clear, width: 520)
        defer { window.orderOut(nil) }
        window.contentView = NSHostingView(rootView: try page("r1", pause: .zero))
        await Snapshot.spin(1)
        func clickOnAllow() async -> CGPoint? {
            let before = server.answered.count
            for y in stride(from: CGFloat(694), to: 300, by: -8) {
                await window.click(CGPoint(x: 60, y: y))
                if server.answered.count > before { return CGPoint(x: 60, y: y - 3) }
            }
            return nil
        }
        let point = try #require(await clickOnAllow())
        #expect(server.answered == ["r1"])

        window.contentView = NSHostingView(rootView: try page("r2", pause: .seconds(3)))
        await Snapshot.spin(0.15)
        await window.click(point)
        await Snapshot.spin(0.1)
        #expect(server.answered == ["r1"])

        server.refuse(true)
        try await until("the click counts again") { await window.click(point); return server.answered.count > 1 }
        var moved: CGPoint?
        try await until("the moved button counts") { moved = await clickOnAllow(); return moved != nil }
        let tries = server.answered.count
        await Snapshot.spin(0.1)
        await window.click(try #require(moved))
        await Snapshot.spin(0.1)
        #expect(server.answered.count == tries, "the request came back after a failed answer")
        try await until("the click counts again") { await clickOnAllow() != nil }
    }
}
#endif
