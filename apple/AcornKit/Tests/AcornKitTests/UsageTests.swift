import Testing
import Foundation
@testable import AcornKit
import AcornFixtures

@Suite("Usage report and plan limits")
struct UsageDecodingTests {
    func decode<T: Decodable>(_ t: T.Type, _ json: String) throws -> T { try AcornJSON.decoder.decode(T.self, from: Data(json.utf8)) }

    @Test func fixturesDecode() throws {
        for range in UsageRange.allCases {
            let r = try AcornJSON.decoder.decode(UsageReport.self, from: Fixtures.data("usage-\(range.rawValue)"))
            #expect(r.range == range.rawValue)
            #expect(r.timeZone == "Europe/Berlin")
            #expect(!r.days.isEmpty && !r.byBot.isEmpty && !r.byModel.isEmpty && !r.byProvider.isEmpty)
            #expect(r.totals.totalTokens == r.days.reduce(0) { $0 + $1.totals.totalTokens })
            #expect(r.days.allSatisfy { $0.day(in: r.zone) != nil })
        }
        let limits = try AcornJSON.decoder.decode(UsageLimitsPayload.self, from: Fixtures.data("usage-limits")).providers
        #expect(limits.map(\.id) == ["claude-acp", "codex-acp", "antigravity-acp", "gemini-cli", "openrouter", "anthropic"])
        #expect(limits[0].plan == "Max 20×" && limits[0].windows.count == 3 && limits[0].windows[0].kind == .session)
        #expect(limits[0].windows[0].resetsAt != nil)
        #expect(limits[2].windows.map(\.label) == ["Gemini session", "Gemini week", "Claude and GPT session", "Claude and GPT week"])
        #expect(limits[2].plan == nil && limits[2].windows[2].usedPercent == 0 && limits[2].windows[2].resetsAt == nil)
        #expect(limits[3].status == .notReported && limits[3].hint != nil)
        #expect(limits[4].kind == .api && limits[4].balances.first?.usedFraction.map { abs($0 - 0.4552) < 0.001 } == true)
        #expect(limits[5].monthSpendUsd == 6.48)
    }

    @Test func daysAreFlatTotals() throws {
        let r = try decode(UsageReport.self, #"{"range":"7d","timeZone":"Europe/Berlin","totals":{"inputTokens":10,"outputTokens":5,"totalTokens":15,"turns":1},"days":[{"date":"2026-12-18","inputTokens":10,"outputTokens":5,"totalTokens":15,"turns":1,"costUsd":0.5,"costEstimated":true}],"byBot":[{"id":"bot_a","name":"A","kind":"api","provider":"openai","totalTokens":15,"costUsd":0.5}]}"#)
        #expect(r.days[0].totals.costUsd == 0.5 && r.days[0].totals.costEstimated)
        #expect(r.byBot[0].kind == .api && r.byBot[0].totals.totalTokens == 15)
        #expect(r.byModel.isEmpty && r.pricesAsOf == nil)
        var cal = Calendar(identifier: .gregorian)
        cal.timeZone = r.zone
        let day = try #require(r.days[0].day(in: r.zone))
        #expect(cal.component(.day, from: day) == 18 && cal.component(.hour, from: day) == 12)
    }

    @Test func callsHaveSecondsAndCharacters() throws {
        let r = try decode(UsageReport.self, #"{"range":"7d","byProvider":[{"id":"voice-calls","name":"Voice calls","kind":"api","audioSeconds":754.5,"characters":3400,"costUsd":0.2,"costEstimated":true}],"voicePricesAsOf":"2026-12-24"}"#)
        #expect(r.byProvider[0].totals.audioSeconds == 754.5 && r.byProvider[0].totals.characters == 3400 && r.voicePricesAsOf == "2026-12-24")
        #expect(r.totals.characters == 0)
    }

    @Test func toleratesOddAndMissingFields() throws {
        let p = try decode(UsageLimitsPayload.self, #"{"providers":[{"id":"x","name":"X","status":"rate_limited","kind":"grpc","windows":[{"id":"w","label":"Week","usedPercent":40,"kind":"daily","resetsAt":null},{"bad":true}],"balances":null},{"nope":1}]}"#)
        #expect(p.providers.count == 1)
        let x = p.providers[0]
        #expect(x.name == "X" && x.status == .unknown && x.kind == .unknown)
        #expect(x.windows.map(\.id) == ["w"])
        #expect(x.windows[0].usedPercent == 40 && x.windows[0].kind == .other && x.windows[0].resetsAt == nil)
        #expect(x.balances.isEmpty)
        let empty = try decode(UsageReport.self, "{}")
        #expect(empty.totals.turns == 0 && empty.days.isEmpty)
    }

    @Test func limitsEvent() throws {
        let env = try decode(EventEnvelope.self, #"{"type":"usage.limits","seq":3,"data":{"providers":[{"id":"claude-acp","name":"Claude Agent","kind":"acp","status":"ok","windows":[{"id":"seven_day","label":"Week","kind":"weekly","usedPercent":41.8}]}]}}"#)
        guard case .usageLimits(let p) = env.event else { Issue.record("wrong event \(env.event)"); return }
        #expect(p.providers.first?.windows.first?.usedPercent == 41.8)
    }

    @Test func balanceFraction() {
        #expect(LimitBalance(remaining: 5, limit: 20, label: "k").usedFraction == 0.75)
        #expect(LimitBalance(limit: 10, used: 2, label: "k").usedFraction == 0.2)
        #expect(LimitBalance(remaining: 5, label: "k").usedFraction == nil)
    }
}
