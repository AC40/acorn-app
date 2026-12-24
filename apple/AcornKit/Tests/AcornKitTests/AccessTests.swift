import Foundation
import Testing
@testable import AcornKit
import AcornFixtures

@Suite("Who may use what")
struct AccessTests {
    private func connection(_ botIds: [String]?) -> Connection {
        let list = botIds.map { "[" + $0.map { "\"\($0)\"" }.joined(separator: ",") + "]" } ?? "null"
        return try! AcornJSON.decoder.decode(Connection.self, from: Data("""
        {"id":"c1","name":"Tool","transport":"http","url":"http://x","botIds":\(list),"status":"ok","auth":"none","tools":[],"createdAt":"2026-12-24T08:00:00Z","updatedAt":"2026-12-24T08:00:00Z"}
        """.utf8))
    }

    /// The page of a bot once read only the list of the bot, and showed a
    /// connection for all bots as off.
    @Test func aConnectionForAllBotsIsOnForEach() {
        var bot = Fixtures.bots[0]
        bot.connectionIds = []
        #expect(AccessRule.connection(connection(nil), bot))
        #expect(!AccessRule.connection(connection([]), bot))
        #expect(AccessRule.connection(connection([bot.id]), bot))
        bot.connectionIds = ["c1"]
        #expect(AccessRule.connection(connection([]), bot))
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
}
