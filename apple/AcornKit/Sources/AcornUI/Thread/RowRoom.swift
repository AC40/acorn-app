import SwiftUI

// The rows of a thread, lazy without estimates that swing.
//
// A LazyVStack guesses the height of rows it has not built from the average
// of those on screen. A thread has rows of one line beside rows of many
// screens: when a short row left the screen the guess changed by thousands
// of points, and the thread jumped back to its end, or placed and removed
// the same rows without end (the app hung). Here only the rows near the
// screen are built, and one empty space above and one below them stand for
// the others, as high as those rows were when they were last on screen.

/// Which rows are built. Named by id: rows come in at both ends.
struct RowSpan: Equatable {
    var thread: String
    var first: String
    var last: String
    /// Up to the end of the thread, whatever comes in there.
    var toEnd: Bool
}

/// The rows' heights, and what follows from them.
@MainActor @Observable
final class RowRoom {
    /// The rows that are built (nil: the end of the thread, from a little
    /// before "New messages" on). The only thing here a view watches.
    var span: RowSpan?

    nonisolated static let spacing: CGFloat = 14
    /// Rows are built while less than `low` is ready beyond the screen, until
    /// `fill` is, and let go of beyond `high`. One in each frame, so that
    /// scrolling stays even, unless less than `near` is left.
    static let low: CGFloat = 900, near: CGFloat = 350, fill: CGFloat = 1200, high: CGFloat = 3000

    @ObservationIgnored private(set) var ids: [String] = []
    @ObservationIgnored private(set) var thread = ""
    @ObservationIgnored private var start = 0
    /// What stands in for the first row of `span` (`replaceLost`).
    @ObservationIgnored private var stead: (gone: String, by: String)?
    /// What each row counts for. A row that was never on screen counts as an
    /// average one and keeps that number until it is built, so that nothing
    /// else moves in the meantime.
    @ObservationIgnored private var heights: [String: CGFloat] = [:]
    @ObservationIgnored private var measured: Set<String> = []
    @ObservationIgnored private var sum: CGFloat = 0
    /// Height of what stands above the first row.
    @ObservationIgnored var header: CGFloat = 0 { didSet { if header != oldValue { hold() } } }
    /// When rows above the screen were built last.
    @ObservationIgnored var builtAbove = Date.distantPast
    /// Set while a jump is under way: what is built stays as it is.
    @ObservationIgnored var travels = false
    /// Counts new heights, to tell when the rows have come to rest.
    @ObservationIgnored private var changes = 0
    @ObservationIgnored private var later: Task<Void, Never>?
    /// After rows were built for new heights, without a scroll to report it.
    @ObservationIgnored var onBuilt: (() -> Void)?
    /// The part of the content on screen.
    @ObservationIgnored var screen: (top: CGFloat, height: CGFloat) = (0, 0)
    /// The width of the view. A new one breaks all lines anew.
    @ObservationIgnored var width: CGFloat = 0 { didSet { if oldValue > 0, abs(width - oldValue) > 0.5 { reflow() } } }

    /// The row at the top of the screen, and where it began.
    @ObservationIgnored private var anchor: (id: String, y: CGFloat)?
    /// Moves the scroll view, nil while the thread follows its end.
    @ObservationIgnored var shift: ((CGFloat) -> Void)?
    /// The scroll view itself, for a place to go to.
    @ObservationIgnored var port: Port?

    struct Port {
        var offset: () -> CGFloat
        var range: () -> ClosedRange<CGFloat>
        var move: (CGFloat) -> Void
    }

    /// Where a row is to stand.
    enum Spot {
        /// Its start, so much of the screen below the top (0…1).
        case start(CGFloat)
        /// This part of its height is at the top (0…1).
        case part(CGFloat)
        /// In the middle, or a tall row at the point asked for (its start when
        /// there is none). `under` is covered by the find bar.
        case middle(under: CGFloat, point: () -> CGFloat? = { nil })

        /// The top of the screen, for a row that starts at `y`.
        func top(y: CGFloat, height h: CGFloat, screen: CGFloat) -> CGFloat {
            switch self {
            case .start(let f): return y - f * screen
            case .part(let p): return y + p * h
            case .middle(let under, let point):
                let free = screen - under
                if h <= free - 24 { return y - under - (free - h) / 2 }
                let start = y - under - 12
                return point().map { max(start, y + $0 - under - free * 0.35) } ?? start
            }
        }
    }

