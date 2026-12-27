import AcornFixtures
import Foundation
import SwiftUI
import Testing
@testable import AcornKit
@testable import AcornUI

/// A server of version 0.3.0, the last public one before this app. The file
/// has its routes and what a real one answered: two bots, a group, one answer.
/// Every other address gets the words it has for an address it does not know.
nonisolated final class Server030: HTTPTransport, @unchecked Sendable {
    private struct Recording: Decodable {
        struct Answer: Decodable { var status: Int; var body: JSONValue }
        var routes: [String]
        var answers: [String: Answer]
    }

    private let recording: Recording
    private let lock = NSLock()
    private var missed: [String] = []
    /// What the app asked for in vain, once each.
    var unknown: Set<String> { lock.withLock { Set(missed) } }

    init() throws {
        let tests = URL(filePath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
        recording = try JSONDecoder().decode(Recording.self, from: Data(contentsOf: tests.appending(path: "Contract/server-0.3.0.json")))
    }

    private func knows(_ call: String) -> Bool {
        let parts = call.split(separator: "/")
        return recording.routes.contains { route in
            let r = route.split(separator: "/")
            return r.count == parts.count && zip(r, parts).allSatisfy { $0.hasPrefix("{") || $0 == $1 }
        }
    }

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        let url = request.url!, method = request.httpMethod ?? "GET", call = "\(method) \(url.path)"
        func answer(_ status: Int, _ body: String) -> (Data, HTTPURLResponse) {
            (Data(body.utf8), HTTPURLResponse(url: url, statusCode: status, httpVersion: nil, headerFields: nil)!)
        }
        guard knows(call) else {
            lock.withLock { missed.append(call) }
            return answer(404, #"{"error":{"code":"not_found","message":"There is no such API endpoint.","hint":"Update the app or the server so both speak the same protocol."}}"#)
        }
        // Known addresses that take a new meaning today.
        if call == "GET /api/channels/slack-manifest" { return answer(404, #"{"error":{"code":"not_found","message":"This channel does not exist.","hint":"Reload the list of channels."}}"#) }
        if call == "GET /api/files/search", url.query()?.contains("root=all") == true {
            return answer(400, #"{"error":{"code":"invalid_input","message":"Root must be \"shared\" or \"bot:<id>\".","hint":"Check the fields and try again."}}"#)
        }
        if method == "POST", url.path == "/api/devices/pairing-code" { return answer(200, #"{"code":"312691","expiresAt":"2026-12-26T00:44:48.772Z"}"#) }
        guard method == "GET", let a = recording.answers[url.path] else { return answer(500, #"{"error":{"code":"internal","message":"Not recorded: \#(call)"}}"#) }
        return answer(a.status, String(decoding: try JSONEncoder().encode(a.body), as: UTF8.self))
    }
}

@MainActor
@Suite("With server 0.3.0")
struct OlderServerTests {
    private func start() async throws -> (AcornStore, Server030) {
        let server = try Server030()
        let store = AcornStore(account: Fixtures.account, transport: server)
        await store.refreshAll()
        return (store, server)
    }

    @Test func theAppStartsWithoutAWord() async throws {
        let (store, server) = try await start()
        #expect(store.lastError == nil, "\(store.lastError?.message ?? "")")
        #expect(server.unknown.isEmpty)
        #expect(store.hasLoaded && Set(store.bots.map(\.name)) == ["Pip", "Fern"] && store.groups.map(\.name) == ["House"])
        #expect(store.serverInfo?.version == "0.3.0" && !store.brains.agents.isEmpty)

        // The connection comes: this server names no rights, and has no list of addresses.
        let hello = #"{"deviceId":"\#(store.deviceId)","serverTime":"2026-12-26T00:36:20Z","eventSeq":9,"bootId":"b"}"#
        store.apply(.hello(try AcornJSON.decoder.decode(HelloEvent.self, from: Data(hello.utf8))))
        await store.refreshAddresses()
        #expect(store.lastError == nil && server.unknown == ["GET /api/addresses"])
        #expect(store.allAddresses == [Fixtures.account.serverURL] && !store.addresses.proves)
        #expect(store.maySetUp && store.mayApprove && Feature.allCases.allSatisfy(store.has))

        let app = AppModel(store: store)
        let pip = try #require(store.bot("pip"))
        app.open(bot: pip.id)
        let chat = store.thread(for: pip)
        await chat.loadInitial()
        #expect(chat.items.map(\.kind) == [.userMessage, .assistantMessage, .turnSummary] && store.lastError == nil)
        #expect(app.currentChat?.id == pip.id)
    }

    /// Everything that came after 0.3.0 says the same, whatever part of the app asks.
    @Test func whatItDoesNotHaveIsOneError() async throws {
        let (store, server) = try await start()
        let api = store.api, bot = try #require(store.bot("pip")).id
        let rule = ApprovalRuleInput(botId: bot, match: RuleMatch(), action: .allow, description: "x")
        let asks: [(String, @MainActor () async throws -> Void)] = [
            ("calendars", { _ = try await api.calendars() }),
            ("limits", { try await store.loadBotLimits() }),
            ("prices", { _ = try await store.priceSettings() }),
            ("spending limit", { try await store.setSpendingLimit(5) }),
            ("checks", { _ = try await api.checkServer() }),
            ("update", { _ = try await api.serverUpdate() }),
            ("log", { _ = try await api.detailedLog() }),
            ("idle devices", { _ = try await api.deviceSettings() }),
            ("ntfy", { _ = try await api.ntfy() }),
            ("copies", { _ = try await api.offsiteCopies() }),
            ("week", { _ = try await api.routineWeek() }),
            ("share a bot", { _ = try await api.botShare(bot) }),
            ("import a bot", { _ = try await api.openBotFile(Data()) }),
            ("import a skill", { _ = try await api.openSkillImport(url: "https://example.com") }),
            ("import memories", { _ = try await api.readMemoryImport("I like tea", bot: nil) }),
            ("export a chat", { _ = try await api.exportChat(thread: "t", ChatExportOptions()) }),
            ("new folder", { _ = try await api.newFolder(root: .shared, path: "/a") }),
            ("move files", { _ = try await api.moveFiles(root: .shared, [FileMove(from: "/a", to: "/b")]) }),
            ("rule preview", { _ = try await api.previewRule(rule) }),
            ("rule suggestions", { _ = try await api.ruleSuggestions() }),
            ("pause a meeting", { try await store.meetings.pause("m") }),
            ("files of all bots", { _ = try await api.findFiles("a", limit: 5) }),
            ("memories of all bots", { _ = try await api.findMemories("a", limit: 5) }),
            ("Slack", { _ = try await api.slackManifest(botId: bot) }),
            ("some websites", { try await store.setInternet(.sites, bot: bot) }),
            ("a limited device", { _ = try await api.createPairingCode(rights: .chat) }),
            ("limit a device", { try await store.setRights(.chat, of: try #require(try await api.devices().first)) }),
            ("another address", { try await store.addAddress("http://100.101.2.3:7777") }),
        ]
        for (name, ask) in asks {
            await #expect(throws: AcornError.olderServer, "\(name)") { try await ask() }
        }
        #expect(!server.unknown.isEmpty)
        // What it can do goes on: a code for a device that may do everything.
        #expect(try await api.createPairingCode(rights: .all).code == "312691")
    }
}

#if os(macOS)
/// The pages of the app with that server, read as VoiceOver reads them.
@MainActor
@Suite("Pictures with server 0.3.0", .serialized, .pictures)
struct OlderServerPictures {
    /// A page, and whether something on it needs what the server does not have.
    struct Page {
        var name: String
        var isOlder: Bool
        var view: @MainActor (AppModel) -> AnyView
    }

    private static func section(_ s: SettingsSection, _ isOlder: Bool = false) -> Page {
        Page(name: s.rawValue, isOlder: isOlder) { _ in AnyView(NavigationStack { SettingsSectionView(s) }) }
    }
    private static func library(_ p: LibraryPage, _ isOlder: Bool = false) -> Page {
        Page(name: p.rawValue, isOlder: isOlder) { _ in AnyView(LibraryPageView(page: p)) }
    }
    private static func bot(_ s: BotSettingsSection, _ isOlder: Bool = false) -> Page {
        Page(name: "bot-" + s.rawValue, isOlder: isOlder) { AnyView(BotSettingsView(botId: $0.store!.bot("pip")!.id, section: s)) }
    }

    static let pages: [Page] = [
        Page(name: "chat", isOlder: false) { app in
            app.open(bot: app.store!.bot("pip")!.id)
            return AnyView(FlatWindow())
        },
        Page(name: "inbox", isOlder: false) { _ in AnyView(InboxView()) },
        library(.routines), library(.meetings), library(.tasks), library(.files), library(.pages), library(.skills), library(.usage, true),
        section(.features), section(.access, true), section(.connections, true), section(.secrets), section(.agents), section(.rules),
        section(.meetings), section(.voice), section(.channels), section(.notifications), section(.ntfy, true),
        section(.server, true), section(.addresses), section(.troubleshooting), section(.devices, true), section(.limits, true), section(.backup), section(.storage), section(.deleted), section(.about),
        Page(name: "new-rule", isOlder: true) { _ in AnyView(RuleSheet()) },
        bot(.profile), bot(.brain, true), bot(.instructions), bot(.memory), bot(.access, true), bot(.permissions), bot(.routines), bot(.chief),
    ]

    @Test func aPageHasItsContentOrSaysWhy() async throws {
        for page in Self.pages { try await check(page) }
    }

    private func check(_ page: Page) async throws {
        let store = AcornStore(account: Fixtures.account, transport: try Server030())
        await store.refreshAll()
        let app = AppModel(store: store)
        app.showsInspector = false
        VoiceOverTree.wake()
        let size = CGSize(width: 900, height: 1600)
        let window = Steady.window(page.view(app).environment(app).environment(store), size: size, dark: false)
        defer { window.contentView = nil }
        func words() -> [String] { VoiceOverTree.elements(of: window).map { [$0.label, $0.value].filter { !$0.isEmpty }.joined(separator: ": ") }.filter { !$0.isEmpty } }
        func isLoading() -> Bool { VoiceOverTree.elements(of: window).contains { $0.label == "Loading" || $0.role == NSAccessibility.Role.busyIndicator.rawValue || $0.role == NSAccessibility.Role.progressIndicator.rawValue } }
        _ = words()
        await Snapshot.spin(1)
        // Nothing turns forever.
        try await until("\(page.name) has loaded") { !isLoading() }
        let shown = words()
        let out = try Snapshot.output("server-0.3.0")
        try FileManager.default.createDirectory(at: out, withIntermediateDirectories: true)
        try (shown + ["", "error: \(store.lastError?.message ?? "none")"]).joined(separator: "\n").write(to: out.appendingPathComponent(page.name + ".txt"), atomically: true, encoding: .utf8)
        let host = try #require(window.contentView), rep = try #require(host.bitmapImageRepForCachingDisplay(in: host.bounds))
        host.cacheDisplay(in: host.bounds, to: rep)
        try Snapshot.save(#require(rep.cgImage), as: "server-0.3.0/" + page.name)
        #expect(shown.count >= 3, "\(page.name): \(shown)")
        let says = store.lastError == .olderServer || shown.contains { $0.contains(AcornError.olderServer.message) }
        #expect(says == page.isOlder, "\(page.name): \(shown)")
        // No other fault hides beside it.
        #expect(store.lastError == nil || store.lastError == .olderServer, "\(page.name): \(store.lastError?.message ?? "")")
        #expect(!shown.contains { $0.contains("Not recorded") }, "\(page.name): \(shown)")
    }
}
#endif
