import Foundation
import Testing
@testable import AcornKit
@testable import AcornUI
import AcornFixtures

/// Takes the permissions a bot is given; anything else comes from the fixtures.
nonisolated private struct InternetServer: HTTPTransport {
    actor Log {
        var bodies: [[String: Any]] = []
        var refuse = false
        func add(_ d: Data) { bodies.append((try? JSONSerialization.jsonObject(with: d) as? [String: Any])?["permissions"] as? [String: Any] ?? [:]) }
        func refuseAll() { refuse = true }
        var last: (internet: String?, network: Bool?, sites: [String]?) {
            (bodies.last?["internet"] as? String, bodies.last?["network"] as? Bool, bodies.last?["sites"] as? [String])
        }
        var count: Int { bodies.count }
    }
    let log = Log()

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        guard request.httpMethod == "PATCH", let body = request.httpBody, let id = request.url?.lastPathComponent else { return try await FixtureTransport().send(request) }
        func answer(_ d: Data, _ status: Int) -> (Data, HTTPURLResponse) { (d, HTTPURLResponse(url: request.url!, statusCode: status, httpVersion: nil, headerFields: nil)!) }
        await log.add(body)
        if await log.refuse { return answer(Data(#"{"error":{"code":"invalid_input","message":"No."}}"#.utf8), 400) }
        var bot = Fixtures.bots.first { $0.id == id }!
        struct Patch: Decodable { var permissions: BotPermissions }
        bot.permissions = try AcornJSON.decoder.decode(Patch.self, from: body).permissions
        return answer(try AcornJSON.encoder.encode(bot), 200)
    }
}

@Suite("Internet of a bot")
@MainActor
struct BotInternetTests {
    private func setUp() async throws -> (AcornStore, InternetServer.Log) {
        let server = InternetServer()
        let store = AcornStore(account: Fixtures.account, transport: server)
        await store.refreshAll()
        return (store, server.log)
    }

    private func json(_ p: BotPermissions) throws -> String { String(decoding: try AcornJSON.encoder.encode(p), as: UTF8.self) }

    /// Without this the server would leave open what the user closed, and say nothing.
    @Test func whatOnlyTheChoiceCanCloseIsRefusedWithoutIt() async throws {
        let (store, log) = try await setUp()
        var bot = try #require(store.bot("bot_scout"))
        bot.permissions.internet = nil
        bot.permissions.sites = nil
        store.apply(.botUpdated(bot))
        await #expect(throws: AcornError.olderServer) { try await store.setInternet(.sites, bot: bot.id) }
        #expect(await log.count == 0)
        // Its web tools it can turn off.
        try await store.setInternet(.off, bot: bot.id)
        #expect(await log.last.network == false)
        // Its commands it cannot.
        bot.permissions.network = false
        store.apply(.botUpdated(bot))
        await #expect(throws: AcornError.olderServer) { try await store.setInternet(.off, bot: bot.id) }
        #expect(await log.count == 1)
    }

    @Test func anOlderServerKeepsItsSwitch() throws {
        var p = try AcornJSON.decoder.decode(BotPermissions.self, from: Data(#"{"shell":true,"network":true}"#.utf8))
        #expect(p.internet == nil)
        p.useInternet(false)
        #expect(!p.network && p.internet == nil)
        #expect(try !json(p).contains("internet"))
    }

    @Test func theSwitchKeepsTheList() {
        var p = BotPermissions().with(internet: .sites, sites: ["example.com"])
        p.useInternet(false)
        #expect(p.internet == .off && !p.network && p.sites == ["example.com"])
        p.useInternet(true)
        #expect(p.internet == .sites && p.network)
        var plain = BotPermissions().with(internet: .before)
        plain.useInternet(false)
        #expect(plain.internet == .off) // a choice of today is about commands too
        plain.useInternet(true)
        #expect(plain.internet == .all)
    }

    @Test func aModeOfANewerServerIsNoError() throws {
        #expect(try AcornJSON.decoder.decode(BotPermissions.self, from: Data(#"{"internet":"weekdays"}"#.utf8)).internet == .before)
    }

    @Test func theListGrowsAndShrinks() async throws {
        let (store, log) = try await setUp()
        let id = "bot_scout"
        try await store.setInternet(adding: ["example.com"], bot: id)
        #expect(await log.last.sites == ["arxiv.org", "github.com", "wikipedia.org", "example.com"])
        #expect(await log.last.internet == "sites")
        try await store.setInternet(removing: "github.com", bot: id)
        #expect(await log.last.sites == ["arxiv.org", "wikipedia.org", "example.com"])
        try await store.setInternet(.off, bot: id)
        #expect(await log.last.internet == "off")
        #expect(await log.last.network == false)
        #expect(await log.last.sites?.count == 3)
        #expect(!store.allows(.ability(.network), store.bot(id)!))
        // "All bots" on: this one goes back to its list, the others stay as they are.
        try await store.setAccess(.ability(.network), bot: nil, on: true)
        #expect(await log.last.internet == "sites")
        #expect(await log.count == 4)
    }

    @Test func aRefusalChangesNothing() async throws {
        let (store, log) = try await setUp()
        await log.refuseAll()
        await #expect(throws: (any Error).self) { try await store.setInternet(adding: ["com"], bot: "bot_scout") }
        #expect(store.bot("bot_scout")?.permissions.sites?.count == 3)
    }

    @Test func theWords() throws {
        let p = BotPermissions()
        #expect(InternetWords.title(p.with(internet: .before)) == "All websites")
        var old = p.with(internet: .before)
        old.network = false
        #expect(InternetWords.title(old) == "Web tools off")
        #expect(InternetWords.detail(old, nil).contains("commands still reach"))
        #expect(InternetWords.note(p.with(internet: .sites, sites: [])) == "Only websites you allow")
        #expect(InternetWords.note(p.with(internet: .sites, sites: ["a.org"])) == "Only 1 website")
        #expect(InternetWords.note(p.with(internet: .off)) == nil)
        let weak = try AcornJSON.decoder.decode(BotInternetState.self, from: Data(#"{"commands":false,"why":"No sandbox.","brain":[],"brainKnown":false}"#.utf8))
        #expect(InternetWords.detail(p.with(internet: .off), weak).hasSuffix("No sandbox."))
        #expect(InternetWords.footer(Fixtures.bots[0], weak).contains("cannot answer"))
        #expect(AddSitesSheet.sites(" a.org, b.org\nhttps://c.org/x ;") == ["a.org", "b.org", "https://c.org/x"])
    }

    /// The button in a notification says "Allow Once", and this yes stays.
    @Test func aWebsiteIsAllowedOnTheCard() throws {
        var a = Fixtures.decode([ApprovalRequest].self, "approvals")[0]
        #expect(a.site == nil)
        a.kind = .site
        a.preview = "example.com"
        #expect(a.site == "example.com")
    }
}
