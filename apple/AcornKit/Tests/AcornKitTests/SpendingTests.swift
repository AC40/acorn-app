import Foundation
import Testing
@testable import AcornKit

struct SpendingTests {
    @Test func reads() throws {
        let s = try AcornJSON.decoder.decode(Spending.self, from: Data(#"""
        {"limitUsd":null,"spentUsd":12.5,"resetsAt":"2027-01-01T00:00:00Z","bots":[{"botId":"a","limitUsd":10,"spentUsd":12.5,"usesFallback":true},{"botId":"b","limitUsd":null,"spentUsd":0.1}]}
        """#.utf8))
        #expect(s.limitUsd == nil && s.spentUsd == 12.5 && s.resetsAt != nil)
        #expect(s.bot("a")?.usesFallback == true && s.bot("b")?.usesFallback == false)
        #expect(s.stops("a") && !s.stops("b") && !s.stops("c"))
        #expect(Spending(limitUsd: 12, spentUsd: 12).stops("c"))
    }

    @Test func removingALimitIsSaid() throws {
        func json(_ p: SpendingLimitPatch) throws -> String { String(decoding: try AcornJSON.encoder.encode(p), as: UTF8.self) }
        #expect(try json(.init(limitUsd: nil)) == #"{"limitUsd":null}"#)
        #expect(try json(.init(botId: "a", limitUsd: 5)).contains(#""botId":"a""#))
    }

    @Test(arguments: [("25", 25), ("$1,200", 1200), ("1.200", 1200), ("12,50", 12.5), ("0.5", 0.5), ("1,234.56", 1234.56), (" 40 ", 40)] as [(String, Double)])
    func amounts(_ text: String, _ want: Double) {
        #expect(Spending.amount(text) == want)
    }

    @Test(arguments: ["", "abc", "0", "-5", "$", "2000000", "5 €"])
    func noAmounts(_ text: String) {
        #expect(Spending.amount(text) == nil)
    }

    @Test func aStoppedTurnSaysWhichLimit() throws {
        let r = try AcornJSON.decoder.decode(Recovery.self, from: Data(#"""
        {"cause":"spending","state":"open","canRetry":true,"brain":{"kind":"api","provider":"p","model":"m"},"source":{"kind":"provider","id":"p","name":"P"},"turns":["t"],"ran":0,
        "spending":{"limitUsd":10,"spentUsd":10.4,"forAll":true,"resetsAt":"2027-01-01T00:00:00Z","fallback":{"kind":"acp","agentId":"claude-acp"}}}
        """#.utf8))
        #expect(r.cause == .spending && r.spending?.forAll == true && r.spending?.fallback?.agentId == "claude-acp")
    }
}
