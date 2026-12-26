import CoreGraphics
import Foundation
import Testing
@testable import AcornKit
@testable import AcornUI

/// The rows of a thread that are built, and the space of the others.
@MainActor
struct RowRoomTests {
    private func rows(_ range: Range<Int>) -> [ThreadRow] { range.map { .day(Date(timeIntervalSince1970: Double($0) * 86_400)) } }

    /// Builds what `fit` asks for until it is content, as the thread does.
    @discardableResult
    private func settle(_ room: RowRoom, top: CGFloat, screen: CGFloat = 800, height: (Int) -> CGFloat = { _ in 86 }) -> Int {
        var rounds = 0
        while rounds < 200, let new = room.fit(top: top, bottom: top + screen) {
            room.span = room.span(new)
            for i in new { room.note(room.ids[i], height(i)) }
            rounds += 1
        }
        return rounds
    }

    @Test func startsAtTheEndOrBeforeNewMessages() {
        let room = RowRoom()
        room.use(rows(0..<100), thread: "t")
        #expect(room.range() == 91..<100)
        room.use(rows(0..<3), thread: "t")
        #expect(room.range() == 0..<3)
        room.use(rows(0..<80) + [.newMessages] + rows(80..<100), thread: "t")
        #expect(room.range() == 75..<101)
        room.use([], thread: "t")
        #expect(room.range().isEmpty && room.fit(top: 0, bottom: 800) == nil)
    }

    /// Long messages fill the screen: the others are not built for the first frame.
    @Test func opensWithWhatFillsTheScreen() {
        let author = Author(type: .bot, id: "b", name: "B")
        let long = (0..<60).map { i in
            ThreadRow.item(Item(id: "i\(i)", threadId: "t", seq: i, turnId: nil, kind: .assistantMessage, author: author, createdAt: Date(), status: .done,
                                text: String(repeating: "word ", count: 400), data: [:]), showsAvatar: false)
        }
        #expect(RowRoom.firstBuilt(long, screen: 800) == 56)
        #expect(RowRoom.firstBuilt(long, screen: 300) == 57)
        #expect(RowRoom.firstBuilt(Array(long.prefix(2)), screen: 800) == 0)
        #expect(RowRoom.firstBuilt(long + rows(0..<30), screen: 800) == 81)
    }

    /// The fault this replaces: a short row beside a very tall one changed the
    /// guess for all others, and the same rows were built and dropped without end.
    @Test func veryTallRowsComeToRest() {
        let tall: (Int) -> CGFloat = { $0 == 93 ? 9400 : $0 % 7 == 0 ? 1000 : 22 }
        for top in stride(from: CGFloat(0), through: 12_000, by: 137) {
            let room = RowRoom()
            room.use(rows(0..<100), thread: "t")
            for i in room.range() { room.note(room.ids[i], tall(i)) }
            #expect(settle(room, top: top, height: tall) < 100)
            #expect(room.fit(top: top, bottom: top + 800) == nil)
        }
    }

    @Test func oneRowAtATimeWhileEnoughIsReady() {
        let room = RowRoom()
        room.use(rows(0..<200), thread: "t")
        // 100 points each with the gap; rows 91 to 199 are built.
        room.span = room.span(91..<200)
        for i in 0..<200 { room.note(room.ids[i], 86) }
        #expect(room.fit(top: 9_700, bottom: 10_500)?.lowerBound == 90)
        // Hardly anything is left: what is needed now, the others follow.
        #expect(room.fit(top: 9_300, bottom: 10_100)?.lowerBound == 89)
        // Far rows below are let go.
        #expect((room.fit(top: 9_700, bottom: 10_500)?.upperBound ?? 200) < 200)
    }

    @Test func aPlaceFarAwayIsBuiltAnew() {
        let room = RowRoom()
        room.use(rows(0..<500), thread: "t")
        for i in 0..<500 { room.note(room.ids[i], 86) }
        room.span = room.span(490..<500)
        let new = room.fit(top: 10_000, bottom: 10_800)
        #expect(new == 88..<121)
        #expect(room.space(0..<88) == CGFloat(8786))
    }

