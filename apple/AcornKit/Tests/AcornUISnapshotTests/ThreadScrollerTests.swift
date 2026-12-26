#if os(macOS)
import AppKit
import SwiftUI
import Testing
@testable import AcornKit
@testable import AcornUI
import AcornFixtures

/// A server with long threads. It can refuse pages, and hold a thread back.
nonisolated private final class PagesTransport: HTTPTransport, @unchecked Sendable {
    private let lock = NSLock()
    private var _asked: [String] = []
    private var _refuses = false
    private var _held: Set<String> = []
    private var _waiting: Set<String> = []

    /// The threads whose older pages were asked for.
    var asked: [String] { lock.withLock { _asked } }
    var refuses: Bool {
        get { lock.withLock { _refuses } }
        set { lock.withLock { _refuses = newValue } }
    }
    /// The threads that were asked for while they are held back.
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
        // An answer that comes although nobody waits for it any more: a sleep would end with the task.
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

/// What moves a thread, on a real scroll view without the views of the thread.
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

    /// What SwiftUI tells after each layout or scroll.
    private func report() {
        let new = metrics(), old = last.value ?? new
        last.value = new
        scroller.scrolled(from: old, to: new)
    }

    /// The rows are laid out, each 86 points high.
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

    /// A jump that looks for its goal until it is let go.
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
        // An answer grows.
        layOut(extra: 500)
        #expect(offset == end)
        // The window gets lower, and the message field higher.
        scroll.setFrameSize(NSSize(width: 700, height: 600))
        report()
        #expect(offset == page.frame.height - 600)
    }

    /// The bot writes all the time: a turn of the wheel counts also right
    /// after the text got longer.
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
        // Down to the end again: it follows.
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

    /// Without a goal the thread is as before, and says so.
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

    /// The bot writes while a jump looks for its goal, and another one begins.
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

    /// Who scrolls up while a jump looks for its goal stays there without one.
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

    /// The thread springs back after a pull beyond its end.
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

    /// A page that does not come is asked for once, not on each scrolled point.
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

        // Away and back near the top: one more try.
        wheel(by: 2_000)
        wheel(by: -2_000)
        try await until("the second try") { server.asked.count == 2 && scroller.olderError != nil }

        server.refuses = false
        scroller.retryOlder()
        #expect(scroller.olderError == nil)
        try await until("the page") { thread.firstSeq == 191 }
    }

    /// One chat is left for another while its first page is on its way.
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

    /// The thread as the app shows it, in a window far off the screen.
    @Test func theThreadOnScreenFollowsItsEnd() async throws {
        await store.refreshAll()
        let bot = try #require(store.bot("fern"))
        let app = AppModel(store: store)
        let window = NSWindow(contentRect: NSRect(x: -20000, y: -20000, width: 760, height: 700), styleMask: [.borderless], backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.contentView = NSHostingView(rootView: ThreadView(bot: bot).environment(store).environment(app))
        window.orderBack(nil)
        defer { window.orderOut(nil) }
        func find(_ view: NSView?) -> NSScrollView? {
            guard let view else { return nil }
            if let s = view as? NSScrollView, (s.documentView?.frame.height ?? 0) > 1_000 { return s }
            for v in view.subviews { if let s = find(v) { return s } }
            return nil
        }
        let thread = store.thread(for: bot)
        try await until("the thread") { thread.loaded && find(window.contentView) != nil }
        let shown = try #require(find(window.contentView))
        /// What is below the last visible line.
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
    }
}
#endif
