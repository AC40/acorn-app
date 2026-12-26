import Foundation
import Testing
@testable import AcornKit
import AcornFixtures

@Suite("Search query")
struct SearchQueryTests {
    /// A newer server can have places for files that this app does not know.
    @Test func filesInAnUnknownPlaceAreLeftOutOfTheHits() throws {
        let found = try AcornJSON.decoder.decode(FileMatches.self, from: Data(#"{"hits":[{"root":"team:1","name":"a","path":"/a"},{"root":"shared","name":"b","path":"/b"}]}"#.utf8))
        #expect(found.hits.map(\.entry.path) == ["/b"])
    }

    @Test func readsLikeTheServer() {
        let q = SearchQuery(#"Deploy "new server" -failed a e-mail"#)
        #expect(q.words == ["deploy"])
        #expect(q.phrases == ["new server", "e mail"])
        #expect(SearchQuery("  ").isEmpty)
        #expect(SearchQuery("a b").isEmpty)
        #expect(SearchQuery("-dogs").isEmpty)
        #expect(SearchQuery(#""unclosed phrase"#).phrases == ["unclosed phrase"])
    }

    @Test func marksPrefixesAndPhrases() {
        let text = "The deployment of the NEW server; Café crème, new servers"
        let q = SearchQuery(#"deplo "new server" cafe"#)
        let found = q.matches(in: text).map { String(text[$0]) }
        #expect(found == ["deployment", "NEW server", "Café"])
        // A word matches only at its start.
        #expect(SearchQuery("ploy").matches(in: text).isEmpty)
    }
}

@Suite("Reactions and replies")
@MainActor
struct ReactionTests {
    func item(_ reactions: [Reaction]) -> Item {
        Item(id: "i1", threadId: "t", seq: 3, kind: .assistantMessage, author: Author(type: .bot, id: "b", name: "Scout"),
             createdAt: Date(), status: .done, text: "Line one\n\n  line two", reactions: reactions)
    }

    @Test func groupsByEmoji() {
        let it = item([Reaction(emoji: "👍", author: Author(type: .bot, id: "b", name: "Scout")),
                       Reaction(emoji: "❤️", author: Author(type: .user)),
                       Reaction(emoji: "👍", author: Author(type: .user))])
        let g = it.reactionGroups
        #expect(g.map(\.emoji) == ["👍", "❤️"])
        #expect(g[0].count == 2 && g[0].mine && g[0].botNames == ["Scout"])
        #expect(g[1].count == 1 && g[1].mine)
        #expect(it.hasUserReaction("❤️") && !it.hasUserReaction("😂"))
    }

    @Test func decodesAndEncodesReactions() throws {
        let json = #"{"id":"i","threadId":"t","seq":1,"kind":"user_message","author":{"type":"user"},"createdAt":"2026-12-18T12:00:00Z","status":"done","text":"hi","data":{"attachments":[],"voice":false,"replyTo":{"itemId":"x","seq":7,"author":{"type":"bot","id":"b","name":"Scout"},"excerpt":"Quoted"}},"reactions":[{"emoji":"👍","author":{"type":"bot","id":"b"},"createdAt":"2026-12-18T12:00:01Z"}]}"#
        let it = try AcornJSON.decoder.decode(Item.self, from: Data(json.utf8))
        #expect(it.reactions.first?.emoji == "👍")
        #expect(it.replyTo?.seq == 7 && it.replyTo?.excerpt == "Quoted")
        let again = try AcornJSON.decoder.decode(Item.self, from: AcornJSON.encoder.encode(it))
        #expect(again == it)
        // An item without reactions has none.
        let plain = try AcornJSON.decoder.decode(Item.self, from: Data(json.replacingOccurrences(of: #","reactions":[{"emoji":"👍","author":{"type":"bot","id":"b"},"createdAt":"2026-12-18T12:00:01Z"}]"#, with: "").utf8))
        #expect(plain.reactions.isEmpty)
    }

    @Test func quoteOfAPart() throws {
        let part = ReplyRef(itemId: "i", seq: 7, author: Author(type: .bot, id: "b"), quote: "one\ntwo")
        #expect(part.excerpt == "one two" && part.quote == "one\ntwo")
        let body = try JSONEncoder().encode(ReplyTarget(part))
        #expect(String(decoding: body, as: UTF8.self).contains(#""quote":"one\ntwo""#))
        // A reply to the whole message sends no quote.
        let whole = try JSONEncoder().encode(ReplyTarget(ReplyRef(itemId: "i", seq: 7, author: Author(type: .user), excerpt: "x")))
        #expect(String(decoding: whole, as: UTF8.self) == #"{"itemId":"i"}"#)
        #expect(ReplyRef(itemId: "i", seq: 1, author: Author(type: .user), quote: String(repeating: "a", count: 9000)).quote?.count == ReplyRef.maxQuote)
    }

    @Test func quoteOfAnItem() {
        let r = ReplyRef(item: item([]))
        #expect(r.itemId == "i1" && r.seq == 3 && r.excerpt == "Line one line two")
        #expect(r.author.name == "Scout")
    }

    @Test func onlyMessagesTakeReplies() {
        var it = item([])
        #expect(it.isMessage)
        it.kind = .toolCall
        #expect(!it.isMessage)
        it.kind = .userMessage
        it.id = Item.localId("x")
        #expect(!it.isMessage)
    }

    @Test func snippetRangesAreUTF16() {
        let hit = SearchHit(botId: "b", threadId: "t", itemId: "i", seq: 1, kind: .userMessage, author: Author(type: .user),
                            snippet: "Café 😀 bill due", ranges: [TextRange(start: 8, length: 4), TextRange(start: 90, length: 2)],
                            createdAt: Date())
        #expect(hit.snippetRanges.map { String(hit.snippet[$0]) } == ["bill"])
    }

    /// The chip changes at once; the server's copy then decides.
    @Test func toggleIsOptimisticAndUndoneOnError() async throws {
        let store = AcornStore(account: Fixtures.account, transport: ReactionTransport(fail: false))
        await store.refreshAll()
        let bot = try #require(store.bots.first)
        let thread = store.thread(for: bot)
        await thread.loadInitial()
        let target = try #require(thread.items.first { $0.isMessage })
        try await thread.toggleReaction(itemId: target.id, emoji: "👍")
        #expect(thread.item(target.id)?.hasUserReaction("👍") == true)
        try await thread.toggleReaction(itemId: target.id, emoji: "👍")
        #expect(thread.item(target.id)?.hasUserReaction("👍") == false)

        let failing = AcornStore(account: Fixtures.account, transport: ReactionTransport(fail: true))
        await failing.refreshAll()
        let t2 = failing.thread(for: try #require(failing.bots.first))
        await t2.loadInitial()
        let m = try #require(t2.items.first { $0.isMessage })
        await #expect(throws: (any Error).self) { try await t2.toggleReaction(itemId: m.id, emoji: "❤️") }
        #expect(t2.item(m.id)?.reactions == m.reactions)
    }

    /// "Not there" is what the server said; a lost connection says nothing.
    @Test @MainActor func aLookForAnOldMessageTellsAFailureFromNothing() async throws {
        let store = AcornStore(account: Fixtures.account, transport: OldPagesTransport(fails: true))
        let thread = ThreadStore(threadId: "t", botId: "b", store: store)
        await thread.loadInitial()
        #expect(try await thread.loadUntil(seq: 100) == "i100")
        await #expect(throws: AcornError.self) { try await thread.loadUntil(seq: 7) }
        // A load that failed is over: the next one asks again.
        for _ in 0..<2 { await #expect(throws: AcornError.self) { try await thread.loadOlder() } }
        #expect(thread.hasMoreBefore)

        let other = AcornStore(account: Fixtures.account, transport: OldPagesTransport(fails: false))
        let short = ThreadStore(threadId: "t", botId: "b", store: other)
        await short.loadInitial()
        #expect(try await short.loadUntil(seq: 7) == nil)
        withExtendedLifetime((store, other)) {}
    }
}

/// Message 100, and before it nothing or an error.
nonisolated private struct OldPagesTransport: HTTPTransport {
    var fails: Bool

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        let url = request.url!, older = url.query?.contains("before=") == true
        let item = #"{"id":"i100","threadId":"t","seq":100,"kind":"assistant_message","author":{"type":"bot"},"createdAt":"2026-12-18T12:00:00Z","status":"done","text":"x"}"#
        let json = older ? (fails ? #"{"error":{"code":"invalid_input","message":"No."}}"# : #"{"items":[],"hasMore":false}"#) : #"{"items":[\#(item)],"hasMore":true}"#
        return (Data(json.utf8), HTTPURLResponse(url: url, statusCode: older && fails ? 400 : 200, httpVersion: "HTTP/1.1", headerFields: ["Content-Type": "application/json"])!)
    }
}

/// Answers reaction calls like the server: the item with the change.
nonisolated struct ReactionTransport: HTTPTransport {
    var fail: Bool

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        let url = request.url!
        guard url.path.hasPrefix("/api/items/"), url.path.hasSuffix("/reactions") else {
            return try await FixtureTransport().send(request)
        }
        let ok = HTTPURLResponse(url: url, statusCode: fail ? 400 : 200, httpVersion: "HTTP/1.1", headerFields: ["Content-Type": "application/json"])!
        if fail {
            return (Data(#"{"error":{"code":"invalid_input","message":"No.","hint":""}}"#.utf8), ok)
        }
        let id = url.pathComponents[3]
        var reactions: [[String: Any]] = []
        if request.httpMethod == "POST", let body = request.httpBody,
           let sent = try JSONSerialization.jsonObject(with: body) as? [String: Any] {
            reactions = [["emoji": sent["emoji"] ?? "", "author": ["type": "user"], "createdAt": "2026-12-18T12:00:00Z"]]
        }
        let item: [String: Any] = ["id": id, "threadId": "t", "seq": 1, "kind": "assistant_message", "author": ["type": "bot"],
                                   "createdAt": "2026-12-18T12:00:00Z", "status": "done", "text": "x", "reactions": reactions]
        return (try JSONSerialization.data(withJSONObject: item), ok)
    }
}
