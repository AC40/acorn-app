import AcornKit
import SwiftUI
import Testing
@testable import AcornKit
@testable import AcornUI

/// Every request that reaches it would have left the device.
private final class Outside: HTTPTransport, @unchecked Sendable {
    private let lock = NSLock()
    private var list: [String] = []
    var requests: [String] { lock.withLock { list } }

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        lock.withLock { list.append(request.url?.absoluteString ?? "") }
        throw URLError(.notConnectedToInternet)
    }
}

@MainActor
@Suite("Demo", .serialized)
struct DemoTests {
    private let outside = Outside()

    private func started() async throws -> (AppModel, AcornStore) {
        let app = AppModel(credentials: InMemoryCredentialStore(), transport: outside)
        app.startDemo()
        let store = try #require(app.store)
        try await until("the demo is there") { store.hasLoaded && !store.isRefreshing }
        return (app, store)
    }

    @Test func everyListIsThere() async throws {
        let (app, store) = try await started()
        defer { app.leaveDemo() }
        #expect(app.isDemo && !app.isOnboarding && app.realStore == nil)
        #expect(store.lastError == nil && store.streamState == .connected)
        #expect(store.bots.count == 5 && store.approvals.count == 2 && store.pages.count == 3 && store.routines.count == 5)
        #expect(!store.notifications.isEmpty && !store.skills.isEmpty && store.serverInfo != nil)
        for bot in store.bots {
            let thread = store.thread(for: bot)
            await thread.loadInitial()
            #expect(!thread.items.isEmpty, "\(bot.name)")
            #expect(thread.items.allSatisfy { $0.createdAt < Date() }, "\(bot.name)")
            _ = try await store.api.memories(bot: bot.id)
        }
        for page in store.pages { #expect(try await store.loadPage(page.id).id == page.id) }
        await store.meetings.load()
        #expect(store.meetings.meetings.count == 2)
        let runs = try #require(store.routines.first { $0.id == "rtn_backup" })
        #expect(runs.nextRunAt.map { $0 > Date() } == true && runs.lastRunAt.map { $0 < Date() } == true)
        let week = try await store.api.routineWeek()
        #expect(!week.runs.isEmpty && week.bands.allSatisfy { $0.routineId == "rtn_health" } && week.bands.count >= 7)
        for range in UsageRange.allCases { _ = try await store.api.usage(range: range) }
        // What the pages read when they open.
        await store.refreshAgents()
        await store.loadAgentSettings()
        await store.loadTurnSettings()
        await store.loadSpending()
        await store.refreshChannels()
        await store.refreshCalendars()
        await store.refreshDevices()
        try await store.refreshMail()
        try await store.loadBotLimits()
        for bot in store.bots { try await store.refreshChief(bot.id) }
        _ = try await (store.priceSettings(), store.api.deviceSettings(), store.api.checkServer(), store.api.detailedLog(), store.api.serverUpdate())
        #expect(store.lastError == nil, "\(store.lastError?.message ?? "")")
        #expect(outside.requests.isEmpty)
    }

    @Test func aBotAnswers() async throws {
        let (app, store) = try await started()
        defer { app.leaveDemo() }
        let bot = try #require(store.bot("scout"))
        let thread = store.thread(for: bot)
        await thread.loadInitial()
        let before = thread.items.count
        try thread.post(MessageDraft(text: "Hello"))
        #expect(thread.items.count == before + 1 && thread.items.last?.text == "Hello")
        try await until("the bot has answered") { thread.items.count == before + 2 && thread.items.last?.status == .done && store.bot("scout")?.status.state == .idle }
        #expect(thread.items.last?.kind == .assistantMessage && thread.items.last?.text?.isEmpty == false)
        #expect(outside.requests.isEmpty)
    }

    @Test func anApprovalIsDecided() async throws {
        let (app, store) = try await started()
        defer { app.leaveDemo() }
        let mail = try #require(store.approvals.first { $0.id == "apr_send" })
        let thread = store.thread(for: try #require(store.bot("pip")))
        await thread.loadInitial()
        try await store.decide(mail, .allowOnce)
        try await until("the mail is sent") { thread.items.last?.text?.hasPrefix("Sent.") == true && store.bot("pip")?.status.state == .idle }
        #expect(!store.approvals.contains { $0.id == "apr_send" })
    }

    @Test func whatNeedsAServerSaysSo() async throws {
        let (app, store) = try await started()
        defer { app.leaveDemo() }
        await #expect(throws: Demo.refusal) { try await store.api.deleteBot("bot_pip") }
        // These go around the transport.
        #expect(throws: Demo.refusal) { try store.api.meetingAudioRequest("mtg_slack") }
        #expect(throws: Demo.refusal) { try store.api.needsServer() }
        // And if one were forgotten: no session knows the address.
        await #expect(throws: URLError.self) { try await URLSession.shared.data(from: Demo.account.serverURL) }
        #expect(!app.canPerform(.openWindow))
        #expect(outside.requests.isEmpty)
    }

    @Test func leavingLeavesNothing() async throws {
        let kept = Set(UserDefaults.standard.dictionaryRepresentation().keys)
        let prefs = ChatListPrefs.load()
        let (app, store) = try await started()
        _ = try store.outbox.add(name: "a.txt", mimeType: "text/plain", data: Data("a".utf8))
        app.open(bot: "bot_fern")
        app.chatPrefs.unreadOnly.toggle()
        app.leaveDemo()
        #expect(app.store == nil && !app.isDemo && !Demo.isOn && app.isOnboarding && app.onboarding.step == .connect)
        #expect(app.selection == .inbox && app.phonePath.isEmpty && app.chatPrefs == prefs)
        #expect(!FileManager.default.fileExists(atPath: store.outbox.directory.path))
        let left = Set(UserDefaults.standard.dictionaryRepresentation().keys).subtracting(kept)
        #expect(!left.contains { $0.contains("demo") || $0 == "activeAccount" }, "\(left)")
        #expect(app.canLookAround && outside.requests.isEmpty)
    }

    @Test func onlyWithoutAServer() {
        let account = ServerAccount(serverURL: URL(string: "https://acorn.example")!, token: "t", deviceId: "d", serverName: "Mine")
        let app = AppModel(store: AcornStore(account: account, transport: outside))
        app.startDemo()
        #expect(!app.canLookAround && !app.isDemo && !Demo.isOn)
        app.leaveDemo()
        #expect(app.store != nil)
    }

    @Test func itStaysSmall() throws {
        let url = try #require(DemoServer.file)
        #expect(try Data(contentsOf: url).count < 200_000)
    }

    /// In here, because `Demo.isOn` is one for the whole program: never beside the tests above.
    @Suite("Pictures of the demo", .pictures)
    struct DemoPictures {
        @Test func pictures() async throws {
            let p = Snapshot.platform
            let fresh = AppModel(credentials: InMemoryCredentialStore(), transport: Outside())
            await Snapshot.record("\(p)-demo-welcome", size: Stage.main) { OnboardingView().environment(fresh) }
            let (app, _) = try await DemoTests().started()
            defer { app.leaveDemo() }
            app.open(bot: "bot_pip")
            await Snapshot.record("\(p)-demo", size: Stage.main, settle: 1.2) { FlatRoot().environment(app) }
        }
    }
}
