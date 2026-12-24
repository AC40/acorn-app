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

    @Test func smallShares() {
        #expect(DataChartView.share(1, of: 12_000_000).hasPrefix("<"))
        #expect(!DataChartView.share(0, of: 10).hasPrefix("<") && DataChartView.share(1, of: 0).isEmpty)
    }

    @Test func farMeetingsHaveADate() {
        let now = Date(timeIntervalSince1970: 1_798_106_400) // Dec 24, 2026
        let soon = UpcomingTime.words(now.addingTimeInterval(3 * 86400), now: now)
        let far = UpcomingTime.words(now.addingTimeInterval(20 * 86400), now: now)
        #expect(!soon.contains("Dec") && far.contains("13") && far.contains("2027"))
    }
}
