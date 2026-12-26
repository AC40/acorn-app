import AcornFixtures
import Foundation
import Testing
@testable import AcornKit
@testable import AcornUI

@MainActor
@Suite("Search for a chat")
struct ChatSearchTests {
    @Test func findsAChatAsPeopleTypeIt() async throws {
        let store = AcornStore(account: Fixtures.account, transport: FixtureTransport())
        await Fixtures.load(store, threadsFor: [])
        var bot = try #require(store.bots.first)
        bot.name = "Zoë"
        bot.role = "Gardener"
        store.apply(.botUpdated(bot))
        // The keyboard of the iPhone adds a space after a word it completed.
        #expect(store.chats(matching: "Zoë ").map(\.id) == [bot.id])
        #expect(store.chats(matching: "zoe").map(\.id) == [bot.id])
        #expect(store.chats(matching: "garden").map(\.id).contains(bot.id))
        #expect(store.chats(matching: "zoe xyz").isEmpty)
    }

    @Test func findsAGroupByItsMembers() async throws {
        let store = AcornStore(account: Fixtures.account, transport: FixtureTransport())
        await Fixtures.load(store, threadsFor: [])
        let group = BotGroup(id: "g1", name: "Trip", memberIds: ["bot_pip", "bot_scout"], threadId: "tg1", createdAt: .now, updatedAt: .now)
        store.apply(.groupUpdated(group))
        let member = try #require(store.members(of: group).first)
        let found = store.chats(matching: member.name).map(\.id)
        #expect(found.first == member.id, "The bot of that name comes first")
        #expect(found.contains(group.id))
    }
}

@MainActor
@Suite("The end of a long search")
struct SearchEndTests {
    /// A server with more pages than the list takes.
    private struct Many: HTTPTransport {
        func send(_ r: URLRequest) async throws -> (Data, HTTPURLResponse) {
            guard r.url!.path == "/api/pages" else { return try await FixtureTransport().send(r) }
            let list = (0..<60).map { #"{"id":"pg_\#($0)","botId":"bot_pip","name":"p-\#($0)","title":"Report \#($0)","format":"markdown","version":1,"createdAt":"2026-12-01T10:00:00Z","updatedAt":"2026-12-01T10:00:00Z"}"# }
            return (Data(("[" + list.joined(separator: ",") + "]").utf8), HTTPURLResponse(url: r.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!)
        }
    }

    @Test func saysThatThereIsMore() async {
        let store = AcornStore(account: Fixtures.account, transport: Many())
        await Fixtures.load(store, threadsFor: [])
        let app = AppModel(store: store), search = AppSearch()
        func pages(_ q: String) -> AppSearch.Group? {
            search.find(q, app: app, store: store, commands: nil)
            return search.groups.first { $0.kind == .pages }
        }
        #expect(pages("report")?.hasMore == true && pages("report")?.isCut == false)
        search.show(only: .pages)
        #expect(pages("report")?.isCut == true && pages("report")?.hasMore == false)
        #expect(pages("report 1")?.isCut == false)
    }
}
