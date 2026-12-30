#if os(macOS)
import AppKit
import SwiftUI
import Testing
@testable import AcornUI

@MainActor @Suite struct SidebarSlideTests {
    private func lines(room: CGFloat, sidebar: CGFloat, most: CGFloat = 760) -> CGFloat {
        var memory = SteadyLines.Memory()
        return SteadyLines.lines(room: room, most: most, sidebar: sidebar, open: 268, memory: &memory)
    }

    @Test func theLinesOfAMessageKeepOneWidthForTheWholeSlide() {
        for sidebar in stride(from: CGFloat(2), to: 267, by: 5) { #expect(lines(room: 852 - sidebar, sidebar: sidebar) == 584) }
    }

    @Test func theLastStepOfASlideHasTheWidthOfTheRestAfterIt() {
        #expect(lines(room: 852, sidebar: 0) == 760)
        #expect(lines(room: 584, sidebar: 268) == 584)
    }

    @Test func aChatAtItsWidestStaysAtItsWidest() {
        for sidebar in [CGFloat(0), 30, 240, 268] { #expect(lines(room: 1192 - sidebar, sidebar: sidebar) == 760) }
    }

    @Test func aRoomOneStepBehindTheSidebarDoesNotWrapTheLinesAgain() {
        var memory = SteadyLines.Memory()
        for (room, sidebar) in [(CGFloat(586), CGFloat(266)), (586, 240), (612, 180), (760, 40)] {
            #expect(SteadyLines.lines(room: room, most: 760, sidebar: sidebar, open: 268, memory: &memory) == 584)
        }
        #expect(SteadyLines.lines(room: 852, most: 760, sidebar: 0, open: 268, memory: &memory) == 760)
    }

    @Test func aRoomThatLagsBehindTheSidebarNeverCollapsesTheText() {
        for room in [CGFloat(300), 584, 852, 1192] {
            for sidebar in stride(from: CGFloat(0), through: 268, by: 4) { #expect(lines(room: room, sidebar: sidebar) >= min(760, room / 2)) }
        }
    }

    @Test func whileTheSidebarSlidesTheRowFollowsTheRoomAndItsTextKeepsItsLines() async {
        let widths = SidebarWidths()
        for (sidebar, row, text) in [(CGFloat(268), CGFloat(584), CGFloat(584)), (200, 652, 584), (100, 752, 584), (4, 760, 584), (0, 760, 760)] {
            widths.set(sidebar: sidebar)
            let seen = Seen()
            let view = SteadyLines(most: 760, open: 268, widths: widths) {
                Color.clear.frame(maxWidth: .infinity).frame(height: 20).onGeometryChange(for: CGFloat.self) { $0.size.width } action: { seen.text = $0 }
            }
            .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { seen.row = $0 }
            .frame(maxWidth: .infinity)
            let host = NSHostingView(rootView: view)
            host.frame = CGRect(x: 0, y: 0, width: 852 - sidebar, height: 40)
            host.layoutSubtreeIfNeeded()
            await until { seen.row > 0 && seen.text > 0 }
            #expect(seen.row == row, "sidebar \(sidebar)")
            #expect(seen.text == text, "sidebar \(sidebar)")
        }
    }

    @Test func theOpenWidthIsTheOneTheSidebarRestsAt() async {
        let slide = SidebarSlide()
        slide.sidebarMoved(to: 268, byHand: false)
        await until { slide.open == 268 }
        for width in [CGFloat(237), 120, 0] { slide.sidebarMoved(to: width, byHand: false) }
        try? await Task.sleep(for: SidebarSlide.stillAfter * 2)
        #expect(slide.open == 268)
        #expect(slide.widths.sidebar == 0)
    }

    @Test func aDraggedDividerSetsTheOpenWidthAtOnce() async {
        let slide = SidebarSlide()
        slide.sidebarMoved(to: 240, byHand: true)
        await until { slide.open == 240 }
    }

    private final class Seen {
        var row: CGFloat = 0
        var text: CGFloat = 0
    }

    private func until(_ done: () -> Bool) async {
        for _ in 0..<1000 {
            if done() { return }
            try? await Task.sleep(for: .milliseconds(10))
        }
        Issue.record("looked 1000 times in vain")
    }
}
#endif
