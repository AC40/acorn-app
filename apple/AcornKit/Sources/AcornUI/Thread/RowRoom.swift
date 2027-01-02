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

struct RowSpan: Equatable {
    var thread: String
    var first: String
    var last: String
    var toEnd: Bool
}

@MainActor @Observable
final class RowRoom {
    var span: RowSpan?

    nonisolated static let spacing: CGFloat = 14
    static let low: CGFloat = 900, near: CGFloat = 350, fill: CGFloat = 1200, high: CGFloat = 3000

    @ObservationIgnored private(set) var ids: [String] = []
    @ObservationIgnored private(set) var thread = ""
    @ObservationIgnored private var start = 0
    @ObservationIgnored private var stead: (gone: String, by: String)?
    @ObservationIgnored private var heights: [String: CGFloat] = [:]
    @ObservationIgnored private var measured: Set<String> = []
    @ObservationIgnored private var sum: CGFloat = 0
    @ObservationIgnored var header: CGFloat = 0 { didSet { if header != oldValue { hold() } } }
    @ObservationIgnored var builtAbove = Date.distantPast
    @ObservationIgnored var travels = false
    @ObservationIgnored private var changes = 0
    @ObservationIgnored private var later: Task<Void, Never>?
    @ObservationIgnored var onBuilt: (() -> Void)?
    @ObservationIgnored var screen: (top: CGFloat, height: CGFloat) = (0, 0)
    @ObservationIgnored var isTallerThanScreen = false
    @ObservationIgnored var width: CGFloat = 0 { didSet { if oldValue > 0, abs(width - oldValue) > 0.5 { reflow() } } }

    @ObservationIgnored private var anchor: (id: String, y: CGFloat)?
    @ObservationIgnored var shift: ((CGFloat) -> Void)?
    @ObservationIgnored var port: Port?

    struct Port {
        var offset: () -> CGFloat
        var range: () -> ClosedRange<CGFloat>
        var move: (CGFloat) -> Void
        var screen: () -> (top: CGFloat, height: CGFloat)? = { nil }
    }

    enum Spot {
        case start(CGFloat)
        case part(CGFloat)
        case middle(under: CGFloat, point: () -> CGFloat? = { nil })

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

    private struct Aim { var id: String; var spot: Spot; var short: CGFloat; var until: Date; var since = Date.now }
    @ObservationIgnored private var aim: Aim?
    @ObservationIgnored private var placed: CGFloat?
    var isAiming: Bool {
        if let aim, aim.until < .now { release() }
        return aim != nil
    }

    func use(_ rows: [ThreadRow], thread: String) {
        let new = rows.map(\.id)
        if self.thread == thread { replaceLost(new) } else { stead = nil }
        ids = new
        self.thread = thread
        start = Self.firstBuilt(rows, screen: screen.height)
        if let new = rows.lastIndex(of: .newMessages), rows.count - new < 40 { start = max(0, min(start, new - 5)) }
    }

    private func replaceLost(_ new: [String]) {
        func next(_ id: String) -> String? {
            guard !new.contains(id), let old = ids.firstIndex(of: id) else { return nil }
            let left = Set(new)
            return ids[old...].first(where: left.contains)
        }
        if let first = span?.first, let next = next(stead?.gone == first ? stead?.by ?? first : first) { stead = (first, next) }
        if let id = anchor?.id, let next = next(id), let y = y(next) { anchor = (next, y) }
    }

    static func firstBuilt(_ rows: [ThreadRow], screen: CGFloat) -> Int {
        let screen = screen > 0 ? screen : 900
        let filled = count(rows.reversed(), fill: screen), ready = count(rows.reversed(), fill: screen + near + 100)
        return rows.count - min(rows.count, max(3, filled, min(ready, 9)))
    }

