#if os(macOS)
import AppKit
import SwiftUI
import Testing
@testable import AcornUI

@MainActor @Suite("The menu of a tile in a list") struct TileMenuTests {
    @Test func aRightClickReachesTheTileAndNotTheRowOfTheList() async throws {
        let window = NSWindow(contentRect: NSRect(x: -32000, y: -32000, width: 260, height: 300), styleMask: [.titled], backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        defer { window.close() }
        let root = NSHostingView(rootView: List {
            HStack {
                Text("One").frame(width: 60, height: 60).tileMenu(radius: 8) { Button("Pin One") {} }
                Text("Two").frame(width: 60, height: 60).tileMenu(radius: 8) { Button("Pin Two") {} }
            }
        })
        window.contentView = root
        window.orderFrontRegardless()
        var tiles: [TileMenuView] = []
        for _ in 0..<100 where tiles.count < 2 {
            try await Task.sleep(for: .milliseconds(20))
            root.layoutSubtreeIfNeeded()
            tiles = Self.tiles(in: root)
        }
        try #require(tiles.count == 2)
        for tile in tiles {
            let point = tile.convert(NSPoint(x: 30, y: 30), to: nil)
            #expect(try Self.hit(Self.press(point, .leftMouseDown, in: window), tiles, in: window) !== tile)
            #expect(try Self.hit(Self.press(point, .rightMouseDown, in: window), tiles, in: window) === tile)
            for (flags, takers) in [(NSEvent.ModifierFlags(), []), (.control, [tile])] {
                let press = try Self.press(point, .leftMouseDown, flags, in: window)
                #expect(tiles.filter { $0.takesFromList(press) } == takers)
            }
        }
        let titles = try tiles.map { tile in
            let menu = try #require(tile.makeMenu?())
            menu.update()
            return menu.items.map(\.title)
        }
        #expect(Set(titles) == [["Pin One"], ["Pin Two"]])
    }

    private static func tiles(in view: NSView) -> [TileMenuView] {
        (view as? TileMenuView).map { [$0] } ?? view.subviews.flatMap(tiles)
    }

    private static func press(_ point: NSPoint, _ type: NSEvent.EventType, _ flags: NSEvent.ModifierFlags = [], in window: NSWindow) throws -> NSEvent {
        try #require(NSEvent.mouseEvent(with: type, location: point, modifierFlags: flags, timestamp: ProcessInfo.processInfo.systemUptime,
                                        windowNumber: window.windowNumber, context: nil, eventNumber: 0, clickCount: 1, pressure: 1))
    }

    private static func hit(_ press: NSEvent, _ tiles: [TileMenuView], in window: NSWindow) throws -> NSView? {
        for tile in tiles { tile.currentEvent = { press } }
        return try #require(window.contentView?.superview).hitTest(press.locationInWindow)
    }
}
#endif
