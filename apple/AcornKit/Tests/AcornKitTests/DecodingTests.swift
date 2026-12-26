import AcornFixtures
import Foundation
import Testing
@testable import AcornKit

@Suite("Decoding")
struct DecodingTests {
    @Test func everyFixtureDecodes() throws {
        func check<T: Decodable>(_ t: T.Type, _ name: String) throws {
            do { _ = try AcornJSON.decoder.decode(T.self, from: Fixtures.data(name)) } catch {
                Issue.record("\(name).json → \(T.self): \(error)")
            }
        }
        try check([Bot].self, "bots")
        try check([ApprovalRequest].self, "approvals")
        try check([AcornNotification].self, "notifications")
        try check([Routine].self, "routines")
        try check([RoutineRun].self, "routine-runs")
        try check([AgentInfo].self, "agents")
        try check([ProviderInfo].self, "providers")
        try check(BrainCatalog.self, "brains")
        try check([BotTemplate].self, "templates")
        try check([Connection].self, "connections")
        try check([ConnectionTemplate].self, "catalog")
        try check([Secret].self, "secrets")
        try check([ApprovalRule].self, "rules")
        try check([Device].self, "devices")
        try check([Memory].self, "memories")
        try check([FileEntry].self, "files")
        try check(ServerInfo.self, "info")
        try check(LoginFlow.self, "login-flow")
        for t in ["thr_pip", "thr_scout", "thr_fern", "thr_mabel"] { try check(ItemPage.self, "items-\(t)") }
    }

