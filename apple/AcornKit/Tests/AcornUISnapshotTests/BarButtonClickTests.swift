#if os(macOS)
import AppKit
import SwiftUI
import Testing
@testable import AcornUI

@MainActor @Suite struct BarButtonClickTests {
    @Test func aBarButtonTakesAClickInEveryCornerOfTheAreaThatLightsItUp() async throws {
        let clicks = Clicks()
        let window = try await BarWindow.showing {
            Button { clicks.count += 1 } label: { Text(verbatim: "Pac").clickableWhereItsBarButtonLightsUp() }
        }
        defer { window.close() }
        let lit = try window.areaThatLightsTheBarButtonUp()

        for corner in lit.cornersJustInside { await window.click(corner) }

        #expect(clicks.count == 4)
    }

    @Test func noClickLandsBesideTheAreaThatLightsItUp() async throws {
        let clicks = Clicks()
        let window = try await BarWindow.showing {
            Button { clicks.count += 1 } label: { Text(verbatim: "Pac").clickableWhereItsBarButtonLightsUp() }
        }
        defer { window.close() }
        let lit = try window.areaThatLightsTheBarButtonUp()

        for corner in lit.insetBy(dx: -3, dy: -3).cornersJustInside { await window.click(corner) }

        #expect(clicks.count == 0)
    }

    @Test func aBackButtonThatFindsNoRoomInTheBarKeepsItsNameInTheMenu() async throws {
        let window = try await BarWindow.showing { ToolbarBackButton(label: "Back") {} }
        defer { window.close() }

        let names = (window.toolbar?.items ?? []).compactMap { $0.menuFormRepresentation?.title }

        #expect(names.contains("Back"))
    }
}

@MainActor private final class Clicks {
    var count = 0
}

private struct NoBarButton: Error {
    var viewsOfTheBar: [String]
}

private final class BarWindow: NSWindow {
    override var isKeyWindow: Bool { true }
    override var isMainWindow: Bool { true }
    override func noResponder(for event: Selector) {}

    static func showing(@ViewBuilder button: @escaping () -> some View) async throws -> BarWindow {
        let page = NavigationSplitView {
            Color.clear
        } detail: {
            Color.clear.toolbar { ToolbarItem(placement: .principal, content: button) }
        }
        let host = NSHostingController(rootView: page)
        host.sceneBridgingOptions = .all
        let window = BarWindow(contentRect: NSRect(x: -32000, y: -32000, width: 700, height: 400),
                               styleMask: [.titled, .resizable, .fullSizeContentView], backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.animationBehavior = .none
        window.contentViewController = host
        window.toolbar = NSToolbar(identifier: "bar")
        window.toolbarStyle = .unified
        window.titleVisibility = .hidden
        window.setContentSize(CGSize(width: 700, height: 400))
        window.setFrameOrigin(NSPoint(x: -32000, y: -32000))
        window.orderBack(nil)
        try await Task.sleep(for: .seconds(1))
        return window
    }

    func areaThatLightsTheBarButtonUp() throws -> CGRect {
        guard let frame = contentView?.superview else { throw NoBarButton(viewsOfTheBar: []) }
        let lit = Self.views(under: frame).first { view in
            String(describing: type(of: view)).contains("ToolbarItemHostingView") && view.trackingAreas.contains { $0.options.contains(.inVisibleRect) }
        }
        guard let lit else {
            throw NoBarButton(viewsOfTheBar: Self.views(under: frame).filter { $0.convert($0.bounds, to: nil).minY > self.frame.height - 60 }.map { "\(type(of: $0)) \($0.trackingAreas.count)" })
        }
        return lit.convert(lit.bounds, to: nil)
    }

    func click(_ point: CGPoint) async {
        sendEvent(mouse(.leftMouseDown, at: point))
        try? await Task.sleep(for: .milliseconds(20))
        sendEvent(mouse(.leftMouseUp, at: point))
        try? await Task.sleep(for: .milliseconds(40))
    }

    private func mouse(_ type: NSEvent.EventType, at point: CGPoint) -> NSEvent {
        NSEvent.mouseEvent(with: type, location: point, modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: windowNumber,
                           context: nil, eventNumber: 0, clickCount: 1, pressure: type == .leftMouseUp ? 0 : 1)!
    }

    private static func views(under view: NSView) -> [NSView] {
        [view] + view.subviews.flatMap(views)
    }
}

private extension CGRect {
    var cornersJustInside: [CGPoint] {
        let inside = insetBy(dx: 1, dy: 1)
        return [CGPoint(x: inside.minX, y: inside.minY), CGPoint(x: inside.maxX, y: inside.minY),
                CGPoint(x: inside.minX, y: inside.maxY), CGPoint(x: inside.maxX, y: inside.maxY)]
    }
}
#endif