    /// The row to go to. It is put in its place again each time a height
    /// changes: the heights at the start of a jump are guesses, a folded
    /// message opens, a diagram is drawn. Ends when the reader scrolls.
    private struct Aim { var id: String; var spot: Spot; var short: CGFloat; var until: Date; var since = Date.now }
    @ObservationIgnored private var aim: Aim?
    @ObservationIgnored private var placed: CGFloat?
    var isAiming: Bool {
        if let aim, aim.until < .now { release() }
        return aim != nil
    }

    /// The rows there are now, and where the built ones begin while nothing
    /// else is known.
    func use(_ rows: [ThreadRow], thread: String) {
        let new = rows.map(\.id)
        if self.thread == thread { replaceLost(new) } else { stead = nil }
        ids = new
        self.thread = thread
        start = Self.firstBuilt(rows, screen: screen.height)
        // Near the end, or a little before "New messages".
        if let new = rows.lastIndex(of: .newMessages), rows.count - new < 40 { start = max(0, min(start, new - 5)) }
    }

    /// The first row can go away while it is built or read: an older page
    /// brings more tool calls of its group, and the group is named after its
    /// first one. The row after it stands in for it.
    private func replaceLost(_ new: [String]) {
        func next(_ id: String) -> String? {
            guard !new.contains(id), let old = ids.firstIndex(of: id) else { return nil }
            let left = Set(new)
            return ids[old...].first(where: left.contains)
        }
        if let first = span?.first, let next = next(stead?.gone == first ? stead?.by ?? first : first) { stead = (first, next) }
        if let id = anchor?.id, let next = next(id), let y = y(next) { anchor = (next, y) }
    }

    /// The rows a chat opens with: what fills the screen and a little more, by
    /// a low guess of their heights, never more than nine. Each costs the first
    /// frame a few milliseconds; `build` adds the others one by one.
    static func firstBuilt(_ rows: [ThreadRow], screen: CGFloat) -> Int {
        var missing = (screen > 0 ? screen : 900) + near + 100
        var first = rows.count
        while first > 0, rows.count - first < 9, missing > 0 || rows.count - first < 3 {
            first -= 1
            missing -= rows[first].leastHeight + spacing
        }
        return first
    }

    func note(_ id: String, _ height: CGFloat) {
        if measured.insert(id).inserted { sum += height } else { sum += height - (heights[id] ?? 0) }
        let old = heights[id]
        guard old != height else { return }
        heights[id] = height
        changes += 1
        hold()
        buildLater()
    }

    /// The scroll view reports a layout before the rows' heights are known
    /// here, and says nothing more when they are: lower rows than guessed left
    /// the screen empty until the reader scrolled.
    private func buildLater() {
        guard later == nil, port != nil else { return }
        later = Task {
            later = nil
            build()
            onBuilt?()
        }
    }

    /// What a row takes, with the gap after it.
    private func step(_ id: String) -> CGFloat {
        if let h = heights[id] { return h + Self.spacing }
        let h = measured.isEmpty ? 80 : min(max(sum / CGFloat(measured.count), 24), 400).rounded()
        heights[id] = h
        return h + Self.spacing
    }

    /// Where a row begins.
    private func y(_ id: String) -> CGFloat? {
        var y = header
        for other in ids {
            if other == id { return y }
            y += step(other)
        }
        return nil
    }

    /// Something above the screen got another height, or older rows came in:
    /// the text on screen stays where it is. (The scroll view's own anchor for
    /// this does nothing on the iPhone while a finger is down: the thread
    /// jumped, and an older page threw the reader to its top.)
    func hold() {
        if isAiming { return place() }
        guard let shift, let old = anchor, let now = y(old.id), abs(now - old.y) > 0.3 else { return }
        anchor = (old.id, now)
        // The scroll view reports its new place only later.
        screen.top += now - old.y
        shift(now - old.y)
    }

    /// Goes to a row and stays there. `short`: so many screens before it.
    func go(to id: String, _ spot: Spot, short: CGFloat = 0, for seconds: Double = 3) {
        aim = Aim(id: id, spot: spot, short: short, until: .now + seconds)
        placed = nil
        anchor = nil
        place()
    }

    /// A new width, maybe many in a row while a panel opens: the same part of
    /// the same message stays at the top. SwiftUI puts its own old offset back
    /// at the end of such an animation, so the place is held a little longer.
    private func reflow() {
        if !isAiming, let spot { aim = Aim(id: spot.row, spot: .part(spot.into), short: 0, until: .now) }
        guard var held = aim else { return }
        held.until = max(held.until, .now + 0.6)
        held.since = .now
        aim = held
    }

