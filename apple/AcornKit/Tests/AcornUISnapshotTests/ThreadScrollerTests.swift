#if os(macOS)
import AppKit
import SwiftUI
import Testing
@testable import AcornKit
@testable import AcornUI
import AcornFixtures

nonisolated private final class PagesTransport: HTTPTransport, @unchecked Sendable {
    private let lock = NSLock()
    private var _asked: [String] = []
    private var _refuses = false
    private var _held: Set<String> = []
    private var _waiting: Set<String> = []

    var asked: [String] { lock.withLock { _asked } }
    var refuses: Bool {
        get { lock.withLock { _refuses } }
        set { lock.withLock { _refuses = newValue } }
    }
    var waiting: Set<String> { lock.withLock { _waiting } }
    func hold(_ thread: String) { lock.withLock { _ = _held.insert(thread) } }
    func release(_ thread: String) { lock.withLock { _ = _held.remove(thread) } }

    static func item(_ thread: String, _ seq: Int, by author: String = "bot") -> [String: Any] {
        ["id": "\(thread)-\(seq)", "threadId": thread, "seq": seq, "kind": author == "bot" ? "assistant_message" : "user_message",
         "author": ["type": author], "createdAt": "2026-12-18T12:00:00Z", "status": "done", "text": "Message \(seq)"]
    }

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        let url = request.url!, parts = url.pathComponents
        guard parts.count == 5, parts[2] == "threads", parts[4] == "items" else { return try await FixtureTransport().send(request) }
        let thread = parts[3], query = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems ?? []
        func number(_ name: String) -> Int? { query.first { $0.name == name }?.value.flatMap(Int.init) }
        while lock.withLock({ _held.contains(thread) }) {
            lock.withLock { _ = _waiting.insert(thread) }
            await withCheckedContinuation { go in DispatchQueue.global().asyncAfter(deadline: .now() + 0.005) { go.resume() } }
        }
        func respond(_ json: Any, _ status: Int = 200) throws -> (Data, HTTPURLResponse) {
            (try JSONSerialization.data(withJSONObject: json), HTTPURLResponse(url: url, statusCode: status, httpVersion: "HTTP/1.1", headerFields: ["Content-Type": "application/json"])!)
        }
        let before = number("before")
        if before != nil {
            lock.withLock { _asked.append(thread) }
            if refuses { return try respond(["error": ["code": "invalid_input", "message": "No."]], 400) }
        }
        let end = (before ?? 301) - 1, start = max(1, end - (number("limit") ?? 50) + 1)
        return try respond(["items": end < 1 ? [] : (start...end).map { Self.item(thread, $0) }, "hasMore": start > 1])
    }
}

@MainActor
@Suite(.serialized, .timeLimit(.minutes(2)))
struct ThreadScrollerTests {
    private final class Page: NSView {
        override var isFlipped: Bool { true }
    }

    private let server = PagesTransport()
    private let store: AcornStore
    private let scroller = ThreadScroller()
    private let scroll = NSScrollView(frame: NSRect(x: 0, y: 0, width: 700, height: 800))
    private let page = Page(frame: NSRect(x: 0, y: 0, width: 700, height: 800))
    private let last = Box<ThreadScroller.Metrics?>(nil)

    private final class Box<T> {
        var value: T
        init(_ value: T) { self.value = value }
    }

    init() {
        store = AcornStore(account: Fixtures.account, transport: server)
        scroll.automaticallyAdjustsContentInsets = false
        scroll.documentView = page
        scroller.handle.attach(page)
    }

    private var offset: CGFloat { scroll.contentView.bounds.origin.y }
    private var end: CGFloat { page.frame.height - 800 }

    private func thread(_ id: String = "t") -> ThreadStore { ThreadStore(threadId: id, botId: "b", store: store) }

    private func metrics() -> ThreadScroller.Metrics {
        .init(content: page.frame.height, container: scroll.contentView.bounds.size, offset: offset, bottomInset: 0, topInset: 0)
    }

    private func report() {
        let new = metrics(), old = last.value ?? new
        last.value = new
        scroller.scrolled(from: old, to: new)
    }

    private func layOut(extra: CGFloat = 0) {
        let rows = scroller.rows
        for row in rows { scroller.room.note(row.id, 86) }
        page.setFrameSize(NSSize(width: 700, height: scroller.room.space(0..<rows.count) + 46 + extra))
        report()
    }

