import SwiftUI

/// Where a thread is scrolled to, and what moves it: the end while a bot
/// writes, a jump to a message, or the reader. `RowRoom` below it builds the
/// rows and holds a row in its place; this says when.
@MainActor
@Observable
final class ThreadScroller {
    enum Mode: Equatable {
        /// The chat was just opened: its first page loads and the rows get
        /// their heights. It shows its end, or else "New messages".
        case opening(atEnd: Bool)
        /// At the end, and it stays there while more comes in.
        case following
        /// Above the end. The text on screen stays where it is.
        case reading
        /// A jump is under way. A newer one, with another number, takes over.
        case traveling(Int)
    }

    /// Where a jump goes.
    enum Goal {
        case row(Int, in: [ThreadRow], RowRoom.Spot)
        case end
    }

    struct Metrics: Equatable {
        var content: CGFloat
        var container: CGSize
        var offset: CGFloat
        var bottomInset: CGFloat
        var topInset: CGFloat
        /// How much content lies below the last visible line. The container
        /// size already leaves the insets out (toolbar above, composer
        /// below), and the offset counts from under the toolbar, so the
        /// visible part ends at offset + top inset + container height.
        /// (With the bottom inset added here the distance never reaches
        /// zero, and the thread can stop following for no reason.)
        var fromEnd: CGFloat { content - offset - topInset - container.height }
        func resized(from old: Metrics) -> Bool {
            abs(content - old.content) > 0.5 || abs(container.width - old.container.width) > 0.5
                || abs(container.height - old.container.height) > 0.5 || abs(bottomInset - old.bottomInset) > 0.5
        }
    }

    private(set) var mode = Mode.opening(atEnd: true)
    /// Reading far up: the button that jumps to the end shows. Only this
    /// flag is watched; the distance itself changes on every scrolled frame,
    /// and would draw the whole thread again on every frame.
    private(set) var isFarUp = false
    /// Height of the visible area between the toolbar and the composer.
    private(set) var viewport: CGFloat = 0
    /// Height of the toolbar over the thread (Mac): the fade under it.
    private(set) var toolbarHeight: CGFloat = 0
    /// Why the page before the first message did not come. The next one is
    /// asked for when the reader wants it, not again and again.
    private(set) var olderError: AcornError?

    /// Which rows are built. Empty spaces stand for the others: a plain
    /// stack of all rows measured each of them again for each streamed word,
    /// 70 ms at the end of a long thread and half a second after scrolling
    /// far up (Tools/ThreadBench).
    @ObservationIgnored let room = RowRoom()
    @ObservationIgnored let handle = ScrollHandle()
    /// Tells SwiftUI to go to the end.
    @ObservationIgnored var anchorToEnd: () -> Void = {}
    /// False while the chat is put aside (`KeptPage`): nobody sees it then.
    @ObservationIgnored var isOn: () -> Bool = { true }
    @ObservationIgnored var now: () -> Date = { .now }

    @ObservationIgnored private var thread: ThreadStore?
    @ObservationIgnored private var display = ThreadDisplay()
    /// A finger is on the thread.
    @ObservationIgnored private var isTouched = false
    @ObservationIgnored private var nearTop = false
    /// The older page that is loading.
    @ObservationIgnored private var page: Task<Void, Never>?
    @ObservationIgnored private var trips = 0
    /// What the thread does again when a jump comes to nothing.
    @ObservationIgnored private var back = Mode.reading
    /// The message (its `seq`) the jump button, or opening the thread, went to last.
    @ObservationIgnored private var jumpedTo = 0
    @ObservationIgnored private var lastItem: String?
    @ObservationIgnored private var lastOffset: CGFloat = 0
    @ObservationIgnored private var lastResize = Date.distantPast
    /// When the width changed last (a panel opened, the window was resized).
    @ObservationIgnored private var lastReflow = Date.distantPast
    @ObservationIgnored private let presence = AppPresence.shared

    init() {
        let handle = handle
        room.port = .init(offset: { handle.offset ?? 0 }, range: { handle.range }, move: { handle.move(by: $0) })
        room.onBuilt = { [weak self] in self?.landed() }
        handle.onReader = { [weak self] in self?.readerMoved() }
    }