    func release() {
        aim = nil
        placed = nil
    }

    /// The view is somewhere else than it was put. In the first second that is
    /// a movement of our own that ended late (the last frame of a glide, a "go
    /// to the end" from when the chat opened): the row goes back to its place.
    /// Later it is a scroll that no event tells of (keys, VoiceOver).
    func reported(at now: Date = .now) {
        guard isAiming, !travels, let aim, let placed, let port, abs(port.offset() - placed) > 2 else { return }
        if now.timeIntervalSince(aim.since) > 1 { release() } else { place() }
    }

    /// The offset of the scroll view for a row at a spot, as far as it goes.
    func offset(of id: String, _ spot: Spot, short: CGFloat = 0) -> CGFloat? {
        guard let port, screen.height > 0, measured.contains(id), let y = y(id), let h = heights[id] else { return nil }
        let now = port.offset(), range = port.range()
        let goal = now + spot.top(y: y, height: h, screen: screen.height) + short * screen.height - (screen.top - Self.spacing)
        return min(max(goal, range.lowerBound), range.upperBound)
    }

    /// Puts the row that is aimed at in its place.
    func place() {
        guard let aim, !travels, let port, let y = y(aim.id), let goal = offset(of: aim.id, aim.spot, short: aim.short) else { return }
        let missing = goal - port.offset()
        anchor = (aim.id, y)
        placed = goal
        guard abs(missing) > 0.5 else { return }
        screen.top += missing
        port.move(missing)
    }

    func startsAbove(_ id: String) -> Bool { y(id).map { $0 < screen.top - Self.spacing } ?? false }

    /// All rows that are built have their real height.
    var isReady: Bool { range().allSatisfy { measured.contains(ids[$0]) } }

    /// The rows that are built go on to the last one.
    var isBuiltToEnd: Bool { !ids.isEmpty && range().upperBound == ids.count }

    /// The row aimed at is in its place, and the thread ends on screen.
    var isAtEnd: Bool {
        guard isAiming, isReady, range().upperBound == ids.count, let placed, let port else { return false }
        return aim?.short == 0 && placed > port.range().upperBound - 40
    }

    /// Waits until the rows have had the same heights for a moment.
    func rest() async {
        var last = -1, still = 0
        for _ in 0..<60 where still < 2 && !Task.isCancelled {
            try? await Task.sleep(for: .milliseconds(16))
            still = isReady && last == changes ? still + 1 : 0
            last = changes
        }
    }

    /// The top of what is on screen, in the content without its padding.
    func top(offset: CGFloat, inset: CGFloat) -> CGFloat { offset + inset - 16 }

    /// The row at the top of the screen and how much of it is above, 0…1.
    /// nil while the thread follows its end.
    var spot: (row: String, into: CGFloat)? {
        // (Right after a jump the anchor is the row it went to, further down.)
        guard shift != nil, let anchor = row(at: screen.top - header - Self.spacing), let height = heights[anchor.id], height > 0 else { return nil }
        return (anchor.id, min(max((screen.top - Self.spacing - anchor.y) / height, 0), 1))
    }

    /// Builds the rows near the screen and lets go of far ones.
    func build() {
        guard screen.height > 0 else { return }
        hold()
        // While the thread follows its end, the end is on screen. The scroll view
        // tells its new place only later: after an older page had come in, rows
        // far from the end were built here, and thrown away again.
        let top = shift == nil && !isAiming ? max(0, space(0..<ids.count) - screen.height) : screen.top - header - Self.spacing
        look(top: top)
        guard let new = fit(top: top, bottom: top + screen.height), let next = span(new) else { return }
        if new.lowerBound < range().lowerBound { builtAbove = .now }
        span = next
    }

    /// Notes the row at the top of the screen. `top` as in `fit`.
    func look(top: CGFloat) {
        guard !isAiming, let row = row(at: top) else { return }
        anchor = row
    }

    /// The row at a height (as in `fit`), and where it begins.
    private func row(at top: CGFloat) -> (id: String, y: CGFloat)? {
        var y: CGFloat = 0
        for id in ids {
            let next = y + step(id)
            if next > top || id == ids.last { return (id, y + header) }
            y = next
        }
        return nil
    }

    /// The empty space for some rows that are not built (0: none).
    func space(_ range: Range<Int>) -> CGFloat {
        range.isEmpty ? 0 : range.reduce(0) { $0 + step(ids[$1]) } - Self.spacing
    }

