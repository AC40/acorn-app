import Foundation
import Testing
@testable import AcornKit
import AcornFixtures

private let state = """
{"kind":"brand-new","can":["memory","processes","disk","energy"],"machine":{"memory":17179869184,"processors":8,"disk":500000000000},
 "defaults":{"memory":10307921510,"processes":4096,"cpu":0,"disk":125000000000,"diskStop":false},"all":{},"usage":{"b1":{"memory":5,"processes":2,"disk":-1}}}
"""

@Suite("Limits of bots")
@MainActor
struct BotLimitsTests {
    @Test func theNearestValueCounts() {
        let own = BotLimits(memory: 0), all = BotLimits(memory: 5, processes: 9), acorn = BotLimits(memory: 1, processes: 2, cpu: 3, diskStop: false)
        #expect(own.over(all).over(acorn) == BotLimits(memory: 0, processes: 9, cpu: 3, diskStop: false))
        #expect(!own.isEmpty && BotLimits().isEmpty)
    }

    @Test func theServerAnswersAndRefuses() async throws {
        let server = ScriptedServer()
        server.on("GET /api/bot-limits", 200, state)
        server.on("PUT /api/bot-limits", 200, state.replacingOccurrences(of: #""all":{}"#, with: #""all":{"memory":0}"#))
        server.on("PUT /api/bot-limits", 400, #"{"error":{"code":"invalid_input","message":"Too little."}}"#)
        let store = AcornStore(account: Fixtures.account, transport: server)
        try await store.loadBotLimits()
        let s = try #require(store.botLimits)
        #expect(s.kind == .unknown && s.can.contains(.disk) && !s.can.contains(.cpu)) // of a newer server
        #expect(s.forAll.processes == 4096 && s.usage["b1"]?.disk == -1)
        try await store.saveBotLimits(BotLimits(memory: 0))
        #expect(server.bodies.map { String(decoding: $0, as: UTF8.self) } == [#"{"memory":0}"#])
        #expect(store.botLimits?.forAll.memory == 0)
        await #expect(throws: AcornError.self) { try await store.saveBotLimits(BotLimits(memory: 1000)) }
        #expect(store.botLimits?.all == BotLimits(memory: 0)) // as before
    }

    @Test func aBotGoesBackToTheLimitsForAll() throws {
        func json(_ p: BotPatch) throws -> String { String(decoding: try AcornJSON.encoder.encode(p), as: UTF8.self) }
        #expect(try json(BotPatch(limits: BotLimits())) == #"{"limits":{}}"#)
        #expect(try json(BotPatch(limits: BotLimits(cpu: 50))) == #"{"limits":{"cpu":50}}"#)
        #expect(Fixtures.bots.allSatisfy { $0.limits == nil })
    }
}
