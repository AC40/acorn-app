#if os(macOS)
import AppKit
import Testing
@testable import AcornUI

@Suite("No test shows a window")
struct FarWindowTests {
    @Test func aWindowWithATitleBarStaysFarAway() {
        _ = NSApplication.shared
        let window = FarWindow(size: CGSize(width: 300, height: 200), styleMask: [.titled, .resizable, .fullSizeContentView])
        #expect(window.frame.origin == FarWindow.away)
        let frame = window.frame
        #expect(window.constrainFrameRect(frame, to: NSScreen.main) == frame)
        window.setContentSize(CGSize(width: 700, height: 400))
        window.setFrameOrigin(FarWindow.away)
        #expect(window.frame.origin == FarWindow.away)
        #expect(NSScreen.screens.allSatisfy { !$0.frame.intersects(window.frame) })
        #expect(!window.isVisible)
    }

    @Test func aFarWindowCannotBeSeen() {
        _ = NSApplication.shared
        let window = FarWindow(size: CGSize(width: 300, height: 200))
        window.alphaValue = 1
        #expect(window.alphaValue == 0)
    }

    @Test func anOrderedWindowIsFarAwayAndUnseen() async throws {
        _ = NSApplication.shared
        let window = FarWindow(size: CGSize(width: 300, height: 200)), panel = CallPanel(botName: "Pip")
        defer { window.close(); panel.close() }
        window.orderUnseen()
        panel.orderUnseen()
        try await Task.sleep(for: .milliseconds(300))
        #expect(window.isVisible && window.frame.origin == FarWindow.away && window.alphaValue == 0)
        #expect(panel.isVisible && panel.alphaValue == 0)
    }

    private static let waysToShowAWindow = #"\.(orderBack|orderFront|orderFrontRegardless|makeKeyAndOrderFront|order|popUp|runModal)\("#

    @Test(.readsTheSource) func testsShowTheirWindowsOnlyUnseen() throws {
        for folder in ["AcornKit/Tests", "AcornModules/Tests"] {
            for (name, text) in try SourceFiles.swift(in: folder) where !name.hasSuffix("FarWindow.swift") {
                for (n, line) in text.components(separatedBy: "\n").enumerated() where line.range(of: Self.waysToShowAWindow, options: .regularExpression) != nil {
                    Issue.record("\(folder)/\(name):\(n + 1) shows a window on the screen of the user: use orderUnseen() of FarWindow")
                }
            }
        }
    }
}
#endif