    var followsEnd: Bool { mode == .following || mode == .opening(atEnd: true) }
    var isOpening: Bool { if case .opening = mode { true } else { false } }
    private var isTraveling: Bool { if case .traveling = mode { true } else { false } }

    private func enter(_ new: Mode) {
        room.travels = false
        if mode != new { mode = new }
        if followsEnd { room.release() }
        // At the end the scroll view holds its place itself; above, `room` does.
        let handle = handle
        room.shift = followsEnd ? nil : { handle.move(by: $0) }
    }

    /// The rows as the thread draws them now.
    func rows(of thread: ThreadStore, display: ThreadDisplay) -> [ThreadRow] {
        self.display = display
        let rows = ThreadLayout.rows(for: thread.items, display: display, newAfter: thread.newAfter)
        room.use(rows, thread: thread.threadId)
        return rows
    }

    var rows: [ThreadRow] { thread.map { rows(of: $0, display: display) } ?? [] }

    // MARK: Opening

    /// A kept chat with its end on screen and nothing new in it: it is shown
    /// as it was left, and no row is built again.
    func isAsLeft(_ thread: ThreadStore) -> Bool {
        mode == .following && self.thread === thread && thread.loaded && thread.newAfter == nil && room.isBuiltToEnd
    }

    /// Shows the thread at the first message not seen yet, else at its end.
    func open(_ thread: ThreadStore) async {
        let asLeft = isAsLeft(thread)
        leave()
        self.thread = thread
        olderError = nil
        lastItem = Self.key(thread.items.last)
        if !asLeft {
            jumpedTo = 0
            room.span = nil
            enter(.opening(atEnd: true))
        }
        // What the last visit saved is on screen already: go to its
        // place at once, not when the server has answered.
        if !thread.items.isEmpty, thread.newAfter != nil { showUnseen() }
        await thread.loadInitial()
        if thread.newAfter != nil, !Task.isCancelled { await thread.loadUnseen() }
        // The reader may have scrolled in the meantime.
        guard !Task.isCancelled, isOpening || followsEnd else { return }
        showUnseen()
    }

    /// The first page is on screen, and the rows come to rest.
    func settle() async {
        await room.rest()
        guard !Task.isCancelled else { return }
        if case .opening(let atEnd) = mode { enter(atEnd ? .following : .reading) }
        if followsEnd { markEndSeen() }
        landed()
        // A first page that is short on screen (many tool calls fold into
        // one row) leaves the top in view.
        loadOlder()
    }

    func leave() {
        page?.cancel()
        page = nil
    }

    // MARK: What happens to the thread

    /// The offset, the content or the window changed.
    func scrolled(from old: Metrics, to new: Metrics) {
        let d = new.fromEnd, time = now()
        if (d > 400) != isFarUp { isFarUp = d > 400 }
        if abs(viewport - new.container.height) > 0.5 { viewport = new.container.height }
        if abs(toolbarHeight - new.topInset) > 0.5 { toolbarHeight = new.topInset }
        // Rows built above the screen change the height, not the distance
        // to the end: no reflow, and the reader goes on scrolling.
        let resized = new.resized(from: old) && !(time.timeIntervalSince(room.builtAbove) < 0.2 && abs(d - old.fromEnd) < 80)
        if resized { lastResize = time }
        if abs(new.container.width - old.container.width) > 0.5 { lastReflow = time }

        if isTouched { room.release() }
        // Where a jump ends says whether the thread follows.
        if !isTraveling, !room.isAiming {
            let moved = resized ? 0 : d - old.fromEnd
            if isTouched {
                // It holds the text from the first point on.
                if followsEnd ? moved > 0.5 : isOpening && abs(moved) > 0.5 { enter(.reading) }
            } else if d < 40 {
                // (Pulled beyond its end the thread springs back up to it.)
                if mode == .reading, moved <= 0.5 || d <= 1 { enter(.following) }
            } else if mode == .following, moved > 0.5, d >= 80, time.timeIntervalSince(lastResize) > 0.3 {
                // The end went out of sight while nothing changed size: a
                // scroll that no event tells of (VoiceOver, selecting text
                // over the edge).
                enter(.reading)
            }
        }
        // The window, the inspector or the composer changed size: the text
        // reflowed, so go to the end again. Also at the end of a panel's
        // animation: SwiftUI puts its own old offset back then, from before
        // the last messages, and they were hidden under the message field.
        // (`RowRoom.reflow` is the same for a reader above.)
        let putBack = !isTouched && time.timeIntervalSince(lastReflow) < 0.6
        if followsEnd, d > 1, resized || isOpening || putBack { stayAtEnd() }
        if d < 40, !isOpening { markEndSeen() }

        let near = new.offset < 700
        if near != nearTop {
            nearTop = near
            // Back near the top: worth another try.
            if near { olderError = nil }
        }
        lastOffset = handle.offset ?? new.offset
        room.width = new.container.width
        room.screen = (room.top(offset: lastOffset, inset: new.topInset), new.container.height)
        if !new.resized(from: old) { room.reported() }
        room.build()
        landed()
        loadOlder()
    }

