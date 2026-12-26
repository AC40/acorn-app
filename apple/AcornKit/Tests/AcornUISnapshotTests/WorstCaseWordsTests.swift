import Testing
import Foundation
import AcornKit
@testable import AcornUI

@MainActor @Suite("Numbers and dates of the worst realistic data")
struct WorstCaseWordsTests {
    @Test func tokens() {
        #expect(1.tokens == "1 token" && 0.tokens == "0 tokens" && 1200.tokens == "1.2k tokens")
        #expect(999_960.compact == "1M" && 12_707_700_000.compact == "12.7B" && 21_500_000.compact == "21.5M")
    }

    @Test func money() {
        #expect(UsageText.money(-42.5) == "−$42.50" && UsageText.money(0) == "$0" && UsageText.money(0.001) == "<$0.01")
        #expect(UsageText.balance(1_284_000, currency: "JPY") == "1,284,000 JPY")
    }

    @Test func limitsSayWhatIsLeft() {
        #expect(UsageText.left(ofUsed: 42) == "58%" && UsageText.left(ofUsed: 0) == "100%")
        #expect(UsageText.left(ofUsed: 99.6) == "<1%" && UsageText.left(ofUsed: 100) == "0%" && UsageText.left(ofUsed: 104) == "0%")
        #expect(SpendingText.month(3.2, limit: 25, resetsAt: nil) == "$21.80 left of $25")
        #expect(SpendingText.month(26, limit: 25, resetsAt: nil).contains("spent") && SpendingText.month(3.2, limit: nil, resetsAt: .now) == "$3.20 spent this month")
    }

    @Test func smallShares() {
        #expect(PieChart.share(1, of: 12_000_000).hasPrefix("<"))
        #expect(!PieChart.share(0, of: 10).hasPrefix("<") && PieChart.share(1, of: 0).isEmpty)
    }

    @Test func farMeetingsHaveADate() {
        let now = Date(timeIntervalSince1970: 1_798_106_400) // Dec 24, 2026
        let soon = UpcomingTime.words(now.addingTimeInterval(3 * 86400), now: now)
        let far = UpcomingTime.words(now.addingTimeInterval(20 * 86400), now: now)
        #expect(!soon.contains("Dec") && far.contains("13") && far.contains("2027"))
    }
}