    private func wheel(by d: CGFloat) {
        scroller.handle.move(by: d)
        NotificationCenter.default.post(name: NSScrollView.didLiveScrollNotification, object: scroll)
        report()
    }

    private func open(_ thread: ThreadStore) async {
        await scroller.open(thread)
        layOut()
        await scroller.settle()
        report()
    }

    private func search(_ goal: ThreadScroller.Goal?) async throws -> (jump: Task<Bool, any Error>, letGo: () -> Void) {
        let (gate, open) = AsyncStream<Void>.makeStream(), scroller = scroller
        var looks = false
        let jump = Task {
            try await scroller.travel {
                looks = true
                for await _ in gate {}
                return goal
            }
        }
        try await until("the jump looks for its goal") { looks }
        return (jump, { open.finish() })
    }

    private func write(_ thread: ThreadStore, seq: Int, by author: String = "bot") throws {
        let data = try JSONSerialization.data(withJSONObject: PagesTransport.item("t", seq, by: author))
        thread.upsert(try AcornJSON.decoder.decode(Item.self, from: data))
    }

    @Test func aChatOpensAtItsEndAndStaysThere() async throws {
        let thread = thread()
        await open(thread)
        #expect(scroller.mode == .following)
        #expect(offset == end)
        layOut(extra: 500)
        #expect(offset == end)
        scroll.setFrameSize(NSSize(width: 700, height: 600))
        report()
        #expect(offset == page.frame.height - 600)
    }

    @Test func theReaderLeavesTheEndWhileTheBotWrites() async throws {
        let thread = thread()
        await open(thread)
        layOut(extra: 20)
        wheel(by: -120)
        #expect(scroller.mode == .reading && !scroller.isFarUp)
        let there = offset
        layOut(extra: 400)
        #expect(offset == there && scroller.mode == .reading)
        #expect(scroller.isFarUp)
        wheel(by: end - offset)
        #expect(scroller.mode == .following)
        layOut(extra: 900)
        #expect(offset == end)
    }

    @Test func pageUpInTheMessageFieldIsTheReaderToo() async throws {
        let thread = thread()
        await open(thread)
        layOut(extra: 20)
        let before = offset
        scroller.page(.up)
        #expect(scroller.mode == .reading && offset == before - 760)
        report()
        layOut(extra: 300)
        #expect(scroller.mode == .reading)
        scroller.page(.end)
        report()
        #expect(offset == end && scroller.mode == .following)
    }

    @Test func whoWritesIsAtTheEnd() async throws {
        let thread = thread()
        await open(thread)
        wheel(by: -2_000)
        try write(thread, seq: 301)
        scroller.changed()
        #expect(scroller.mode == .reading)
        try write(thread, seq: 302, by: "user")
        scroller.changed()
        #expect(scroller.mode == .following)
        layOut()
        #expect(offset == end)
    }

    @Test func aJumpEndsAtItsRowAndNotAtTheEnd() async throws {
        let thread = thread()
        await open(thread)
        let rows = scroller.rows, id = rows[20].id
        #expect(try await scroller.travel { .row(20, in: rows, .start(0.1)) })
        #expect(scroller.mode == .reading)
        let y = try #require(scroller.room.offset(of: id, .start(0.1)))
        #expect(abs(offset - y) < 1 && offset < end - 1_000)
        #expect(try await scroller.travel { .end })
        #expect(scroller.mode == .following && offset == end)
    }

    @Test func aJumpLeadsBackToWhereItBegan() async throws {
        let thread = thread()
        await open(thread)
        wheel(by: -2_500)
        let rows = scroller.rows, there = try #require(scroller.room.spot)
        #expect(!scroller.canGoBack)
        #expect(try await scroller.travel(remembersStart: true) { .row(5, in: rows, .start(0.1)) })
        #expect(try await scroller.travel(remembersStart: true) { .row(8, in: rows, .start(0.1)) })
        #expect(scroller.canGoBack)
        layOut()
        try await scroller.goToStartOfJump()
        let back = try #require(scroller.room.spot)
        #expect(back.row == there.row && abs(back.into - there.into) < 0.03 && scroller.mode == .reading && !scroller.canGoBack)
    }

    @Test func fromTheEndTheButtonToTheEndLeadsBack() async throws {
        let thread = thread()
        await open(thread)
        let rows = scroller.rows
        #expect(!scroller.isFarUp)
        #expect(try await scroller.travel(remembersStart: true) { .row(8, in: rows, .start(0.1)) })
        report()
        #expect(scroller.isFarUp && !scroller.canGoBack)
        #expect(try await scroller.travel { .end })
        #expect(!scroller.canGoBack)
    }

