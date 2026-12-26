import Testing
import Foundation
@testable import AcornKit
import AcornFixtures

/// A server with side questions and turn settings; everything else is the fixtures.
nonisolated struct TurnsTransport: HTTPTransport {
    static let status = #"{"state":"working","detail":null,"queueLength":0,"currentTurnId":"tu","queue":[],"canSteer":false}"#
    static let side = #"{"id":"sd1","botId":"BOT","threadId":"th-side","createdAt":"2026-12-22T10:00:00Z","status":\#(status)}"#

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        let url = request.url!
        func answer(_ json: String, _ status: Int = 200) -> (Data, HTTPURLResponse) {
            (Data(json.utf8), HTTPURLResponse(url: url, statusCode: status, httpVersion: "HTTP/1.1", headerFields: ["Content-Type": "application/json"])!)
        }
        let parts = url.pathComponents
        switch (request.httpMethod ?? "GET", url.path) {
        case ("POST", let p) where p.hasSuffix("/side"):
            let bot = parts[3]
            let sent = try JSONSerialization.jsonObject(with: request.httpBody ?? Data()) as? [String: Any]
            let client = sent?["clientId"] as? String ?? ""
            let item = #"{"id":"it-side","threadId":"th-side","seq":1,"kind":"user_message","author":{"type":"user"},"createdAt":"2026-12-22T10:00:00Z","updatedAt":"2026-12-22T10:00:00Z","status":"done","text":"why?","data":{"attachments":[],"voice":false,"clientId":"\#(client)"}}"#
            return answer(#"{"side":\#(Self.side.replacingOccurrences(of: "BOT", with: bot)),"item":\#(item)}"#, 201)
        case ("POST", let p) where p.hasSuffix("/move"): return answer(#"{"itemId":"it-new","seq":44}"#)
        case ("PUT", "/api/turn-settings"): return answer(#"{"error":{"code":"brain_not_ready","message":"Not set up."}}"#, 400)
        case (_, let p) where p.hasSuffix("/brain/preview"): return answer(#"{"error":{"code":"not_found","message":"No such page."}}"#, 404)
        default: return try await FixtureTransport().send(request)
        }
    }
}

@Suite("Turns, fallback and sessions")
@MainActor
struct TurnsTests {
    private func item(_ kind: String, _ data: String) throws -> Item {
        try AcornJSON.decoder.decode(Item.self, from: Data(#"{"id":"i1","threadId":"t1","seq":3,"kind":"\#(kind)","author":{"type":"system"},"createdAt":"2026-12-22T10:00:00Z","updatedAt":"2026-12-22T10:00:00Z","status":"done","text":"Failed","data":\#(data)}"#.utf8))
    }
    private func loaded(_ transport: any HTTPTransport = TurnsTransport()) async -> AcornStore {
        let store = AcornStore(account: Fixtures.account, transport: transport)
        await Fixtures.load(store, threadsFor: ["scout"])
        return store
    }

    @Test func anErrorIsReadWithAndWithoutItsRecovery() throws {
        guard case .error(let old) = try item("error", #"{"code":"x","hint":"h"}"#).payload else { throw CancellationError() }
        #expect(old.recovery == nil && old.hint == "h")
        guard case .error(let broken) = try item("error", #"{"code":"x","hint":"h","recovery":{"cause":"limit"}}"#).payload else { throw CancellationError() }
        #expect(broken.recovery == nil && broken.code == "x")

        let full = #"{"code":"limit_reached","recovery":{"cause":"limit","state":"waiting","canRetry":true,"botId":"b1","brain":{"kind":"acp","agentId":"goose","model":"m"},"source":{"kind":"agent","id":"goose","name":"goose"},"turns":["x"],"ran":2,"actions":["Send the mail"],"resetsAt":"2026-12-22T14:36:08.298255Z","resumeAt":"2026-12-22T14:37:08Z"}}"#
        guard case .error(let d) = try item("error", full).payload, let r = d.recovery else { throw CancellationError() }
        #expect(r.cause == .limit && r.state == .waiting && r.canRetry && r.ran == 2 && r.actions == ["Send the mail"] && r.unclear == [])
        #expect(r.resumeAt != nil && r.source.isAgent)
        // A cause and a state of a newer server.
        guard case .error(let n) = try item("error", full.replacingOccurrences(of: #""cause":"limit""#, with: #""cause":"moon""#).replacingOccurrences(of: "waiting", with: "dreaming")).payload
        else { throw CancellationError() }
        #expect(n.recovery?.cause == .unknown && n.recovery?.state == .open)
    }

    @Test func notesOfAFallbackAndACompaction() throws {
        let brains = #""fromBrain":{"kind":"acp","agentId":"a","model":"m"},"toBrain":{"kind":"api","provider":"p","model":"n"}"#
        guard case .handoff(let h) = try item("handoff", #"{\#(brains),"mode":"fallback","cause":"limit","paid":true}"#).payload else { throw CancellationError() }
        #expect(h.mode == .fallback && h.cause == .limit && h.paid == true)
        guard case .handoff(let back) = try item("handoff", #"{\#(brains),"mode":"fallback_end"}"#).payload else { throw CancellationError() }
        #expect(back.mode == .fallbackEnd && back.paid == nil)
        guard case .compaction(let c) = try item("compaction", #"{"reason":"manual","before":31000,"after":6000}"#).payload else { throw CancellationError() }
        #expect(c.before == 31000 && c.after == 6000 && c.error == nil)
    }

    @Test func aMessageFromTheSideSaysSo() throws {
        guard case .userMessage(let moved) = try item("user_message", #"{"side":"sd1"}"#).payload, case .userMessage(let plain) = try item("user_message", "{}").payload else { throw CancellationError() }
        #expect(moved.side == "sd1" && plain.side == nil)
    }

    @Test func theShareIsOnlyThereWithAKnownWindow() {
        #expect(BotContext(usedTokens: 1200).share == nil)
        #expect(BotContext(usedTokens: 1200, windowTokens: 0).share == nil)
        #expect(BotContext(usedTokens: 50, windowTokens: 200).share == 0.25)
        #expect(BotContext(usedTokens: 300, windowTokens: 200).share == 1)
    }

    @Test func eventsSetAndClearTheContext() async throws {
        let store = await loaded()
        let bot = try #require(store.bot("scout"))
        #expect(bot.context == nil && bot.fallback == nil && bot.fallbackNow == nil)
        store.apply(try event("bot.context", #"{"botId":"\#(bot.id)","context":{"usedTokens":164000,"windowTokens":200000,"at":"2026-12-22T10:00:00Z"}}"#))
        #expect(store.bot(bot.id)?.context?.share == 0.82)
        store.apply(try event("bot.context", #"{"botId":"\#(bot.id)","context":null}"#))
        #expect(store.bot(bot.id)?.context == nil)
    }

    @Test func whichBrainStandsIn() async throws {
        let store = await loaded()
        var bot = try #require(store.bot("scout"))
        let other = Brain(kind: .api, provider: "openrouter", model: "x")
        #expect(store.fallbackBrain(for: bot) == nil)
        store.turnSettings = TurnSettings(fallback: other)
        #expect(store.fallbackBrain(for: bot) == other)
        bot.fallback = BrainFallback(mode: .off)
        #expect(store.fallbackBrain(for: bot) == nil)
        bot.fallback = .own(bot.brain)
        #expect(store.fallbackBrain(for: bot) == nil)   // itself is no help
        let patch = String(decoding: try AcornJSON.encoder.encode(BotPatch(fallback: BrainFallback(mode: .off))), as: UTF8.self)
        #expect(patch == #"{"fallback":{"mode":"off"}}"#)
        #expect(String(decoding: try AcornJSON.encoder.encode(BotPatch(name: "A")), as: UTF8.self) == #"{"name":"A"}"#)
    }

    @Test func aRefusedSettingGoesBack() async throws {
        let store = await loaded()
        store.turnSettings = TurnSettings(autoResume: true)
        await #expect(throws: AcornError.self) { try await store.saveTurnSettings(TurnSettings(fallback: Brain(kind: .api, provider: "p", model: "m"))) }
        #expect(store.turnSettings == TurnSettings(autoResume: true))
    }

    /// "Nothing is lost" would switch the brain without the question.
    @Test func aSwitchWithoutAnAnswerIsAnError() async throws {
        let store = await loaded()
        await #expect(throws: AcornError.self) { try await store.previewSwitch(botId: "b", to: Brain(kind: .api, provider: "p", model: "m")) }
    }

    /// The first question opens the side chat; its message is there at once
    /// in the real thread, and the draft is empty for the next one.
    @Test func theFirstQuestionOpensTheSideChat() async throws {
        let store = await loaded()
        let bot = try #require(store.bot("scout"))
        let draft = store.side(of: bot.id)
        #expect(draft.isDraft && store.standIn(for: draft).name == bot.name)
        // As the thread view asks for it: by the stand-in.
        let thread = store.thread(for: store.standIn(for: draft))
        #expect(thread.loaded && thread.items.isEmpty)
        try thread.post(MessageDraft(text: "why?"))
        await store.outbox.flush()
        let side = store.side(of: bot.id)
        #expect(!side.isDraft && side.threadId == "th-side" && thread.items.isEmpty)
        #expect(store.thread(for: side).items.map(\.text) == ["why?"])
        #expect(store.isBusy(ownerId: side.id))

        store.apply(try event("side.updated", #"{"botId":"\#(bot.id)","side":\#(TurnsTransport.side.replacingOccurrences(of: "BOT", with: bot.id).replacingOccurrences(of: "working", with: "idle"))}"#))
        #expect(!store.isBusy(ownerId: side.id))
        #expect(try await store.moveSide(store.side(of: bot.id)).itemId == "it-new")
        #expect(store.side(of: bot.id).isDraft)
        store.apply(try event("side.updated", #"{"botId":"\#(bot.id)","side":null}"#))
        #expect(store.sides.isEmpty)
    }

    /// The bot was deleted while this app was offline: its side chat is not asked for, which would be an error.
    @Test func aSideChatEndsWithItsBot() async throws {
        let store = await loaded()
        store.apply(try event("side.updated", #"{"botId":"gone","side":\#(TurnsTransport.side.replacingOccurrences(of: "BOT", with: "gone"))}"#))
        #expect(store.sides.count == 1)
        await store.resync()
        #expect(store.sides.isEmpty)
    }
}
