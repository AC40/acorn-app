#if os(macOS)
import AppKit
import SwiftUI
import Testing
@testable import AcornUI

@MainActor @Suite struct MainWindowMinimumTests {
    /// AppKit adds the sidebar's width to the window's minimum when the
    /// sidebar opens, so 640 may hold only while the edge is dragged.
    @Test func holdsOnlyWhileTheWindowIsResizedByHand() {
        let window = NSWindow(contentRect: NSRect(x: -32000, y: -32000, width: 700, height: 600), styleMask: [.titled, .resizable], backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        defer { window.close() }
        window.contentViewController = NSHostingController(rootView: Color.clear.frame(minWidth: MacMainView.pageMinWidth, maxWidth: .infinity, maxHeight: .infinity).mainWindowMinimum())
        window.contentView?.layoutSubtreeIfNeeded()
        let idle = window.contentMinSize.width
        #expect(idle <= MacMainView.pageMinWidth)

        NotificationCenter.default.post(name: NSWindow.willStartLiveResizeNotification, object: window)
        #expect(window.contentMinSize.width == 640)
        // SwiftUI sets the page's own again while it lays out.
        window.contentMinSize.width = 400
        #expect(window.contentMinSize.width == 640)

        NotificationCenter.default.post(name: NSWindow.didEndLiveResizeNotification, object: window)
        #expect(window.contentMinSize.width == idle)
    }

    /// The narrowest window has room for the page and the narrowest sidebar;
    /// with less, opening the sidebar would make the window grow.
    @Test func theSidebarFitsInTheSmallestWindow() {
        #expect(MacMainView.pageMinWidth + MacMainView.sidebarMinWidth + MacMainView.sidebarMargin <= MainWindowMinimum.size.width)
    }
}
#endif