    @Test func aJumpFromFarUpToTheLastScreenLeadsBackToo() async throws {
        let thread = thread()
        await open(thread)
        wheel(by: -2_500)
        let rows = scroller.rows, there = try #require(scroller.room.spot)
        #expect(try await scroller.travel(remembersStart: true) { .row(rows.count - 2, in: rows, .start(0.1)) })
        report()
        #expect(scroller.mode == .following && offset == end && scroller.canGoBack)
        layOut()
        try await scroller.goToStartOfJump()
        let back = try #require(scroller.room.spot)
        #expect(back.row == there.row && abs(back.into - there.into) < 0.03 && scroller.mode == .reading && !scroller.canGoBack)
    }

    @Test func aSecondJumpWhileTheFirstStillLooksKeepsTheStart() async throws {
        let thread = thread()
        await open(thread)
        wheel(by: -2_500)
        let rows = scroller.rows, there = try #require(scroller.room.spot)
        let (gate, open) = AsyncStream<Void>.makeStream(), scroller = scroller
        var looks = false
        let first = Task {
            try await scroller.travel(remembersStart: true) {
                looks = true
                for await _ in gate {}
                return .row(20, in: rows, .start(0.1))
            }
        }
        try await until("the first jump looks for its goal") { looks }
        #expect(try await scroller.travel(remembersStart: true) { .row(5, in: rows, .start(0.1)) })
        open.finish()
        _ = try await first.value
        #expect(scroller.canGoBack)
        layOut()
        try await scroller.goToStartOfJump()
        let back = try #require(scroller.room.spot)
        #expect(back.row == there.row && abs(back.into - there.into) < 0.03)
    }

    @Test func aMessageThatOpensKeepsItsPlace() async throws {
        let thread = thread()
        await open(thread)
        let there = offset
        scroller.keepsPlaceWhileTextGrows()
        layOut(extra: 900)
        #expect(offset == there && scroller.mode == .reading)
    }

    @Test func aJumpToNothingChangesNothing() async throws {
        struct Broken: Error {}
        let thread = thread()
        await open(thread)
        #expect(try await scroller.travel { nil } == false)
        #expect(scroller.mode == .following && offset == end)
        await #expect(throws: Broken.self) { try await scroller.travel { throw Broken() } }
        #expect(scroller.mode == .following)
        wheel(by: -1_000)
        await #expect(throws: Broken.self) { try await scroller.travel { throw Broken() } }
        #expect(scroller.mode == .reading)
    }

    @Test func afterAJumpToNothingTheThreadIsAtItsNewEnd() async throws {
        let thread = thread()
        await open(thread)
        let first = try await search(nil)
        layOut(extra: 600)
        #expect(offset < end)
        #expect(try await scroller.travel { nil } == false)
        first.letGo()
        _ = try await first.jump.value
        #expect(scroller.mode == .following && offset == end)
    }

