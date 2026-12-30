#if os(macOS)
import Foundation
import Testing
@testable import AcornUI

@MainActor @Suite struct SidebarSlideTests {
    private typealias Seen = ThreadRoom.Seen

    @Test func anOpeningSidebarNarrowsTheChatOnceAtTheStart() {
        let held = ThreadRoom.held(most: 760, atRest: Seen(room: 852, sidebar: 0), latest: Seen(room: 822, sidebar: 30), open: 268)
        #expect(held == 584)
    }

    @Test func aClosingSidebarKeepsTheChatAsItWasUntilTheEnd() {
        let held = ThreadRoom.held(most: 760, atRest: Seen(room: 584, sidebar: 268), latest: Seen(room: 615, sidebar: 237), open: 268)
        #expect(held == 584)
    }

    @Test func aChatAtItsWidestStaysAtItsWidest() {
        let held = ThreadRoom.held(most: 760, atRest: Seen(room: 1192, sidebar: 0), latest: Seen(room: 1162, sidebar: 30), open: 268)
        #expect(held == 760)
    }

    @Test func aViewBesideTheSlideKeepsItsWidth() {
        let held = ThreadRoom.held(most: 760, atRest: Seen(room: 300, sidebar: 268), latest: Seen(room: 300, sidebar: 237), open: 268)
        #expect(held == 300)
    }

    @Test func withoutAMoveThereIsNothingToHold() {
        #expect(ThreadRoom.held(most: 760, atRest: Seen(room: 584, sidebar: 268), latest: Seen(room: 584, sidebar: 268), open: 268) == nil)
    }

    @Test func theSlideRunsFromTheFirstStepBetweenTheEndsToAnEnd() async throws {
        let slide = SidebarSlide()
        try await settle(slide, at: 268)
        slide.sidebarMoved(to: 237, byHand: false)
        #expect(!slide.widths.sidebarIsAtRest)
        try await until { slide.isMoving }
        #expect(slide.number == 1)
        slide.sidebarMoved(to: 120, byHand: false)
        slide.sidebarMoved(to: 0, byHand: false)
        try await until { !slide.isMoving }
        try await until { slide.widths.sidebarIsAtRest }
        #expect(slide.widths.open == 268)
        #expect(slide.number == 1)
    }

    @Test func aDraggedDividerIsNoSlide() async throws {
        let slide = SidebarSlide()
        try await settle(slide, at: 268)
        slide.sidebarMoved(to: 250, byHand: true)
        slide.sidebarMoved(to: 240, byHand: true)
        #expect(slide.widths.open == 240)
        #expect(slide.widths.sidebarIsAtRest)
        try await Task.sleep(for: .milliseconds(50))
        #expect(!slide.isMoving)
        #expect(slide.number == 0)
    }

    @Test func aSidebarThatStopsBetweenTheEndsEndsTheSlide() async throws {
        let slide = SidebarSlide()
        try await settle(slide, at: 268)
        slide.sidebarMoved(to: 230, byHand: false)
        try await until { slide.widths.sidebarIsAtRest }
        try await until { !slide.isMoving }
        #expect(slide.widths.open == 230)
    }

    @Test func theChatHoldsOneWidthForTheWholeSlide() async throws {
        let slide = SidebarSlide(), room = ThreadRoom()
        try await settle(slide, at: 268)
        room.saw(Seen(room: 584, sidebar: 268), sidebarAtRest: slide.widths.sidebarIsAtRest)
        #expect(room.width(most: 760, slide: slide) == 760)
        slide.sidebarMoved(to: 237, byHand: false)
        room.saw(Seen(room: 615, sidebar: 237), sidebarAtRest: slide.widths.sidebarIsAtRest)
        try await until { slide.isMoving }
        #expect(room.width(most: 760, slide: slide) == 584)
        slide.sidebarMoved(to: 100, byHand: false)
        room.saw(Seen(room: 752, sidebar: 100), sidebarAtRest: slide.widths.sidebarIsAtRest)
        #expect(room.width(most: 760, slide: slide) == 584)
        slide.sidebarMoved(to: 0, byHand: false)
        try await until { !slide.isMoving }
        #expect(room.width(most: 760, slide: slide) == 760)
    }

    @Test func theFullWidthStepBeforeAnOpeningIsNoRest() async throws {
        let slide = SidebarSlide(), room = ThreadRoom()
        try await settle(slide, at: 268)
        try await settle(slide, at: 0)
        room.saw(Seen(room: 852, sidebar: 0), sidebarAtRest: slide.widths.sidebarIsAtRest)
        slide.sidebarMoved(to: 268, byHand: false)
        room.saw(Seen(room: 852, sidebar: 268), sidebarAtRest: slide.widths.sidebarIsAtRest)
        slide.sidebarMoved(to: 0, byHand: false)
        slide.sidebarMoved(to: 16, byHand: false)
        room.saw(Seen(room: 836, sidebar: 16), sidebarAtRest: slide.widths.sidebarIsAtRest)
        try await until { slide.isMoving }
        #expect(room.width(most: 760, slide: slide) == 584)
    }

    private func settle(_ slide: SidebarSlide, at width: CGFloat) async throws {
        slide.sidebarMoved(to: width, byHand: false)
        try await until { slide.widths.sidebarIsAtRest && !slide.isMoving }
    }

    private func until(_ done: () -> Bool) async throws {
        let end = ContinuousClock.now + .seconds(20)
        while !done() {
            guard ContinuousClock.now < end else {
                Issue.record("waited 20 s in vain")
                return
            }
            try await Task.sleep(for: .milliseconds(10))
        }
    }
}
#endif