    /// Rows above the screen get their real height, and an older page comes
    /// in: the scroll view moves by exactly that much.
    @Test func whatIsOnScreenStaysInPlace() {
        let room = RowRoom()
        var moved: CGFloat = 0
        room.shift = { moved += $0 }
        room.use(rows(100..<200), thread: "t")
        for i in 50..<100 { room.note(room.ids[i], 86) }
        _ = room.space(0..<50)
        room.look(top: 6_020) // row 60
        #expect(moved == 0)
        room.note(room.ids[49], 186)
        #expect(moved == 100)
        room.note(room.ids[70], 500) // below: nothing to correct
        #expect(moved == 100)
        room.header = 40
        #expect(moved == 140)
        room.use(rows(90..<200), thread: "t")
        room.hold()
        #expect(moved > 140 + 10 * 24)
        // At the end of the thread the scroll view holds its place itself.
        let before = moved
        room.shift = nil
        room.note(room.ids[0], 999)
        #expect(moved == before)
    }

    /// A row nobody has seen keeps its number until it is built.
    @Test func estimatesDoNotSwing() {
        let room = RowRoom()
        room.use(rows(0..<100), thread: "t")
        room.note(room.ids[99], 30)
        let space = room.space(0..<90)
        room.note(room.ids[98], 9_000)
        #expect(room.space(0..<90) == space)
    }

    /// An older page while the reader is at the end: nothing far away is built.
    @Test func anOlderPageBuildsNothingAtTheEnd() {
        let room = RowRoom()
        room.use(rows(100..<150), thread: "t")
        for i in 0..<50 { room.note(room.ids[i], 86) }
        room.screen = (4_200 + RowRoom.spacing, 800)
        for _ in 0..<50 { room.build() }
        let built = room.range().map { room.ids[$0] }
        room.use(rows(50..<150), thread: "t")
        room.build()
        #expect(room.range().map { room.ids[$0] } == built)
    }

    /// The oldest row is a group of tool calls, and the older page has more of them.
    @Test func aRowThatJoinsAnotherIsReplaced() {
        let room = RowRoom()
        var moved: CGFloat = 0
        room.shift = { moved += $0 }
        room.use(rows(50..<70), thread: "t")
        for i in 0..<20 { room.note(room.ids[i], 86) }
        room.span = room.span(0..<10)
        room.look(top: 0)
        room.use(rows(20..<50) + rows(51..<70), thread: "t")
        #expect(room.range() == 30..<39)
        room.hold()
        #expect(moved > 0)
        // And once more, before anything was built.
        room.use(rows(0..<50) + rows(52..<70), thread: "t")
        #expect(room.range() == 50..<58)
    }

    @Test func theSpanFollowsRowsThatComeIn() {
        let room = RowRoom()
        room.use(rows(50..<100), thread: "t")
        room.span = room.span(30..<50)
        room.use(rows(20..<101), thread: "t")
        #expect(room.range() == 60..<81) // up to the end, with the new row
        room.span = room.span(10..<20)
        room.use(rows(0..<101), thread: "t")
        #expect(room.range() == 30..<40)
        room.use(rows(0..<101), thread: "other")
        #expect(room.range() == 92..<101)
    }

    /// A scroll view as high as the rows are, for places to go to.
    private final class View {
        var offset: CGFloat = 0, end: CGFloat = 100_000
    }

    private func room(_ count: Int, _ view: View, header: CGFloat = 0) -> RowRoom {
        let room = RowRoom()
        room.use(rows(0..<count), thread: "t")
        room.header = header
        room.screen = (view.offset, 800)
        room.shift = { view.offset += $0 }
        room.port = .init(offset: { view.offset }, range: { 0...view.end }, move: { view.offset += $0 })
        return room
    }

    /// A jump with guessed heights: the row stays in its place while all of
    /// them, above and in it, become known.
    @Test func aJumpEndsAtItsRow() {
        let view = View(), room = room(100, view)
        room.span = room.span(86..<100)
        for i in 86..<100 { room.note(room.ids[i], 86) }
        view.offset = 9_000
        room.screen.top = 9_000
        room.span = room.span(26..<55)
        room.go(to: room.ids[40], .start(0.1))
        for i in (26..<55).reversed() { room.note(room.ids[i], CGFloat(20 + i * 13 % 400)) }
        #expect(room.isReady)
        let y = room.space(0..<40) + 2 * RowRoom.spacing
        #expect(abs(view.offset - (y - 80)) < 1)
        // A diagram above it is drawn later.
        room.note(room.ids[30], 1_000)
        #expect(abs(view.offset - (room.space(0..<40) + 2 * RowRoom.spacing - 80)) < 1)
        // ⌘+ now: the row at the top is kept, not the one jumped to.
        #expect(room.spot?.row != room.ids[40] && room.spot != nil)
        // The late end of a movement of our own does not count.
        let there = view.offset
        view.offset = 100
        room.screen.top = 100
        room.reported()
        #expect(room.isAiming && view.offset == there)
        // The reader scrolls: from then on that is the place that is held.
        view.offset += 300
        room.screen.top = view.offset
        room.reported(at: .now + 2)
        #expect(!room.isAiming)
        room.build()
        let before = view.offset
        room.note(room.ids[30], 1_100)
        #expect(view.offset == before + 100)
    }