    @Test func aTurnOfTheWheelDuringASearchIsNotUndone() async throws {
        let thread = thread()
        await open(thread)
        let there = end - 700
        #expect(try await scroller.travel {
            wheel(by: -700)
            return nil
        } == false)
        #expect(scroller.mode == .reading && offset == there)
    }

    @Test func aPullBeyondTheEndStillFollows() async throws {
        let thread = thread()
        await open(thread)
        func pull(from: CGFloat, to: CGFloat) {
            var old = metrics(), new = old
            old.offset += from
            new.offset += to
            scroller.scrolled(from: old, to: new)
        }
        scroller.touched(true)
        pull(from: 0, to: 60)
        pull(from: 60, to: 40)
        scroller.touched(false)
        pull(from: 40, to: 0)
        #expect(scroller.mode == .following)
        layOut(extra: 300)
        #expect(offset == end)
    }

    @Test func theNewestJumpWins() async throws {
        let thread = thread()
        await open(thread)
        let rows = scroller.rows
        let first = try await search(.row(40, in: rows, .start(0.1)))
        #expect(try await scroller.travel { .row(10, in: rows, .start(0.1)) })
        first.letGo()
        _ = try await first.jump.value
        let y = try #require(scroller.room.offset(of: rows[10].id, .start(0.1)))
        #expect(abs(offset - y) < 1)
    }

    @Test func aFingerEndsAJump() async throws {
        let thread = thread()
        await open(thread)
        let before = offset
        let search = try await search(.row(5, in: scroller.rows, .start(0.1)))
        scroller.touched(true)
        #expect(scroller.mode == .reading)
        search.letGo()
        _ = try await search.jump.value
        #expect(offset == before && scroller.mode == .reading)
    }

    @Test func aFailedPageIsNotAskedForAgainAndAgain() async throws {
        let thread = thread()
        await open(thread)
        #expect(server.asked.isEmpty)
        server.refuses = true
        wheel(by: -(offset - 100))
        try await until("the error") { scroller.olderError != nil }
        for _ in 0..<20 { wheel(by: 5) }
        try await Task.sleep(for: .milliseconds(200))
        #expect(server.asked.count == 1)
        #expect(store.lastError == nil)

        wheel(by: 2_000)
        wheel(by: -2_000)
        try await until("the second try") { server.asked.count == 2 && scroller.olderError != nil }

        server.refuses = false
        scroller.retryOlder()
        #expect(scroller.olderError == nil)
        try await until("the page") { thread.firstSeq == 191 }
    }

    @Test func aChatThatWasLeftDoesNotMoveTheNext() async throws {
        let slow = thread("slow"), next = thread(), scroller = scroller
        server.hold("slow")
        let left = Task { await scroller.open(slow); await scroller.settle() }
        try await until("the first page is asked for") { server.waiting.contains("slow") }
        left.cancel()
        await open(next)
        wheel(by: -1_500)
        let there = offset
        server.release("slow")
        await left.value
        #expect(scroller.mode == .reading && offset == there)
        #expect(scroller.rows.contains { $0.contains(itemId: "t-300") })
    }

    private var screenIsCovered: Bool {
        let room = scroller.room, built = room.range()
        let from = built.lowerBound == 0 ? 0 : room.space(0..<built.lowerBound)
        let to = built.upperBound == room.ids.count ? CGFloat.infinity : room.space(0..<built.upperBound)
        return from <= offset + 40 && to >= offset + 760
    }

    private func soon(_ holds: () -> Bool) async throws -> Bool {
        let end = ContinuousClock.now + .milliseconds(1_500)
        while !holds(), ContinuousClock.now < end { try await Task.sleep(for: .milliseconds(10)) }
        return holds()
    }

    @Test func aChatMovedOffItsEndRightAfterAResizeIsNotBlank() async throws {
        let thread = thread()
        await open(thread)
        layOut(extra: 200)
        scroller.handle.move(by: -3_500)
        report()
        #expect(try await soon { screenIsCovered && offset == end })
        #expect(scroller.mode == .following)
    }

    @Test func aChatMovedWithoutAWordFromTheScrollViewIsNotBlank() async throws {
        let thread = thread()
        await open(thread)
        scroller.handle.move(by: -3_500)
        #expect(try await soon { screenIsCovered })
    }

    @Test func aReturnToManyNewMessagesShowsNoBlankPage() async throws {
        await store.refreshAll()
        var bot = try #require(store.bot("fern"))
        (bot.lastReadSeq, bot.unreadCount) = (300, 0)
        store.apply(.botUpdated(bot))
        let thread = store.thread(for: bot)
        thread.opened()
        await open(thread)
        #expect(scroller.mode == .following)
        AppPresence.shared.force(false)
        defer { AppPresence.shared.force(true) }
        for seq in 301...360 { try write(thread, seq: seq) }
        scroller.changed()
        page.setFrameSize(NSSize(width: 700, height: scroller.room.space(0..<scroller.rows.count) + 46))
        report()
        #expect(screenIsCovered)
        AppPresence.shared.force(true)
        scroller.returned()
        #expect(scroller.mode == .reading && scroller.room.ids[scroller.room.range()].contains(ThreadRow.newMessagesId))
        #expect(screenIsCovered)
    }

    @Test func aRowThatNeverComesDoesNotKeepTheChatBlank() async throws {
        let thread = thread()
        await open(thread)
        wheel(by: -300)
        scroller.room.go(to: "gone", .start(0.1))
        scroller.handle.move(by: -3_500)
        report()
        #expect(try await soon { screenIsCovered })
    }

    private func show(_ page: some View) -> NSWindow {
        let window = NSWindow(contentRect: NSRect(x: -20000, y: -20000, width: 760, height: 700), styleMask: [.borderless], backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.contentView = NSHostingView(rootView: page.environment(store).environment(AppModel(store: store)))
        window.orderUnseen()
        return window
    }

    private func find(_ view: NSView?) -> NSScrollView? {
        guard let view else { return nil }
        if let s = view as? NSScrollView, (s.documentView?.frame.height ?? 0) > 1_000 { return s }
        for v in view.subviews { if let s = find(v) { return s } }
        return nil
    }

    private final class Turn: ObservableObject { @Published var page = "chat" }

    private struct Pages: View {
        var bot: Bot
        @ObservedObject var turn: Turn
        @State private var keeper = PageKeeper(forgetsWhenMemoryIsLow: false)

        var body: some View {
            ZStack {
                if turn.page == "chat" { KeptPage(id: "chat") { ChatPage(id: bot.id) } } else { KeptPage(id: "other") { Text("Other") } }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background { PageStage(keeper: keeper) }
            .environment(\.pageKeeper, keeper)
        }
    }

    @Test func theStatusIsThereAgainWhenTheChatComesBack() async throws {
        await store.refreshAll()
        let bot = try #require(store.bot("fern")), turn = Turn()
        store.apply(.botStatus(BotStatusEvent(botId: bot.id, status: BotStatus(state: .thinking))))
        let window = show(Pages(bot: bot, turn: turn))
        defer { window.orderOut(nil) }
        func height() -> CGFloat { find(window.contentView)?.documentView?.frame.height ?? 0 }
        try await until("the thread") { store.thread(for: bot).loaded && height() > 1_000 }
        try await Task.sleep(for: .milliseconds(1_500))
        let there = height()
        store.apply(.botStatus(BotStatusEvent(botId: bot.id, status: BotStatus(state: .idle))))
        try await Task.sleep(for: .milliseconds(3_000))
        let without = height()
        #expect(there > without + 10)
        store.apply(.botStatus(BotStatusEvent(botId: bot.id, status: BotStatus(state: .thinking))))
        try await until("the status") { height() > without + 10 }
        turn.page = "other"
        try await until("the other page") { find(window.contentView) == nil }
        try await Task.sleep(for: .milliseconds(300))
        turn.page = "chat"
        try await until("the chat") { find(window.contentView) != nil }
        try await Task.sleep(for: .milliseconds(300))
        #expect(height() > without + 10)
    }

    @Test func theThreadOnScreenFollowsItsEnd() async throws {
        await store.refreshAll()
        let bot = try #require(store.bot("fern"))
        let window = show(ThreadView(bot: bot))
        defer { window.orderOut(nil) }
        let thread = store.thread(for: bot)
        try await until("the thread") { thread.loaded && find(window.contentView) != nil }
        let shown = try #require(find(window.contentView))
        func missing() -> CGFloat {
            let clip = shown.contentView
            return clip.constrainBoundsRect(CGRect(origin: CGPoint(x: 0, y: 1e7), size: clip.bounds.size)).origin.y - clip.bounds.origin.y
        }
        try await until("the end") { abs(missing()) < 2 }
        try await Task.sleep(for: .milliseconds(600))
        #expect(abs(missing()) < 2)
        let height = shown.documentView!.frame.height
        for seq in 301...304 {
            var json = PagesTransport.item(bot.threadId, seq)
            json["text"] = String(repeating: "A long line of an answer. ", count: 60)
            store.apply(.itemCreated(try AcornJSON.decoder.decode(Item.self, from: JSONSerialization.data(withJSONObject: json))))
            try await Task.sleep(for: .milliseconds(60))
        }
        try await until("the longer thread") { shown.documentView!.frame.height > height + 200 }
        try await until("the end again") { abs(missing()) < 2 }
        #expect(abs(missing()) < 2)
        window.setContentSize(NSSize(width: 760, height: 560))
        try await Task.sleep(for: .milliseconds(50))
        shown.contentView.setBoundsOrigin(CGPoint(x: 0, y: shown.contentView.bounds.origin.y - 6_000))
        #expect(try await soon { abs(missing()) < 2 })
    }
}

@MainActor
@Suite("The mark of a jump")
struct JumpMarkTests {
    @Test func itStaysUntilTheNextClick() throws {
        let focus = ThreadFocus()
        focus.markUntilNextClick("a")
        focus.markUntilNextClick("b")
        #expect(focus.markedItemId == "b")
        let click = try #require(NSEvent.mouseEvent(with: .leftMouseDown, location: .zero, modifierFlags: [], timestamp: 0, windowNumber: 0,
                                                    context: nil, eventNumber: 0, clickCount: 1, pressure: 1))
        NSApplication.shared.sendEvent(click)
        #expect(focus.markedItemId == nil)
    }
}
#endif