    static func around(_ index: Int, in rows: [ThreadRow], screen: CGFloat) -> Range<Int> {
        let screen = screen > 0 ? screen : 900
        let above = count(rows[..<index].reversed(), fill: screen / 2), below = count(rows[index...], fill: screen)
        return max(0, index - max(above, 4))..<min(rows.count, index + max(below, 6))
    }

    private static func count(_ rows: some Sequence<ThreadRow>, fill height: CGFloat) -> Int {
        var missing = height, count = 0
        for row in rows where missing > 0 {
            missing -= row.leastHeight + spacing
            count += 1
        }
        return count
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

    private func step(_ id: String) -> CGFloat {
        if let h = heights[id] { return h + Self.spacing }
        let h = measured.isEmpty ? 80 : min(max(sum / CGFloat(measured.count), 24), 400).rounded()
        heights[id] = h
        return h + Self.spacing
    }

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
        screen.top += now - old.y
        shift(now - old.y)
    }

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

    func reported(at now: Date = .now) {
        guard isAiming, !travels, let aim, let placed, let port, abs(port.offset() - placed) > 2 else { return }
        if now.timeIntervalSince(aim.since) > 1 { release() } else { place() }
    }

    func offset(of id: String, _ spot: Spot, short: CGFloat = 0) -> CGFloat? {
        guard measured.contains(id) else { return nil }
        return likelyOffset(of: id, spot, short: short)
    }

    func lookAtTheRealPlace() {
        if let now = port?.screen(), now.height > 0 { screen = now }
    }

    private func likelyOffset(of id: String, _ spot: Spot, short: CGFloat) -> CGFloat? {
        lookAtTheRealPlace()
        guard let port, screen.height > 0, let y = y(id) else { return nil }
        let h = step(id) - Self.spacing
        let now = port.offset(), range = port.range()
        let goal = now + spot.top(y: y, height: h, screen: screen.height) + short * screen.height - (screen.top - Self.spacing)
        return min(max(goal, range.lowerBound), range.upperBound)
    }

    func place() {
        guard let aim, !travels, let port, let y = y(aim.id), let goal = likelyOffset(of: aim.id, aim.spot, short: aim.short) else { return }
        let missing = goal - port.offset()
        anchor = (aim.id, y)
        placed = goal
        guard abs(missing) > 0.5 else { return }
        screen.top += missing
        port.move(missing)
    }

    func startsAbove(_ id: String) -> Bool { y(id).map { $0 < screen.top - Self.spacing } ?? false }

    func isOnScreen(_ id: String) -> Bool {
        guard let y = y(id), let height = heights[id] else { return false }
        let top = screen.top - Self.spacing
        return y < top + screen.height && y + height > top
    }

    var isReady: Bool { range().allSatisfy { measured.contains(ids[$0]) } }

    var isBuiltToEnd: Bool { !ids.isEmpty && range().upperBound == ids.count }

    var isAtEnd: Bool {
        guard isAiming, isReady, range().upperBound == ids.count, let placed, let port else { return false }
        return aim?.short == 0 && placed > port.range().upperBound - 40
    }

    func rest() async {
        var last = -1, still = 0
        for _ in 0..<60 where still < 2 && !Task.isCancelled {
            try? await Task.sleep(for: .milliseconds(16))
            still = isReady && last == changes ? still + 1 : 0
            last = changes
        }
    }

    static func top(offset: CGFloat, inset: CGFloat) -> CGFloat { offset + inset - 16 }

    var spot: (row: String, into: CGFloat)? {
        guard shift != nil, let anchor = row(at: screen.top - header - Self.spacing), let height = heights[anchor.id], height > 0 else { return nil }
        return (anchor.id, min(max((screen.top - Self.spacing - anchor.y) / height, 0), 1))
    }

