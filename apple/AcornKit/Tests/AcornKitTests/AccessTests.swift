import Foundation
import Testing
@testable import AcornKit
import AcornFixtures

private struct SlowBotServer: HTTPTransport {
    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        guard request.httpMethod == "PATCH", let url = request.url, let body = request.httpBody,
              let sent = try JSONSerialization.jsonObject(with: body) as? [String: Any],
              let bots = try JSONSerialization.jsonObject(with: Fixtures.data("bots")) as? [[String: Any]],
              var bot = bots.first(where: { $0["id"] as? String == url.lastPathComponent }) else {
            return try await FixtureTransport().send(request)
        }
        bot["permissions"] = sent["permissions"]
        let answer = try JSONSerialization.data(withJSONObject: bot)
        try await Task.sleep(for: .milliseconds(20))
        return (answer, HTTPURLResponse(url: url, statusCode: 200, httpVersion: "HTTP/1.1", headerFields: ["Content-Type": "application/json"])!)
    }
}

@Suite("Who may use what")
struct AccessTests {
    private func connection(_ botIds: [String]?) -> Connection {
        let list = botIds.map { "[" + $0.map { "\"\($0)\"" }.joined(separator: ",") + "]" } ?? "null"
        return try! AcornJSON.decoder.decode(Connection.self, from: Data("""
        {"id":"c1","name":"Tool","transport":"http","url":"http://x","botIds":\(list),"status":"ok","auth":"none","tools":[],"createdAt":"2026-12-24T08:00:00Z","updatedAt":"2026-12-24T08:00:00Z"}
        """.utf8))
    }

    @Test func aConnectionForAllBotsIsOnForEach() {
        var bot = Fixtures.bots[0]
        bot.connectionIds = []
        #expect(AccessRule.connection(connection(nil), bot))
        #expect(!AccessRule.connection(connection([]), bot))
        #expect(AccessRule.connection(connection([bot.id]), bot))
        bot.connectionIds = ["c1"]
        #expect(AccessRule.connection(connection([]), bot))
    }

    @MainActor @Test func twoQuickChangesBothHold() async throws {
        let store = AcornStore(account: Fixtures.account, transport: SlowBotServer())
        await store.refreshAll()
        let bot = try #require(store.bot("pip"))
        #expect(bot.permissions.shell && bot.permissions.messageBots)
        async let first: Void = store.setAccess(.ability(.shell), bot: bot, on: false)
        async let second: Void = store.setAccess(.ability(.messageBots), bot: bot, on: false)
        _ = try await (first, second)
        let now = try #require(store.bot(bot.id)?.permissions)
        #expect(!now.shell && !now.messageBots)
    }

    @Test func aSecretNeedsBothLists() {
        var secret = Fixtures.decode([Secret].self, "secrets")[0]
        var bot = Fixtures.bots[0]
        (secret.botIds, bot.secretIds) = (nil, nil)
        #expect(AccessRule.secret(secret, bot))
        bot.secretIds = []
        #expect(!AccessRule.secret(secret, bot))
        (secret.botIds, bot.secretIds) = (["other"], [secret.id])
        #expect(!AccessRule.secret(secret, bot))
    }

    @Test @MainActor func withoutFutureSecretsABotKeepsThoseItHas() {
        let store = AcornStore(account: Fixtures.account, transport: FixtureTransport())
        var mine = Fixtures.decode([Secret].self, "secrets")[0], open = mine, other = mine, bot = Fixtures.bots[0]
        bot.secretIds = nil
        (mine.id, mine.botIds) = ("mine", [bot.id])
        (open.id, open.botIds) = ("open", nil)
        (other.id, other.botIds) = ("other", ["other"])
        store.secrets = [mine, open, other]
        #expect(store.secretIdsAllowedNow(for: bot) == ["mine", "open"])
        #expect(store.savedBotIds(ofSecret: "mine") == [bot.id])
    }
}