    /// The built rows as places in `ids`. The end of the thread when
    /// nothing is known yet, or when the rows are gone.
    func range() -> Range<Int> {
        guard let span, span.thread == thread,
              let first = ids.firstIndex(of: stead?.gone == span.first ? stead?.by ?? "" : span.first) else { return start..<ids.count }
        if span.toEnd { return first..<ids.count }
        guard let last = ids.lastIndex(of: span.last), last >= first else { return first..<ids.count }
        return first..<(last + 1)
    }

    func span(_ range: Range<Int>) -> RowSpan? {
        guard !range.isEmpty, range.upperBound <= ids.count else { return nil }
        return RowSpan(thread: thread, first: ids[range.lowerBound], last: ids[range.upperBound - 1], toEnd: range.upperBound == ids.count)
    }

    /// The rows that should be built when `top..<bottom` of the rows is on
    /// screen (0 is the top of the first row). nil: those that are will do.
    func fit(top: CGFloat, bottom: CGFloat) -> Range<Int>? {
        // On the way to a row the screen is still at the old place.
        guard !travels, !isAiming || placed != nil, !ids.isEmpty, bottom > top else { return nil }
        let now = range()
        var starts: [CGFloat] = [0]
        starts.reserveCapacity(ids.count + 1)
        for id in ids { starts.append(starts[starts.count - 1] + step(id)) }
        /// The row at a height.
        func row(_ y: CGFloat) -> Int {
            var low = 0, high = ids.count - 1
            while low < high {
                let mid = (low + high + 1) / 2
                if starts[mid] <= y { low = mid } else { high = mid - 1 }
            }
            return low
        }
        let seen = row(top)..<(row(bottom) + 1)
        let full = row(top - Self.fill)..<(row(bottom + Self.fill) + 1)
        // Somewhere else entirely (the scroll bar was dragged).
        guard now.overlaps(seen) else { return full }
        let above = top - starts[now.lowerBound], below = starts[now.upperBound] - bottom
        var from = now.lowerBound, to = now.upperBound
        // (An older page came in with the reader at its very top: what is
        // needed now, and the others in the frames after it.)
        if above < Self.low { from = min(from, max(full.lowerBound, above > Self.near ? from - 1 : row(top - Self.near))) } else if above > Self.high { from = max(from, full.lowerBound) }
        if below < Self.low { to = max(to, min(full.upperBound, below > Self.near ? to + 1 : row(bottom + Self.near) + 1)) } else if below > Self.high { to = min(to, full.upperBound) }
        let new = from..<max(to, from + 1)
        return new == now ? nil : new
    }
}

/// The rows of the thread that are built, and the space of the others. A view
/// of its own: scrolling changes what is built, not the thread around it.
struct ThreadRows: View {
    var rows: [ThreadRow]
    var bot: Bot
    var authors: [String: Bot]
    var isCommand: Bool
    /// Up to where the thread is read, nil when nothing is to be marked here.
    var seen: Int?
    var thread: ThreadStore
    var place: ThreadPlace
    var room: RowRoom

    var body: some View {
        let built = room.range().clamped(to: 0..<rows.count)
        space(0..<built.lowerBound)
        ForEach(rows[built]) { row in
            // Equatable: a row is drawn again only when its items or the bot
            // change, not each time the thread is.
            BuiltRow(row: row, bot: bot, authors: authors, isCommand: isCommand,
                     // A row that is read already does not care how far `seen` is.
                     seen: seen.flatMap { row.lastSeq > $0 ? $0 : nil }, thread: thread, place: place, room: room)
                .equatable()
                .id(row.id)
        }
        space(built.upperBound..<rows.count)
    }

    @ViewBuilder
    private func space(_ range: Range<Int>) -> some View {
        if !range.isEmpty { Color.clear.frame(height: room.space(range)).accessibilityHidden(true) }
    }
}

private struct BuiltRow: View, Equatable {
    var row: ThreadRow
    var bot: Bot
    var authors: [String: Bot]
    var isCommand: Bool
    var seen: Int?
    var thread: ThreadStore
    var place: ThreadPlace
    var room: RowRoom

    nonisolated static func == (a: Self, b: Self) -> Bool {
        a.row == b.row && a.seen == b.seen && a.bot == b.bot && a.authors == b.authors && a.isCommand == b.isCommand
            && a.thread === b.thread && a.room === b.room
    }