    func build() {
        guard screen.height > 0 else { return }
        hold()
        // While the thread follows its end, the end is on screen. The scroll view
        // tells its new place only later: after an older page had come in, rows
        // far from the end were built here, and thrown away again.
        let end = max(0, space(0..<ids.count) - screen.height)
        let top = shift == nil && !isAiming ? end : min(screen.top - header - Self.spacing, end)
        look(top: top)
        let isFirst = span?.thread != thread
        guard let new = fit(top: top, bottom: top + screen.height) ?? (isFirst ? range() : nil), let next = span(new) else { return }
        if new.lowerBound < range().lowerBound { builtAbove = .now }
        span = next
    }

    var coversScreen: Bool {
        guard screen.height > 0, !ids.isEmpty else { return true }
        let end = max(0, space(0..<ids.count) - screen.height)
        let built = range(), top = min(screen.top - header - Self.spacing, end), bottom = top + screen.height
        let isBuiltAbove = built.lowerBound == 0 || space(0..<built.lowerBound) + Self.spacing <= top + 1
        return isBuiltAbove && (built.upperBound == ids.count || space(0..<built.upperBound) >= bottom - 1)
    }

    func letGoOfARowThatIsGone() {
        if let aim, !ids.contains(aim.id) { release() }
    }

    func look(top: CGFloat) {
        guard !isAiming, let row = row(at: top) else { return }
        anchor = row
    }

    private func row(at top: CGFloat) -> (id: String, y: CGFloat)? {
        var y: CGFloat = 0
        for id in ids {
            let next = y + step(id)
            if next > top || id == ids.last { return (id, y + header) }
            y = next
        }
        return nil
    }

    func space(_ range: Range<Int>) -> CGFloat {
        range.isEmpty ? 0 : range.reduce(0) { $0 + step(ids[$1]) } - Self.spacing
    }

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

    func fit(top: CGFloat, bottom: CGFloat) -> Range<Int>? {
        guard !travels, !isAiming || placed != nil, !ids.isEmpty, bottom > top else { return nil }
        let now = range()
        var starts: [CGFloat] = [0]
        starts.reserveCapacity(ids.count + 1)
        for id in ids { starts.append(starts[starts.count - 1] + step(id)) }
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
        guard now.overlaps(seen) else { return full }
        let above = top - starts[now.lowerBound], below = starts[now.upperBound] - bottom
        var from = now.lowerBound, to = now.upperBound
        if above < Self.low { from = min(from, max(full.lowerBound, above > Self.near ? from - 1 : row(top - Self.near))) } else if above > Self.high { from = max(from, full.lowerBound) }
        if below < Self.low { to = max(to, min(full.upperBound, below > Self.near ? to + 1 : row(bottom + Self.near) + 1)) } else if below > Self.high { to = min(to, full.upperBound) }
        let new = from..<max(to, from + 1)
        return new == now ? nil : new
    }
}

struct ThreadRows: View {
    var rows: [ThreadRow]
    var bot: Bot
    var authors: [String: Bot]
    var isCommand: Bool
    var seen: Int?
    var thread: ThreadStore
    var place: ThreadPlace
    var room: RowRoom

    var body: some View {
        let built = room.range().clamped(to: 0..<rows.count)
        space(0..<built.lowerBound)
        ForEach(rows[built]) { row in
            BuiltRow(row: row, bot: bot, authors: authors, isCommand: isCommand,
                     seen: seen.flatMap { row.lastSeq > $0 ? $0 : nil }, thread: thread, place: place, room: room)
                .equatable()
                .id(row.id)
                .transition(transition(of: row))
        }
        space(built.upperBound..<rows.count)
    }

    private func transition(of row: ThreadRow) -> AnyTransition {
        if row.isFromUser { return .riseFromMessageField(startsBehindIt: room.isTallerThanScreen) }
        return row.takesThePlaceOfTheDots ? .thereAtOnce : .opacity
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
            .threadWidth(steadyLines: row.isBotText)
            .frame(maxWidth: .infinity)
            .modifier(TrackPlace(id: row.id, place: place))
            .modifier(SeenEnd(seq: row.lastSeq, seen: seen, thread: thread))
            .coordinateSpace(.named(HitPlace.space))
            .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { room.note(row.id, $0) }
    }
}

@MainActor
struct SlideToNextPlace {
    static let longest = RowRoom.near
    static let wait = 0.25

