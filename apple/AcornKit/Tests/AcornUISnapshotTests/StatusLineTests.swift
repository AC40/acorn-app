import Foundation
import Testing
@testable import AcornUI

@MainActor
@Suite(.timeLimit(.minutes(1)))
struct StatusLineTests {
    private let line = StatusLine()

    private func want(_ wanted: Bool, atOnce: Bool = false, answerStarts: Bool = false) {
        line.want(wanted, atOnce: atOnce, answerStarts: answerStarts)
    }

    @Test func aShortWaitShowsNothing() async throws {
        want(true)
        #expect(line.phase == .gone)
        want(false)
        try await Task.sleep(for: StatusLine.wait + .milliseconds(150))
        #expect(line.phase == .gone)
    }

    @Test func itComesAfterAWhileAndLeavesItsRoom() async throws {
        let start = ContinuousClock.now
        want(true)
        try await until("the line") { line.phase == .shown }
        #expect(start.duration(to: .now) >= StatusLine.wait)
        want(false)
        try await until("the room") { line.phase == .emptyRoom }
        #expect(start.duration(to: .now) >= StatusLine.wait + StatusLine.shortestStay)
        try await until("its end") { line.phase == .gone }
        #expect(start.duration(to: .now) >= StatusLine.wait + StatusLine.shortestStay + StatusLine.roomStays)
    }

    @Test func anAnswerTakesItsPlace() {
        want(true, atOnce: true)
        #expect(line.phase == .shown)
        want(false, answerStarts: true)
        #expect(line.phase == .gone)
    }

    @Test func aNewRowTakesTheRoom() async throws {
        want(true, atOnce: true)
        want(false)
        try await until("the room") { line.phase == .emptyRoom }
        line.rowCameIn()
        #expect(line.phase == .gone)
    }
}