    var body: some View {
        ThreadRowView(row: row, bot: bot, authors: authors, isCommand: isCommand).equatable()
            .threadWidth()
            .frame(maxWidth: .infinity)
            // Reading above the end: what has been on screen to its last
            // line counts as seen.
            .modifier(TrackPlace(id: row.id, place: place))
            .modifier(SeenEnd(seq: row.lastSeq, seen: seen, thread: thread))
            .coordinateSpace(.named(HitPlace.space))
            .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { room.note(row.id, $0) }
    }
}

/// The scroll view the thread is in.
@MainActor
final class ScrollHandle {
    static let glideTime = 0.3
    /// The reader moves the thread, by hand or by keys.
    var onReader: (() -> Void)?
    #if os(macOS)
    fileprivate weak var probe: NSView?
    private var watch: (view: NSScrollView, token: any NSObjectProtocol)?
    private var keyWatch: Any?
    /// Scroll keys (Space, Home, Page Up, End, Page Down, Down, Up).
    private static let scrollKeyCodes: Set<UInt16> = [49, 115, 116, 119, 121, 125, 126]

    /// `view` is inside the scroll view.
    func attach(_ view: NSView) {
        probe = view
        listen()
    }

    /// Every wheel, trackpad, scroll bar, and keyboard scroll movement.
    private func listen() {
        guard let scroll = probe?.enclosingScrollView, watch?.view !== scroll else { return }
        if let watch { NotificationCenter.default.removeObserver(watch.token) }
        watch = (scroll, NotificationCenter.default.addObserver(forName: NSScrollView.didLiveScrollNotification, object: scroll, queue: nil) { [weak self] _ in
            MainActor.assumeIsolated { self?.onReader?() }
        })
        if keyWatch == nil {
            keyWatch = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { [weak self] event in
                MainActor.assumeIsolated {
                    guard let self, Self.scrollKeyCodes.contains(event.keyCode),
                          let window = self.probe?.window, event.window === window, window.isKeyWindow,
                          !(window.firstResponder is NSTextView) else { return }
                    self.onReader?()
                }
                return event
            }
        }
    }

    isolated deinit {
        if let watch { NotificationCenter.default.removeObserver(watch.token) }
        if let keyWatch { NSEvent.removeMonitor(keyWatch) }
    }
    /// Where the view is now. SwiftUI reports a shift only after a layout or
    /// two; with the old place the wrong row was held then.
    var offset: CGFloat? { probe?.enclosingScrollView?.contentView.bounds.origin.y }
    func move(by d: CGFloat) {
        guard let scroll = probe?.enclosingScrollView else { return }
        let clip = scroll.contentView
        clip.setBoundsOrigin(CGPoint(x: clip.bounds.origin.x, y: clip.bounds.origin.y + d))
        scroll.reflectScrolledClipView(clip)
    }

    /// Height of the part that nothing covers.
    var height: CGFloat {
        guard let scroll = probe?.enclosingScrollView else { return 0 }
        return scroll.contentView.bounds.height - scroll.contentInsets.top - scroll.contentInsets.bottom
    }

    /// The offsets of the start and the end of the thread.
    var range: ClosedRange<CGFloat> {
        guard let clip = probe?.enclosingScrollView?.contentView else { return 0...0 }
        func at(_ y: CGFloat) -> CGFloat { clip.constrainBoundsRect(CGRect(origin: CGPoint(x: clip.bounds.origin.x, y: y), size: clip.bounds.size)).origin.y }
        let low = at(-100_000)
        return low...max(low, at(1e7))
    }

    /// Returns when the thread is there.
    func glide(to y: CGFloat) async {
        guard let scroll = probe?.enclosingScrollView else { return }
        let clip = scroll.contentView
        NSAnimationContext.runAnimationGroup({ c in
            c.duration = Self.glideTime
            c.timingFunction = CAMediaTimingFunction(name: .easeOut)
            clip.animator().setBoundsOrigin(CGPoint(x: clip.bounds.origin.x, y: y))
            scroll.reflectScrolledClipView(clip)
        }, completionHandler: nil)
        // Not a completion handler: without a window it never comes, and
        // the thread would be on its way for ever.
        try? await Task.sleep(for: .seconds(Self.glideTime + 0.05))
    }
    #else
    fileprivate weak var probe: UIView?
    private var scroll: UIScrollView? {
        var view = probe?.superview
        while let v = view, !(v is UIScrollView) { view = v.superview }
        return view as? UIScrollView
    }
    /// Where the view is now (see above).
    var offset: CGFloat? { scroll?.contentOffset.y }
    func move(by d: CGFloat) {
        // The property, not `setContentOffset(_:animated:)`: a drag or its
        // momentum goes on.
        guard let scroll else { return }
        // Never above the first row by itself (a pull there may be under way).
        let y = scroll.contentOffset.y, top = -scroll.adjustedContentInset.top
        scroll.contentOffset.y = max(y + d, min(y, top))
    }

