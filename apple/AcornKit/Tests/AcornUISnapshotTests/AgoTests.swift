import Foundation
import Testing
@testable import AcornUI

@Suite("How long ago")
struct AgoTests {
    @Test func minutesHoursYesterdayThenTheDate() throws {
        let now = try #require(Calendar.current.date(from: DateComponents(year: 2026, month: 12, day: 18, hour: 12)))
        func ago(_ seconds: TimeInterval) -> String { now.addingTimeInterval(-seconds).ago(now: now) }
        #expect(ago(59) == "just now")
        #expect(ago(60) == "1 min ago")
        #expect(ago(3599) == "59 min ago")
        #expect(ago(2 * 3600) == "2 h ago")
        #expect(ago(26 * 3600) == "yesterday")
        #expect(ago(8 * 86400).contains("10") && !ago(8 * 86400).contains("2026"))
        #expect(ago(400 * 86400).contains("2025"))
    }
}
