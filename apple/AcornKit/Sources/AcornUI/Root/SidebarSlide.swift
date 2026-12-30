#if os(macOS)
import AppKit
import SwiftUI

nonisolated final class SidebarWidths: @unchecked Sendable {
    private let lock = NSLock()
    private var now: CGFloat = 0
    private var shown: CGFloat = 0
    private var still = false

    var sidebar: CGFloat { lock.withLock { now } }
    var open: CGFloat { lock.withLock { shown } }
    var sidebarIsAtRest: Bool { lock.withLock { still } }

    func set(sidebar: CGFloat) { lock.withLock { now = sidebar } }
    func set(open: CGFloat) { lock.withLock { shown = open } }
    func set(atRest: Bool) { lock.withLock { still = atRest } }
}

@MainActor @Observable
final class SidebarSlide {
    private(set) var isMoving = false
    private(set) var number = 0
    nonisolated let widths = SidebarWidths()
    @ObservationIgnored private var wantsMoving = false
    @ObservationIgnored private var settle: Task<Void, Never>?

    nonisolated static let stillAfter: Duration = .milliseconds(150)

    func sidebarMoved(to width: CGFloat, byHand: Bool) {
        let before = widths.sidebar
        widths.set(sidebar: width)
        if byHand {
            settle?.cancel()
            if width > 0.5 { widths.set(open: width) }
            widths.set(atRest: true)
            want(moving: false)
            return
        }
        if abs(width - before) < 0.5, widths.sidebarIsAtRest { return }
        widths.set(atRest: false)
        let open = widths.open
        want(moving: open > 0.5 && width > 0.5 && width < open - 0.5)
        settle?.cancel()
        settle = Task { [weak self] in
            try? await Task.sleep(for: Self.stillAfter)
            guard !Task.isCancelled, let self else { return }
            let now = self.widths.sidebar
            if now > 0.5 { self.widths.set(open: now) }
            self.widths.set(atRest: true)
            self.want(moving: false)
        }
    }

    private func want(moving: Bool) {
        guard moving != wantsMoving else { return }
        wantsMoving = moving
        DispatchQueue.main.async { [weak self] in
            guard let self, self.isMoving != moving else { return }
            if moving { self.number += 1 }
            self.isMoving = moving
        }
    }
}

extension EnvironmentValues {
    @Entry var sidebarSlide: SidebarSlide?
}

struct SidebarSlideWatch: NSViewRepresentable {
    var slide: SidebarSlide

    func makeNSView(context: Context) -> Probe {
        let probe = Probe()
        probe.slide = slide
        return probe
    }

    func updateNSView(_ probe: Probe, context: Context) {
        probe.slide = slide
        probe.watchIfNeeded()
    }

    final class Probe: NSView {
        var slide: SidebarSlide?
        private weak var column: NSView?

        override func hitTest(_ point: NSPoint) -> NSView? { nil }

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            stopWatching()
            DispatchQueue.main.async { [weak self] in self?.watchIfNeeded() }
        }

        func watchIfNeeded() {
            guard column == nil, let root = window?.contentView, let column = Self.sidebarColumn(in: root) else { return }
            self.column = column
            column.postsFrameChangedNotifications = true
            NotificationCenter.default.addObserver(self, selector: #selector(moved), name: NSView.frameDidChangeNotification, object: column)
            moved()
        }

        private func stopWatching() {
            NotificationCenter.default.removeObserver(self)
            column = nil
        }

        @objc private func moved() {
            guard let column else { return }
            slide?.sidebarMoved(to: column.frame.width, byHand: NSEvent.pressedMouseButtons != 0)
        }

        static func sidebarColumn(in view: NSView) -> NSView? {
            if let split = view as? NSSplitView, let owner = split.delegate as? NSSplitViewController,
               let item = owner.splitViewItems.first(where: { $0.behavior == .sidebar }) {
                return split.arrangedSubviews.first { item.viewController.view.isDescendant(of: $0) }
            }
            for v in view.subviews { if let column = sidebarColumn(in: v) { return column } }
            return nil
        }
    }
}

nonisolated final class ThreadRoom: @unchecked Sendable {
    struct Seen: Equatable, Sendable {
        var room: CGFloat
        var sidebar: CGFloat
    }

    private let lock = NSLock()
    private var atRest: Seen?
    private var latest: Seen?
    private var held: (number: Int, width: CGFloat)?

    func saw(_ seen: Seen, sidebarAtRest: Bool) {
        lock.withLock {
            latest = seen
            if sidebarAtRest { atRest = seen }
        }
    }

    @MainActor func width(most: CGFloat, slide: SidebarSlide) -> CGFloat {
        let moving = slide.isMoving, number = slide.number, open = slide.widths.open
        return lock.withLock {
            guard moving else {
                held = nil
                return most
            }
            if let held, held.number == number { return held.width }
            let width = atRest.flatMap { rest in latest.flatMap { Self.held(most: most, atRest: rest, latest: $0, open: open) } } ?? most
            held = (number, width)
            return width
        }
    }

    static func held(most: CGFloat, atRest: Seen, latest: Seen, open: CGFloat) -> CGFloat? {
        let moved = latest.sidebar - atRest.sidebar
        guard abs(moved) > 0.5 else { return nil }
        let perPoint = (latest.room - atRest.room) / moved
        let end: CGFloat = moved < 0 ? 0 : open
        let roomAtEnd = latest.room + perPoint * (end - latest.sidebar)
        return max(0, min(most, atRest.room, roomAtEnd))
    }
}

struct ThreadRoomReader: Layout {
    var room: ThreadRoom
    var widths: SidebarWidths

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        subviews.first?.sizeThatFits(proposal) ?? .zero
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        if let width = proposal.width, width.isFinite, width > 0 {
            room.saw(.init(room: width, sidebar: widths.sidebar), sidebarAtRest: widths.sidebarIsAtRest)
        }
        subviews.first?.place(at: bounds.origin, anchor: .topLeading, proposal: proposal)
    }
}
#endif
