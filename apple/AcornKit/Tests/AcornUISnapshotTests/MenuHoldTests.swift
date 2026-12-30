#if os(macOS)
import AppKit
import Observation
import SwiftUI
import Testing
@testable import AcornUI

@MainActor @Suite("The hold of an open menu")
struct MenuHoldTests {
    @Test func onlyClosingAMenuDrawsItsItemsAgain() {
        let menu = NSMenu()
        nonisolated(unsafe) var drawsAgain = false
        withObservationTracking {
            _ = SteadyItems { Text("One") }.body
        } onChange: {
            drawsAgain = true
        }
        NotificationCenter.default.post(name: NSMenu.didBeginTrackingNotification, object: menu)
        #expect(!drawsAgain)
        NotificationCenter.default.post(name: NSMenu.didEndTrackingNotification, object: menu)
        #expect(drawsAgain)
    }

    @Test func aMenuIsOnScreenAfterATurnOfTheRunLoop() async {
        let center = NotificationCenter(), menu = NSMenu()
        let tracking = MenuTracking(center: center, longestSilence: 600)
        center.post(name: NSMenu.didBeginTrackingNotification, object: menu)
        #expect(!tracking.isOnScreen)
        for _ in 0..<1000 where !tracking.isOnScreen { try? await Task.sleep(for: .milliseconds(10)) }
        #expect(tracking.isOnScreen)
        center.post(name: NSMenu.didEndTrackingNotification, object: menu)
        #expect(!tracking.isOnScreen && tracking.closings == 1)
    }
}
#endif