    @Test func aJumpToTheLastRowsEndsAtTheEnd() {
        let view = View(), room = room(20, view)
        view.end = 1_200
        room.span = room.span(0..<20)
        for i in 0..<20 { room.note(room.ids[i], 86) }
        room.go(to: room.ids[19], .start(0.1))
        #expect(view.offset == 1_200 && room.isAtEnd)
        room.go(to: room.ids[2], .start(0.1))
        #expect(!room.isAtEnd)
    }

    /// The point of a match in a tall message, not its start or its middle.
    @Test func whereARowStands() {
        let middle = RowRoom.Spot.middle(under: 50)
        #expect(middle.top(y: 1_000, height: 150, screen: 800) == 650) // 300 above and below, and the bar
        #expect(middle.top(y: 1_000, height: 4_000, screen: 800) == 938)
        let hit = RowRoom.Spot.middle(under: 50, point: { 3_000 })
        #expect(abs(hit.top(y: 1_000, height: 4_000, screen: 800) - 3_687.5) < 0.01)
        let early = RowRoom.Spot.middle(under: 50, point: { 10 })
        #expect(early.top(y: 1_000, height: 4_000, screen: 800) == 938)
        #expect(RowRoom.Spot.part(0.5).top(y: 1_000, height: 4_000, screen: 800) == 3_000)
    }

    /// Rows that are lower than guessed: more are built without a scroll.
    @Test func lowRowsDoNotLeaveTheScreenEmpty() async throws {
        let view = View(), room = room(200, view)
        for i in 191..<200 { room.note(room.ids[i], 900) }
        room.shift = nil
        view.offset = room.space(0..<200) - 800
        room.screen.top = view.offset
        room.build()
        for _ in 0..<200 {
            for i in room.range() { room.note(room.ids[i], 20) }
            view.offset = room.space(0..<200) - 800
            room.screen.top = view.offset
            try await Task.sleep(for: .milliseconds(5))
        }
        #expect(room.range().count * 34 > 1_500)
    }

    /// "Show less": the message is in view again.
    @Test func aFoldedMessageStaysInView() {
        let view = View(), room = room(30, view)
        room.span = room.span(0..<30)
        for i in 0..<30 { room.note(room.ids[i], i == 10 ? 5_000 : 86) }
        view.offset = 5_500
        room.screen.top = 5_500
        room.build()
        #expect(room.startsAbove(room.ids[10]) && !room.startsAbove(room.ids[11]))
        room.go(to: room.ids[10], .start(0.06))
        room.note(room.ids[10], 400)
        #expect(abs(view.offset - (1_000 + RowRoom.spacing - 48)) < 1)
    }

    /// The details panel opens: every line breaks anew at each step, and at
    /// the end SwiftUI puts the old offset back.
    @Test func aNewWidthKeepsTheTopRow() throws {
        let view = View(), room = room(30, view)
        room.span = room.span(0..<30)
        room.width = 900
        for i in 0..<30 { room.note(room.ids[i], i == 10 ? 2_000 : 86) }
        view.offset = 2_000 // in the middle of the tall message
        room.screen.top = 2_000
        room.build()
        let before = try #require(room.spot)
        #expect(before.row == room.ids[10] && before.into > 0.4 && before.into < 0.6)
        for step in 1...3 {
            room.width = 900 - CGFloat(step) * 50
            for i in 0..<30 { room.note(room.ids[i], CGFloat(i == 10 ? 2_000 + step * 200 : 86 + step * 20)) }
        }
        let there = view.offset
        #expect(there > 2_500)
        view.offset = 2_000
        room.screen.top = 2_000
        room.build()
        #expect(abs(view.offset - there) < 1)
        let after = try #require(room.spot)
        #expect(after.row == before.row && abs(after.into - before.into) < 0.01)
    }
}