    struct Room: Equatable {
        var size: CGSize
        var top: CGFloat
        var bottom: CGFloat
    }

    enum Cause: Equatable {
        case newRow
        case growth(in: Room)
    }

    private var until = 0.0
    private var place: CGFloat?
    private var cause = Cause.newRow
    private var time = Motion.slideTime

    private var isArmed: Bool { CACurrentMediaTime() < until }

    mutating func arm(at offset: CGFloat?, time: Double = Motion.slideTime) {
        guard !Motion.reduced else { return }
        self.time = time
        cause = .newRow
        place = offset
        until = CACurrentMediaTime() + Self.wait
    }

    mutating func armForGrowth(at offset: CGFloat?, in room: Room) {
        guard !Motion.reduced, !isArmed || cause != .newRow else { return }
        if !isArmed || cause != .growth(in: room) { place = offset }
        cause = .growth(in: room)
        time = Motion.slideTime
        until = CACurrentMediaTime() + Self.wait
    }

    mutating func disarm() { until = 0 }

    static func slides(_ cause: Cause, in room: Room, fromEnd: CGFloat) -> Bool {
        guard case .growth(let before) = cause else { return true }
        return before == room && abs(fromEnd) <= 1
    }

    mutating func moved(to offset: CGFloat, fromEnd: CGFloat, in room: Room, content: CALayer?, down: CGFloat) {
        guard isArmed, let from = place, abs(offset - from) > 0.5 else { return }
        guard Self.slides(cause, in: room, fromEnd: fromEnd) else { return disarm() }
        place = offset
        let way = min(max(offset - from, -Self.longest), Self.longest)
        guard let content else { return }
        let slide = CASpringAnimation(perceptualDuration: time, bounce: 0)
        slide.keyPath = "position.y"
        slide.isAdditive = true
        slide.fromValue = way * down
        slide.toValue = 0
        slide.duration = slide.settlingDuration
        slide.fillMode = .backwards
        content.add(slide, forKey: nil)
    }
}

@MainActor
final class ScrollHandle {
    static let glideTime = 0.3
    var onReader: (() -> Void)?
    var onMove: (() -> Void)?
    private var slides = SlideToNextPlace()

    func slideToNextPlace(time: Double = Motion.slideTime) { slides.arm(at: offsetOnScreen ?? offset, time: time) }

    var onScreen: (offset: CGFloat, inset: CGFloat, height: CGFloat)? {
        guard let room, let offset else { return nil }
        return (offset, room.top, room.size.height - room.top - room.bottom)
    }

    func slideWithGrowth() {
        guard let room else { return }
        slides.armForGrowth(at: offset, in: room)
    }

    func stopSliding() { slides.disarm() }

    #if os(macOS)
    fileprivate weak var probe: NSView?
    private var watch: (view: NSScrollView, token: any NSObjectProtocol)?
    private var keyWatch: Any?
    private var placeWatch: (any NSObjectProtocol)?
    private static let scrollKeyCodes: Set<UInt16> = [49, 115, 116, 119, 121, 125, 126]

    func attach(_ view: NSView) {
        probe = view
        listen()
    }

    private func listen() {
        guard let scroll = probe?.enclosingScrollView, watch?.view !== scroll else { return }
        if let watch { NotificationCenter.default.removeObserver(watch.token) }
        watch = (scroll, NotificationCenter.default.addObserver(forName: NSScrollView.didLiveScrollNotification, object: scroll, queue: nil) { [weak self] _ in
            MainActor.assumeIsolated { self?.onReader?() }
        })
        if let placeWatch { NotificationCenter.default.removeObserver(placeWatch) }
        placeWatch = NotificationCenter.default.addObserver(forName: NSView.boundsDidChangeNotification, object: scroll.contentView, queue: nil) { [weak self] _ in
            MainActor.assumeIsolated { self?.placeChanged() }
        }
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
        if let placeWatch { NotificationCenter.default.removeObserver(placeWatch) }
    }

