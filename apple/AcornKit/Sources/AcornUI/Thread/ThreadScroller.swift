import SwiftUI

@MainActor
@Observable
final class ThreadScroller {
    enum Mode: Equatable {
        case opening(atEnd: Bool)
        case following
        case reading
        case traveling(Int)
    }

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
    private(set) var isFarUp = false
    private(set) var viewport: CGFloat = 0
    private(set) var toolbarHeight: CGFloat = 0
    private(set) var olderError: AcornError?

    @ObservationIgnored let room = RowRoom()
    @ObservationIgnored let handle = ScrollHandle()
    @ObservationIgnored var anchorToEnd: () -> Void = {}
    @ObservationIgnored var isOn: () -> Bool = { true }
    @ObservationIgnored var now: () -> Date = { .now }

    @ObservationIgnored private var thread: ThreadStore?
    @ObservationIgnored private var display = ThreadDisplay()
    @ObservationIgnored private var isTouched = false
    @ObservationIgnored private var nearTop = false
    @ObservationIgnored private var page: Task<Void, Never>?
    @ObservationIgnored private var trips = 0
    @ObservationIgnored private var back = Mode.reading
    @ObservationIgnored private var jumpedTo = 0
    @ObservationIgnored private var lastItem: String?
    @ObservationIgnored private var lastOffset: CGFloat = 0
    @ObservationIgnored private var lastResize = Date.distantPast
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
    var marksRowsSeen: Bool { !followsEnd && !isOpening && presence.isActive }
    private var isTraveling: Bool { if case .traveling = mode { true } else { false } }

    private func enter(_ new: Mode) {
        room.travels = false
        if mode != new { mode = new }
        if followsEnd { room.release() }
        let handle = handle
        room.shift = followsEnd ? nil : { handle.move(by: $0) }
    }

    func rows(of thread: ThreadStore, display: ThreadDisplay) -> [ThreadRow] {
        self.display = display
        let rows = ThreadLayout.rows(for: thread.items, display: display, newAfter: thread.newAfter, isWhole: thread.loaded && !thread.hasMoreBefore)
        room.use(rows, thread: thread.threadId)
        return rows
    }

    var rows: [ThreadRow] { thread.map { rows(of: $0, display: display) } ?? [] }

