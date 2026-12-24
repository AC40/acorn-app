import Foundation
import Testing
@testable import AcornUI
import AcornKit

@Suite("Turn states")
struct TurnStatesTests {
    private let calendar: Calendar = {
        var c = Calendar(identifier: .gregorian)
        c.timeZone = .current
        return c
    }()

    @Test func theTimeLeftIsShort() {
        let now = Date(timeIntervalSince1970: 1_800_000_000)
        func left(_ minutes: Double) -> String { LimitTime.left(until: now.addingTimeInterval(minutes * 60), now: now) }
        #expect(left(-5) == "in 1 min")
        #expect(left(0.2) == "in 1 min")
        #expect(left(59) == "in 59 min")
        #expect(left(60) == "in 1 h")
        #expect(left(125) == "in 2 h 5 min")
        #expect(left(24 * 60) == "in 1 day")
        #expect(left(3 * 24 * 60) == "in 3 days")
    }

    @Test func theDayIsNamedOnlyWhenItIsNotToday() throws {
        let now = try #require(calendar.date(from: DateComponents(year: 2026, month: 12, day: 22, hour: 12)))
        func at(_ hours: Double) -> String { LimitTime.at(now.addingTimeInterval(hours * 3600), now: now, calendar: calendar) }
        #expect(at(2).hasPrefix("at "))
        #expect(at(24).hasPrefix("tomorrow at "))
        #expect(at(72).hasPrefix("on "))
    }

    @MainActor @Test func aFreshSessionTakenBackLeavesNoDivider() {
        func divider(_ status: ItemStatus) -> Item {
            let now = Date(timeIntervalSince1970: 1_800_000_000)
            return Item(id: "f", threadId: "t", seq: 1, kind: .system, author: Author(type: .system), createdAt: now, updatedAt: now, status: status, text: "Fresh session")
        }
        #expect(ThreadLayout.rows(for: [divider(.done)]).count == 1)
        #expect(ThreadLayout.rows(for: [divider(.cancelled)]).isEmpty)
    }
}