    @Test func itemPayloads() {
        let items = Fixtures.items("thr_pip")
        func kind(_ seq: Int) -> ItemPayload? { items.first { $0.seq == seq }?.payload }
        if case .toolCall(let d) = kind(7) { #expect(d.kind == .execute) } else { Issue.record("seq 7 should be a tool call") }
        if case .handoff(let d) = kind(11) { #expect(d.mode == .summary) } else { Issue.record("seq 11 should be a handoff") }
        if case .plan(let d) = kind(20) { #expect(d.entries.count == 3) } else { Issue.record("seq 20 should be a plan") }
        if case .botMessage(let d) = kind(16) { #expect(d.direction == .in) } else { Issue.record("seq 16 should be a bot message") }
    }

    @Test func unknownValuesDoNotFail() throws {
        let json = #"""
        {"id":"i","threadId":"t","seq":1,"turnId":null,"kind":"hologram","author":{"type":"alien"},
         "createdAt":"2026-12-17T09:41:00.123456789Z","updatedAt":"2026-12-17T09:41:00Z","status":"teleporting","text":"hi","data":{}}
        """#
        let item = try AcornJSON.decoder.decode(Item.self, from: Data(json.utf8))
        #expect(item.text == "hi")
    }

    @Test func errorEnvelopeKeepsMessageAndHint() async {
        let json = #"{"error":{"code":"invalid_code","message":"That pairing code isn't valid.","hint":"Run acorn pair."}}"#
        let server = ScriptedServer()
        server.on("GET /api/info", 400, json)
        let error = await #expect(throws: AcornError.self) { try await APIClient(baseURL: Fixtures.serverURL, transport: server).info() }
        #expect(error?.code == "invalid_code" && error?.message == "That pairing code isn't valid." && error?.hint == "Run acorn pair.")
    }

    @Test func plainStatusGetsHumanMessage() async {
        let server = ScriptedServer()
        server.on("GET /api/bots", 401, "nope")
        let error = await #expect(throws: AcornError.self) { try await APIClient(baseURL: Fixtures.serverURL, token: "t", transport: server).bots() }
        #expect(error?.isUnauthorized == true && error?.hint != nil)
    }

    @Test func helloAndResyncDecode() throws {
        let hello = try AcornJSON.decoder.decode(HelloEvent.self, from: Data(#"{"deviceId":"dev_1","eventSeq":42,"bootId":"b1"}"#.utf8))
        #expect(hello.eventSeq == 42 && hello.bootId == "b1")
        let resync = try AcornJSON.decoder.decode(EventEnvelope.self, from: Data(#"{"type":"resync","data":{"eventSeq":43}}"#.utf8))
        #expect(resync.event == .resync)
    }

    @Test func eventsDecode() throws {
        let hello = #"{"type":"hello","data":{"deviceId":"d","eventSeq":42}}"#
        let env = try AcornJSON.decoder.decode(EventEnvelope.self, from: Data(hello.utf8))
        if case .hello(let h) = env.event { #expect(h.eventSeq == 42) } else { Issue.record("expected hello") }
        let delta = #"{"type":"item.delta","seq":7,"data":{"itemId":"i","threadId":"t","seq":3,"textDelta":"Hel"}}"#
        let d = try AcornJSON.decoder.decode(EventEnvelope.self, from: Data(delta.utf8))
        #expect(d.seq == 7)
        if case .itemDelta(let x) = d.event { #expect(x.textDelta == "Hel") } else { Issue.record("expected delta") }
        let run = #"{"type":"routine.run","seq":8,"data":{"id":"run_1","routineId":"rtn_1","startedAt":"2026-12-17T09:41:00Z","status":"skipped","trigger":"webhook","reason":"Busy.","itemSeq":12}}"#
        if case .routineRun(let r) = try AcornJSON.decoder.decode(EventEnvelope.self, from: Data(run.utf8)).event {
            #expect(r.status == .skipped && r.trigger == .webhook && r.itemSeq == 12 && r.reason == "Busy.")
        } else { Issue.record("expected routine.run") }
        let gone = #"{"type":"routine.deleted","data":{"id":"rtn_1"}}"#
        if case .routineDeleted(let id) = try AcornJSON.decoder.decode(EventEnvelope.self, from: Data(gone.utf8)).event {
            #expect(id == "rtn_1")
        } else { Issue.record("expected routine.deleted") }
        let odd = #"{"type":"future.thing","data":{"x":1}}"#
        _ = try AcornJSON.decoder.decode(EventEnvelope.self, from: Data(odd.utf8))
    }
}

/// The answers are those of the real server (Tests/Contract), each with one thing changed.
@Suite("What cannot be read")
struct UnreadTests {
    private func answer(_ route: String) throws -> JSONValue { try #require(ContractTests.file("answers")[route]) }

    private func object(_ value: JSONValue, _ change: (inout [String: JSONValue]) -> Void) throws -> JSONValue {
        var o = try #require(value.objectValue)
        change(&o)
        return .object(o)
    }

    private func read<T: Decodable>(_ type: T.Type, _ value: JSONValue) throws -> T {
        try AcornJSON.decoder.decode(type, from: Data(value.compactJSON.utf8))
    }

    @Test func aMissingFieldIsNormal() throws {
        struct Probe: Decodable { @Lenient var left: [Int]; @Lenient var out: String; var maybe: Int?; @Lenient var word: BotState }
        let p = try read(Probe.self, ["out": .null, "word": ""])
        #expect(p.left.isEmpty && p.out.isEmpty && p.maybe == nil && p.word == .unknownValue)
        #expect(!UnreadParts.list.contains { $0.contains("Probe.left") || $0.contains("Probe.out") || $0.contains("Probe.maybe") || $0.contains("Probe.word") })
    }

    @Test func aListKeepsItsGoodElements() throws {
        let mail = try read(MailOverview.self, object(answer("GET /api/mail")) { o in
            let good = o["accounts"]?[0] ?? .null
            o["accounts"] = [7, good, ["address": "secret@example.com"], good]
        })
        #expect(mail.accounts.map(\.address) == ["ada@example.com", "ada@example.com"])
        #expect(UnreadParts.list.contains("MailAccount.id: missing"))
        #expect(!UnreadParts.list.contains { $0.contains("secret") })
    }

    @Test func aWrongValueTakesTheDefaultAndIsNoted() throws {
        let mail = try read(MailOverview.self, object(answer("GET /api/mail")) { $0["keepDays"] = "ninety" })
        #expect(mail.keepDays == 0 && mail.accounts.count == 1)
        #expect(UnreadParts.list.contains { $0.hasPrefix("MailOverview.keepDays: not a ") })
    }

    @Test func anUnknownWordIsNoted() throws {
        let bot = try #require(try answer("GET /api/bots").arrayValue?.first)
        let changed = try object(bot) { o in o["status"] = (try? object(o["status"] ?? .null) { $0["state"] = "dancing" }) }
        #expect(try read(Bot.self, changed).status.state == BotState.unknownValue)
        #expect(UnreadParts.list.contains("BotStatus.state: unknown word"))
    }

    /// The keys of a dictionary can be words of the user.
    @Test func aDictionaryKeepsItsGoodEntries() throws {
        struct Probe: Decodable { @Lenient var times: [String: Date] }
        let p = try read(Probe.self, ["times": ["Grandma": "soon", "Kita": "2026-12-18T09:00:00Z"]])
        #expect(p.times.keys.sorted() == ["Kita"])
        #expect(UnreadParts.list.contains { $0.contains("Probe.times: damaged") } && !UnreadParts.list.contains { $0.contains("Grandma") })
    }

    @Test func aMemoryIsShownWithoutTheOlderOneItCannotRead() throws {
        let one = try #require(try answer("GET /api/memories/recent full").arrayValue?.first)
        let learned = try read(Learned.self, object(one) { $0["instead"] = "gone" })
        #expect(learned.instead == nil && !learned.memory.content.isEmpty)
        #expect(UnreadParts.list.contains { $0.hasPrefix("Learned.instead: ") })
    }

    @Test func anItemWithDataItCannotReadIsNoted() throws {
        let item = try read(Item.self, object(answer("GET /api/items/{}")) { $0["kind"] = "page"; $0["data"] = [:] })
        #expect(item.payload == .unknown)
        #expect(UnreadParts.list.contains { $0.hasPrefix("PageCardData.") && $0.hasSuffix(": missing") })
    }

    @Test func anAnswerThatIsAList() async throws {
        let bots = try #require(try answer("GET /api/bots").arrayValue)
        func ask(_ body: JSONValue) async throws -> [Bot] {
            let server = ScriptedServer()
            server.on("GET /api/bots", 200, body.compactJSON)
            return try await APIClient(baseURL: Fixtures.serverURL, token: "t", transport: server).bots()
        }
        #expect(try await ask(.array([["name": "No id"]] + bots)).count == bots.count)
        #expect(try await ask([]).isEmpty)
        // Neither is "you have no bots".
        for body in [[["name": "No id"], 7], ["error": []]] as [JSONValue] {
            #expect(await #expect(throws: AcornError.self) { try await ask(body) }?.code == "bad_response")
        }
    }
}

@Suite("Encoding")
struct EncodingTests {
    @Test func botPatchSendsNullForAllSecrets() throws {
        var patch = BotPatch()
        patch.secretIds = .some(nil)
        let json = String(decoding: try AcornJSON.encoder.encode(patch), as: UTF8.self)
        #expect(json.contains(#""secretIds":null"#))
        let empty = String(decoding: try AcornJSON.encoder.encode(BotPatch()), as: UTF8.self)
        #expect(!empty.contains("secretIds"))
    }

    @Test func approvalDecisionsUseProtocolShape() throws {
        func json(_ r: ApprovalDecisionRequest) throws -> [String: String] {
            try JSONDecoder().decode([String: String].self, from: AcornJSON.encoder.encode(r))
        }
        #expect(try json(.init(.allowAlways)) == ["decision": "allow_always"])
        #expect(try json(.init(.answer, optionId: "opt_b")) == ["decision": "opt_b"])
        #expect(try json(.init(.answer, answer: "Tuesday")) == ["decision": "allow_once", "note": "Tuesday"])
        #expect(try json(.init(.deny)) == ["decision": "deny"])
    }
}