    func isAsLeft(_ thread: ThreadStore) -> Bool {
        mode == .following && self.thread === thread && thread.loaded && thread.newAfter == nil && room.isBuiltToEnd
    }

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
        if !thread.items.isEmpty, thread.newAfter != nil { showUnseen() }
        await thread.loadInitial()
        if thread.newAfter != nil, !Task.isCancelled { await thread.loadUnseen() }
        guard !Task.isCancelled, isOpening || followsEnd else { return }
        showUnseen()
    }

    func settle() async {
        await room.rest()
        guard !Task.isCancelled else { return }
        if case .opening(let atEnd) = mode { enter(atEnd ? .following : .reading) }
        if followsEnd { markEndSeen() }
        landed()
        loadOlder()
    }

    func leave() {
        page?.cancel()
        page = nil
    }

    func scrolled(from old: Metrics, to new: Metrics) {
        let d = new.fromEnd, time = now()
        if (d > 400) != isFarUp { isFarUp = d > 400 }
        if abs(viewport - new.container.height) > 0.5 { viewport = new.container.height }
        if abs(toolbarHeight - new.topInset) > 0.5 { toolbarHeight = new.topInset }
        let resized = new.resized(from: old) && !(time.timeIntervalSince(room.builtAbove) < 0.2 && abs(d - old.fromEnd) < 80)
        if resized { lastResize = time }
        if abs(new.container.width - old.container.width) > 0.5 { lastReflow = time }

        if isTouched { room.release() }
        if !isTraveling, !room.isAiming {
            let moved = resized ? 0 : d - old.fromEnd
            if isTouched {
                if followsEnd ? moved > 0.5 : isOpening && abs(moved) > 0.5 { enter(.reading) }
            } else if d < 40 {
                if mode == .reading, moved <= 0.5 || d <= 1 { enter(.following) }
            } else if mode == .following, moved > 0.5, d >= 80, time.timeIntervalSince(lastResize) > 0.3 {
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
            if near { olderError = nil }
        }
        lastOffset = handle.offset ?? new.offset
        room.width = new.container.width
        room.isTallerThanScreen = new.content > new.container.height + 1
        room.screen = (room.top(offset: lastOffset, inset: new.topInset), new.container.height)
        if !new.resized(from: old) { room.reported() }
        room.build()
        landed()
        loadOlder()
    }

    func touched(_ on: Bool) {
        guard on != isTouched else { return }
        isTouched = on
        if on { handle.stopSliding() }
        if on, isTraveling { enter(.reading) }
    }

    func readerMoved() {
        guard !isTraveling else {
            if let offset = handle.offset, offset < lastOffset - 0.5 { back = .reading }
            return
        }
        handle.stopSliding()
        room.release()
        lastReflow = .distantPast
        lastResize = .distantPast
        guard let offset = handle.offset else { return }
        let moved = offset - lastOffset
        lastOffset = offset
        if followsEnd ? moved < -0.5 : isOpening && abs(moved) > 0.5 { enter(.reading) }
    }

    #if os(macOS)
    func page(_ page: ThreadPage) {
        handle.page(page)
        readerMoved()
    }
    #endif

    func changed() {
        guard let thread, isOn() else { return }
        let last = thread.items.last, isNew = Self.key(last) != lastItem
        lastItem = Self.key(last)
        if isNew, !isOpening, followsEnd || last?.author.type == .user {
            handle.slideToNextPlace()
        } else if mode == .following, !isTouched {
            handle.slideWithGrowth()
        }
        if isNew, last?.author.type == .user, !followsEnd, !isOpening {
            enter(.following)
            stayAtEnd()
        }
        guard followsEnd else { return thread.noteUnseen() }
        if !isOpening, presence.isActive, let first = thread.unseenItems.first, first.createdAt < presence.since, first.seq > jumpedTo {
            thread.returned()
            showUnseen()
        } else {
            anchorToEnd()
            if !presence.isActive { thread.noteUnseen() } else if !isOpening { markEndSeen() }
        }
    }

    func typingChanged() {
        if mode == .following { handle.slideToNextPlace() }
    }

    private static func key(_ item: Item?) -> String? { item?.idKeptWhenSent }

    func returned() {
        guard mode == .following, isOn(), let thread else { return }
        if thread.unseenCount > 0 {
            thread.returned()
            showUnseen()
        } else {
            markEndSeen()
        }
    }

    func folded(_ itemId: String) {
        guard let row = rows.first(where: { $0.contains(itemId: itemId) }), room.startsAbove(row.id) else { return }
        enter(.reading)
        room.go(to: row.id, .start(0.06), for: 1)
    }

    private func markEndSeen() {
        if presence.isActive, isOn() { thread?.markRead() }
    }

    /// Goes to the end at once. SwiftUI alone does nothing when it was told
    /// "the end" before and does not know that the thread was moved since.
    private func stayAtEnd() {
        anchorToEnd()
        if let offset = handle.offset, handle.range.upperBound - offset > 1 { handle.move(by: handle.range.upperBound - offset) }
    }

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

    private func landed() {
        guard mode == .reading, room.isAtEnd else { return }
        enter(.following)
        markEndSeen()
    }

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
        guard mode == trip else { return true }
        guard let goal else {
            goBack()
            loadOlder()
            return false
        }
        switch goal {
        case .row(let index, let all, let spot):
            back = .reading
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

    private func goBack() {
        enter(back)
        if followsEnd { stayAtEnd() }
    }

    private func glide(to y: CGFloat, _ trip: Mode) async -> Bool {
        room.travels = true
        await handle.glide(to: y)
        return mode == trip
    }

    private func loadOlder() {
        guard page == nil, olderError == nil, nearTop, !isOpening, !isTraveling, let thread, thread.loaded, thread.hasMoreBefore else { return }
        page = Task {
            do {
                try await thread.loadOlder()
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
