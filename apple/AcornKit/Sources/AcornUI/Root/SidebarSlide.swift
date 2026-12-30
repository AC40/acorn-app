#if os(macOS)
import AppKit
import SwiftUI

nonisolated final class SidebarWidths: @unchecked Sendable {
    private let lock = NSLock()
    private var now: CGFloat = 0

    var sidebar: CGFloat { lock.withLock { now } }

    func set(sidebar: CGFloat) { lock.withLock { now = sidebar } }
}

@MainActor @Observable
final class SidebarSlide {
    private(set) var open: CGFloat = 0
    nonisolated let widths = SidebarWidths()
    @ObservationIgnored private var settle: Task<Void, Never>?

    nonisolated static let stillAfter: Duration = .milliseconds(150)

    func sidebarMoved(to width: CGFloat, byHand: Bool) {
        widths.set(sidebar: width)
        settle?.cancel()
        settle = Task { [weak self] in
            if !byHand { try? await Task.sleep(for: Self.stillAfter) }
            guard !Task.isCancelled, let self, width > 0.5, self.open != width else { return }
            self.open = width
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
            slide?.sidebarMoved(to: column.frame.width, byHand: NSApp.currentEvent?.type == .leftMouseDragged)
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

struct SteadyLines: Layout {
    struct Memory {
        var room: CGFloat?
        var lines: CGFloat?
    }

    var most: CGFloat
    var open: CGFloat
    var widths: SidebarWidths

    static func lines(room: CGFloat, most: CGFloat, sidebar: CGFloat, open: CGFloat, memory: inout Memory) -> CGFloat {
        guard sidebar > 0.5, sidebar < open - 0.5 else {
            memory.lines = nil
            return min(most, room)
        }
        let lines = memory.lines ?? max(room - (open - sidebar), room / 2)
        memory.lines = lines
        return min(most, lines)
    }

    func makeCache(subviews: Subviews) -> Memory { Memory() }

    func updateCache(_ memory: inout Memory, subviews: Subviews) {}

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache memory: inout Memory) -> CGSize {
        guard let text = subviews.first else { return .zero }
        guard let width = proposal.width, width.isFinite, width > 0 else { return text.sizeThatFits(proposal) }
        memory.room = width
        return CGSize(width: min(most, width), height: text.sizeThatFits(held(proposal, room: width, memory: &memory)).height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache memory: inout Memory) {
        let room = memory.room.flatMap { abs(min(most, $0) - bounds.width) < 0.5 ? $0 : nil } ?? bounds.width
        subviews.first?.place(at: bounds.origin, anchor: .topLeading, proposal: held(proposal, room: room, memory: &memory))
    }

    private func held(_ proposal: ProposedViewSize, room: CGFloat, memory: inout Memory) -> ProposedViewSize {
        ProposedViewSize(width: Self.lines(room: room, most: most, sidebar: widths.sidebar, open: open, memory: &memory), height: proposal.height)
    }
}
#endif