    func touched(_ on: Bool) {
        guard on != isTouched else { return }
        isTouched = on
        if on, isTraveling { enter(.reading) }
    }

    /// The reader moved the thread by the wheel, the scroll bar or a key (Mac).
    func readerMoved() {
        // The last turn of the wheel may still run out when a jump begins.
        guard !isTraveling else {
            if let offset = handle.offset, offset < lastOffset - 0.5 { back = .reading }
            return
        }
        room.release()
        // What moves now is the reader's doing, not the end of a reflow.
        lastReflow = .distantPast
        lastResize = .distantPast
        guard let offset = handle.offset else { return }
        let moved = offset - lastOffset
        lastOffset = offset
        if followsEnd ? moved < -0.5 : isOpening && abs(moved) > 0.5 { enter(.reading) }
    }

    #if os(macOS)
    /// Page Up and its like, pressed in the message field.
    func page(_ page: ThreadPage) {
        handle.page(page)
        readerMoved()
    }
    #endif

    /// Something in the thread changed (many times a second while a bot writes).
    func changed() {
        // Put aside, the next visit starts with what is new.
        guard let thread, isOn() else { return }
        let last = thread.items.last, isNew = Self.key(last) != lastItem
        lastItem = Self.key(last)
        if isNew, last?.author.type == .user, !followsEnd, !isOpening {
            // The user wrote something: it is at the end.
            enter(.following)
            stayAtEnd()
        }
        guard followsEnd else { return thread.noteUnseen() }
        if !isOpening, presence.isActive, let first = thread.unseenItems.first, first.createdAt < presence.since, first.seq > jumpedTo {
            // It came while the app was in the back and is loaded now.
            thread.returned()
            showUnseen()
        } else {
            anchorToEnd()
            // The end is on screen, so what arrives there has been seen. (Not
            // while the chat opens: it may go to "New messages" next.)
            if !presence.isActive { thread.noteUnseen() } else if !isOpening { markEndSeen() }
        }
    }

    /// A message keeps its key from the tap to the server's copy.
    private static func key(_ item: Item?) -> String? { item.map { $0.clientId ?? $0.id } }

    /// The app came to the front with this thread open.
    func returned() {
        guard mode == .following, isOn(), let thread else { return }
        if thread.unseenCount > 0 {
            thread.returned()
            showUnseen()
        } else {
            markEndSeen()
        }
    }

    /// "Show Less": the start of the message comes back when it was above the screen.
    func folded(_ itemId: String) {
        guard let row = rows.first(where: { $0.contains(itemId: itemId) }), room.startsAbove(row.id) else { return }
        enter(.reading)
        room.go(to: row.id, .start(0.06), for: 1)
    }

    // MARK: Places

    /// The end is on screen in front of the reader.
    private func markEndSeen() {
        if presence.isActive, isOn() { thread?.markRead() }
    }

    /// Goes to the end at once. SwiftUI alone does nothing when it was told
    /// "the end" before and does not know that the thread was moved since.
    private func stayAtEnd() {
        anchorToEnd()
        if let offset = handle.offset, handle.range.upperBound - offset > 1 { handle.move(by: handle.range.upperBound - offset) }
    }