    private var offsetOnScreen: CGFloat? { probe?.enclosingScrollView?.contentView.layer?.presentation()?.bounds.origin.y }

    private func placeChanged() {
        onMove?()
        guard let content = probe?.enclosingScrollView?.documentView, let offset, let room else { return }
        slides.moved(to: offset, fromEnd: range.upperBound - offset, in: room, content: content.layer, down: content.isFlipped ? 1 : -1)
    }

    private var room: SlideToNextPlace.Room? {
        probe?.enclosingScrollView.map { .init(size: $0.contentView.bounds.size, top: $0.contentInsets.top, bottom: $0.contentInsets.bottom) }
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

    var height: CGFloat {
        guard let scroll = probe?.enclosingScrollView else { return 0 }
        return scroll.contentView.bounds.height - scroll.contentInsets.top - scroll.contentInsets.bottom
    }

    var range: ClosedRange<CGFloat> {
        guard let clip = probe?.enclosingScrollView?.contentView else { return 0...0 }
        func at(_ y: CGFloat) -> CGFloat { clip.constrainBoundsRect(CGRect(origin: CGPoint(x: clip.bounds.origin.x, y: y), size: clip.bounds.size)).origin.y }
        let low = at(-100_000)
        return low...max(low, at(1e7))
    }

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
    fileprivate weak var probe: UIView? { didSet { if probe !== oldValue { placeWatch = nil } } }
    private var placeWatch: NSKeyValueObservation?
    private var scroll: UIScrollView? {
        var view = probe?.superview
        while let v = view, !(v is UIScrollView) { view = v.superview }
        return view as? UIScrollView
    }
    var offset: CGFloat? { scroll?.contentOffset.y }

    private var offsetOnScreen: CGFloat? { scroll?.layer.presentation()?.bounds.origin.y }

    fileprivate func listen() {
        guard placeWatch == nil, let scroll else { return }
        placeWatch = scroll.observe(\.contentOffset) { [weak self] _, _ in
            MainActor.assumeIsolated { self?.placeChanged() }
        }
    }

    private func placeChanged() {
        onMove?()
        guard let scroll, let room, !scroll.isTracking, !scroll.isDecelerating else { return slides.disarm() }
        slides.moved(to: scroll.contentOffset.y, fromEnd: range.upperBound - scroll.contentOffset.y, in: room, content: contentLayer, down: 1)
    }

    private var room: SlideToNextPlace.Room? {
        scroll.map { .init(size: $0.bounds.size, top: $0.adjustedContentInset.top, bottom: $0.adjustedContentInset.bottom) }
    }

    private var contentLayer: CALayer? {
        var view = probe
        while let v = view, !(v.superview is UIScrollView) { view = v.superview }
        return view?.layer
    }

    func move(by d: CGFloat) {
        // The property, not `setContentOffset(_:animated:)`: a drag or its
        // momentum goes on.
        guard let scroll else { return }
        let y = scroll.contentOffset.y, top = -scroll.adjustedContentInset.top
        scroll.contentOffset.y = max(y + d, min(y, top))
    }

    var range: ClosedRange<CGFloat> {
        guard let scroll else { return 0...0 }
        let low = -scroll.adjustedContentInset.top
        return low...max(low, scroll.contentSize.height - scroll.bounds.height + scroll.adjustedContentInset.bottom)
    }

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
    func makeUIView(context: Context) -> UIView { let v = Probe(); v.isUserInteractionEnabled = false; v.handle = handle; handle.probe = v; return v }
    func updateUIView(_ view: UIView, context: Context) { handle.probe = view }

    private final class Probe: UIView {
        weak var handle: ScrollHandle?
        override func didMoveToWindow() { super.didMoveToWindow(); handle?.listen() }
    }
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