    /// The offsets of the start and the end of the thread.
    var range: ClosedRange<CGFloat> {
        guard let scroll else { return 0...0 }
        let low = -scroll.adjustedContentInset.top
        return low...max(low, scroll.contentSize.height - scroll.bounds.height + scroll.adjustedContentInset.bottom)
    }

    /// Returns when the thread is there. (UIKit tells only the scroll view's
    /// delegate, which is SwiftUI's: this waits for as long as it takes.)
    func glide(to y: CGFloat) async {
        guard let scroll else { return }
        scroll.setContentOffset(CGPoint(x: scroll.contentOffset.x, y: y), animated: true)
        try? await Task.sleep(for: .seconds(Self.glideTime + 0.05))
    }
    #endif
}

#if os(macOS)
struct ScrollProbe: NSViewRepresentable {
    var handle: ScrollHandle
    func makeNSView(context: Context) -> NSView { let v = Probe(); v.handle = handle; handle.probe = v; return v }
    func updateNSView(_ view: NSView, context: Context) { handle.probe = view }

    private final class Probe: NSView {
        weak var handle: ScrollHandle?
        override func viewDidMoveToWindow() { super.viewDidMoveToWindow(); handle?.attach(self) }
    }
}
#else
struct ScrollProbe: UIViewRepresentable {
    var handle: ScrollHandle
    func makeUIView(context: Context) -> UIView { let v = UIView(); v.isUserInteractionEnabled = false; handle.probe = v; return v }
    func updateUIView(_ view: UIView, context: Context) { handle.probe = view }
}
#endif

/// Rows below each other. A VStack asks each row for its size several times;
/// this asks once, and SwiftUI keeps the answers of rows that did not change.
struct RowStack: Layout {
    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let width = proposal.width ?? 400
        let ask = ProposedViewSize(width: width, height: nil)
        let height = subviews.reduce(CGFloat(0)) { $0 + $1.sizeThatFits(ask).height }
        return CGSize(width: width, height: height + RowRoom.spacing * CGFloat(max(0, subviews.count - 1)))
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let ask = ProposedViewSize(width: bounds.width, height: nil)
        var y = bounds.minY
        for view in subviews {
            view.place(at: CGPoint(x: bounds.minX, y: y), anchor: .topLeading, proposal: ask)
            y += view.sizeThatFits(ask).height + RowRoom.spacing
        }
    }

    // Without these SwiftUI asks every row for its guides.
    func explicitAlignment(of guide: HorizontalAlignment, in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGFloat? { nil }
    func explicitAlignment(of guide: VerticalAlignment, in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGFloat? { nil }
}

/// Takes the room it is offered, whatever is in it. The views around a scroll
/// view (a bar at its edge, a stack) ask how small and how large it can be, and
/// a scroll view answers by measuring all that is in it: half the time a chat
/// took to open (Tools/action-profile.sh).
struct TakesRoom: Layout {
    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        proposal.replacingUnspecifiedDimensions(by: CGSize(width: 320, height: 320))
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        subviews.first?.place(at: bounds.origin, anchor: .topLeading, proposal: ProposedViewSize(bounds.size))
    }

    func explicitAlignment(of guide: HorizontalAlignment, in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGFloat? { nil }
    func explicitAlignment(of guide: VerticalAlignment, in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGFloat? { nil }
}

extension View {
    /// For a scroll view that fills its place (`TakesRoom`).
    func takesRoom() -> some View { TakesRoom { self } }
}

/// One view as it is, without its alignment guides. The stack around a message
/// asks where its first line is, and that question goes down into each stack
/// and text of the answer, again for each streamed word: a third of the time a
/// word took (Tools/ThreadBench).
struct NoGuides: Layout {
    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        subviews.first?.sizeThatFits(proposal) ?? .zero
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        subviews.first?.place(at: bounds.origin, anchor: .topLeading, proposal: ProposedViewSize(bounds.size))
    }

    func explicitAlignment(of guide: HorizontalAlignment, in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGFloat? { nil }
    func explicitAlignment(of guide: VerticalAlignment, in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGFloat? { nil }
}