    /// Puts "New messages" near the top of the visible part, with a little
    /// of what was read before above it. Without that line, and when all of
    /// it fits on screen (`landed`), the thread is at its end.
    private func showUnseen() {
        let all = rows, opening = isOpening
        guard let index = all.firstIndex(of: .newMessages) else {
            enter(opening ? .opening(atEnd: true) : .following)
            stayAtEnd()
            return
        }
        room.span = room.span(max(0, index - 4)..<min(all.count, index + 10))
        enter(opening ? .opening(atEnd: false) : .reading)
        jumpedTo = all[(index + 1)...].first?.lastSeq ?? 0
        room.go(to: ThreadRow.newMessagesId, .start(0.1))
    }

    /// A place that turned out to be the end of the thread: it follows from here on.
    private func landed() {
        guard mode == .reading, room.isAtEnd else { return }
        enter(.following)
        markEndSeen()
    }

    /// The jump button: to the next message not seen yet, else to the end.
    func jump() async throws {
        guard let thread else { return }
        try await travel {
            let all = self.rows
            guard let next = thread.unseenItems.first(where: { $0.seq > self.jumpedTo }), next.id != thread.unseenItems.last?.id,
                  let index = all.firstIndex(where: { $0.contains(itemId: next.id) }) else { return .end }
            self.jumpedTo = next.seq
            return .row(index, in: all, .start(0.06))
        }
    }

    /// Goes to what `find` names, which is asked when no older page comes in
    /// any more: that would move the goal. False when it names nothing.
    @discardableResult
    func travel(glides: Bool = true, to find: () async throws -> Goal?) async throws -> Bool {
        if !isTraveling { back = followsEnd ? .following : .reading }
        trips += 1
        let trip = Mode.traveling(trips)
        enter(trip)
        let goal: Goal?
        do {
            await page?.value
            goal = try await find()
        } catch {
            if mode == trip { goBack() }
            throw error
        }
        guard mode == trip else { return true } // the reader or another jump took over
        guard let goal else {
            goBack()
            loadOlder()
            return false
        }
        switch goal {
        case .row(let index, let all, let spot):
            back = .reading
            // One that is far away is built first, the thread goes close to
            // it at once, and only the last bit is a movement: rows between
            // here and there are not built and would be empty on the way.
            let built = room.range()
            if !built.contains(index) {
                room.span = room.span(max(0, index - 5)..<min(all.count, index + 6))
                room.go(to: all[index].id, spot, short: glides && !Motion.reduced ? (index < built.lowerBound ? 0.5 : -0.5) : 0)
            }
            await room.rest()
            guard mode == trip else { return true }
            if glides, !Motion.reduced, let y = room.offset(of: all[index].id, spot) {
                guard await glide(to: y, trip) else { return true }
            }
            enter(.reading)
            room.go(to: all[index].id, spot)
            room.build()
            landed()
        case .end:
            back = .following
            let all = rows
            if room.range().upperBound < all.count {
                room.span = room.span(max(0, all.count - 9)..<all.count)
                room.go(to: all[all.count - 1].id, .start(0), short: -1.4)
            }
            await room.rest()
            guard mode == trip else { return true }
            room.release()
            if !Motion.reduced {
                guard await glide(to: handle.range.upperBound, trip) else { return true }
            }
            enter(.following)
            stayAtEnd()
            room.build()
        }
        loadOlder()
        return true
    }

    /// The end may have moved on while the goal was looked for.
    private func goBack() {
        enter(back)
        if followsEnd { stayAtEnd() }
    }

    /// False when something else took over on the way.
    private func glide(to y: CGFloat, _ trip: Mode) async -> Bool {
        // Nothing is built on the way: that would move the goal.
        room.travels = true
        await handle.glide(to: y)
        return mode == trip
    }

    // MARK: Older pages

    /// Gets the pages before the first message while the reader is near it.
    private func loadOlder() {
        guard page == nil, olderError == nil, nearTop, !isOpening, !isTraveling, let thread, thread.loaded, thread.hasMoreBefore else { return }
        page = Task {
            do {
                try await thread.loadOlder()
                // Then it is known whether the top is still near.
                await room.rest()
            } catch {
                if !Task.isCancelled { olderError = AcornError.from(error) }
            }
            guard !Task.isCancelled else { return }
            page = nil
            loadOlder()
        }
    }

    func retryOlder() {
        olderError = nil
        loadOlder()
    }
}
