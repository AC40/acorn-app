#if os(macOS)
import AppKit
import Testing
@testable import AcornComputer

@Suite("A bot's scroll goes the way it says", .serialized)
@MainActor
struct ScrollTests {
    enum Way: String, CaseIterable, Sendable {
        case down, up, right, left

        var params: [String: JSONValue] {
            switch self {
            case .down: ["x": 1, "y": 1, "dy": 300]
            case .up: ["x": 1, "y": 1, "dy": -300]
            case .right: ["x": 1, "y": 1, "dx": 300]
            case .left: ["x": 1, "y": 1, "dx": -300]
            }
        }

        var direction: CGVector {
            switch self {
            case .down: CGVector(dx: 0, dy: 1)
            case .up: CGVector(dx: 0, dy: -1)
            case .right: CGVector(dx: 1, dy: 0)
            case .left: CGVector(dx: -1, dy: 0)
            }
        }
    }

    private static let point = CGPoint(x: 40, y: 60)

    private func posts(_ way: Way) throws -> [InputEvents.Post] {
        guard case .scroll(_, let dx, let dy) = try ComputerCommand(.scroll, way.params) else {
            Issue.record("not a scroll")
            return []
        }
        return Array(InputEvents.scrollPosts(at: Self.point, dx: dx, dy: dy))
    }

    private func signs(_ v: CGVector) -> CGVector {
        func sign(_ n: CGFloat) -> CGFloat { n == 0 ? 0 : n > 0 ? 1 : -1 }
        return CGVector(dx: sign(v.dx), dy: sign(v.dy))
    }

    @Test(arguments: Way.allCases)
    func movesARealScrollView(_ way: Way) throws {
        let moved = try Page().moved(by: posts(way).map(\.event))
        #expect(signs(moved) == way.direction, "\(way.rawValue) moved the view by \(moved)")
    }

    @Test(arguments: Way.allCases)
    func theEventsAddUpToTheWay(_ way: Way) throws {
        let sent = try posts(way).map(\.event)
        #expect(sent.count == 3)
        #expect(sent.allSatisfy { $0.location == Self.point })
        let right = sent.map { -$0.getIntegerValueField(.scrollWheelEventPointDeltaAxis2) }.reduce(0, +)
        let down = sent.map { -$0.getIntegerValueField(.scrollWheelEventPointDeltaAxis1) }.reduce(0, +)
        #expect(CGVector(dx: Double(right), dy: Double(down)) == CGVector(dx: way.direction.dx * 300, dy: way.direction.dy * 300))
        for event in sent {
            let seen = try #require(NSEvent(cgEvent: event))
            #expect(signs(CGVector(dx: -seen.scrollingDeltaX, dy: -seen.scrollingDeltaY)) == way.direction)
        }
    }

    @Test(arguments: Way.allCases)
    func anAppThatReversesTheWheelLeavesItAlone(_ way: Way) throws {
        let moved = try Page().moved(by: posts(way).map(WheelReverser.pass))
        #expect(signs(moved) == way.direction, "\(way.rawValue) moved the view by \(moved)")
    }

    @Test(arguments: Way.allCases)
    func theModelReversesAWheelAtTheDeviceStage(_ way: Way) throws {
        let wheel = try posts(way).map { InputEvents.Post(event: $0.event, place: .cghidEventTap) }
        let moved = try Page().moved(by: wheel.map(WheelReverser.pass))
        #expect(signs(moved) == CGVector(dx: -way.direction.dx, dy: -way.direction.dy))
    }
}

private enum WheelReverser {
    static func pass(_ post: InputEvents.Post) throws -> CGEvent {
        let e = try #require(post.event.copy())
        guard post.place == .cghidEventTap,
              e.getIntegerValueField(.scrollWheelEventScrollPhase) == 0,
              e.getIntegerValueField(.scrollWheelEventMomentumPhase) == 0 else { return e }
        let lines: [CGEventField] = [.scrollWheelEventDeltaAxis1, .scrollWheelEventDeltaAxis2]
        let fixed: [CGEventField] = [.scrollWheelEventFixedPtDeltaAxis1, .scrollWheelEventFixedPtDeltaAxis2]
        let points: [CGEventField] = [.scrollWheelEventPointDeltaAxis1, .scrollWheelEventPointDeltaAxis2]
        let was = (lines.map(e.getIntegerValueField), fixed.map(e.getDoubleValueField), points.map(e.getIntegerValueField))
        for (field, value) in zip(lines, was.0) { e.setIntegerValueField(field, value: -value) }
        for (field, value) in zip(fixed, was.1) { e.setDoubleValueField(field, value: -value) }
        for (field, value) in zip(points, was.2) { e.setIntegerValueField(field, value: -value) }
        return e
    }
}

@MainActor
private final class Page {
    private final class Sheet: NSView {
        override var isFlipped: Bool { true }
    }

    private final class Scroller: NSScrollView {
        override class var isCompatibleWithResponsiveScrolling: Bool { false }
    }

    private static let middle = NSPoint(x: 1000, y: 1000)
    private let window: NSWindow
    private let scroller: NSScrollView

    init() {
        let frame = NSRect(x: 0, y: 0, width: 200, height: 200)
        window = NSWindow(contentRect: frame, styleMask: .borderless, backing: .buffered, defer: true)
        window.isReleasedWhenClosed = false
        scroller = Scroller(frame: frame)
        scroller.hasVerticalScroller = true
        scroller.hasHorizontalScroller = true
        scroller.documentView = Sheet(frame: NSRect(x: 0, y: 0, width: 2200, height: 2200))
        window.contentView = scroller
        scroller.contentView.scroll(to: Self.middle)
    }

    func moved(by events: [CGEvent]) throws -> CGVector {
        #expect(scroller.contentView.bounds.origin == Self.middle)
        for event in events { scroller.scrollWheel(with: try #require(NSEvent(cgEvent: event))) }
        let end = Date(timeIntervalSinceNow: 1)
        while scroller.contentView.bounds.origin == Self.middle, Date() < end {
            RunLoop.main.run(until: Date(timeIntervalSinceNow: 0.02))
        }
        #expect(!window.isVisible)
        let origin = scroller.contentView.bounds.origin
        return CGVector(dx: origin.x - Self.middle.x, dy: origin.y - Self.middle.y)
    }
}
#endif
