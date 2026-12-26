import AcornFixtures
import Foundation
import Testing
@testable import AcornKit

/// Rare moments the app must come back from by itself, and what it must not claim in them.
@Suite("Recovery from faults", .timeLimit(.minutes(1)))
@MainActor
struct RecoveryFromFaultsTests {
    private func store(_ server: any HTTPTransport) -> AcornStore {
        AcornStore(account: ServerAccount(serverURL: URL(string: "http://\(UUID().uuidString.lowercased()).example:7777")!, token: "t", deviceId: "d", serverName: "box"), transport: server)
    }

    // MARK: Addresses

    /// The host of an IPv6 address has brackets in one place and none in another.
    @Test func aServerPairedByIPv6IsAlsoReachedElsewhere() async throws {
        let six = URL(string: "http://[fd7a:115c::1]:7777")!, web = ServerRouteTests.web
        let net = ServerRouteTests.Net([six: .stranger, web: .mine])
        var account = ServerAccount(serverURL: six, token: "acd_test", deviceId: "dev", serverName: "Oak")
        account.addresses = ServerAddresses(told: [web], proves: true)
        let api = APIClient(account: account, transport: net)
        try await api.send(.get, "/api/x")
        #expect(net.told == [web])

        // And the other way round.
        account = ServerAccount(serverURL: web, token: "acd_test", deviceId: "dev", serverName: "Oak")
        account.addresses = ServerAddresses(told: [six], proves: true)
        let back = ServerRouteTests.Net([six: .mine])
        try await APIClient(account: account, transport: back).send(.get, "/api/x")
        #expect(back.told == [six])
    }

    /// A sign-in page in front of something else says 401, too.
    @Test func onlyAcornSaysThatADeviceIsSignedOut() async {
        let page = ScriptedServer()
        page.on("POST /api/prove", 401, "<html>Sign in</html>")
        let route = ServerRoute(account: Fixtures.account, transport: page)
        await #expect(throws: ServerRoute.stranger) { try await route.prove(Fixtures.serverURL) }
    }

    /// Another Acorn said "signed out" while the user's own was away.
    @Test func aRefusedConnectionComesBack() async throws {
        let server = try EventStreamTests.SocketServer(says: [EventStreamTests.hello], answersPings: true)
        defer { server.stop() }
        let url = URL(string: "http://127.0.0.1:\(await server.start())")!
        let net = ServerRouteTests.Net([url: .signedOut])
        var account = ServerAccount(serverURL: url, token: "acd_test", deviceId: "dev", serverName: "Oak")
        account.addresses = ServerAddresses(proves: true)
        let stream = EventStream(api: APIClient(account: account, transport: net))
        defer { stream.stop() }
        let (states, continuation) = AsyncStream<StreamState>.makeStream()
        stream.onStateChange = { continuation.yield($0) }
        stream.start()
        var seen: [StreamState] = []
        for await state in states {
            seen.append(state)
            if state == .unauthorized { net.set([url: .mine]) }
            if state == .connected { break }
        }
        #expect(seen.suffix(2) == [.unauthorized, .connected])
    }

    // MARK: A store that ends

    @Test func aStoppedStoreKeepsNothingMore() async {
        let server = FaultTests.Uneven("/api/bots"), store = store(server)
        var kept = 0
        store.onRefreshed = { kept += 1 }
        let reading = Task { await store.refreshAll() }
        await server.wasAsked()
        store.stop()
        server.letGo()
        await reading.value
        #expect(kept == 0)
    }

    @Test func aStoppedStoreHasSavedItsThreads() async throws {
        let folder = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: folder) }
        let store = store(FixtureTransport())
        store.threadCacheDirectory = folder
        await store.refreshAll()
        let thread = store.thread(for: try #require(store.bot("scout")))
        await thread.loadInitial()
        let new = Item(id: "new", threadId: thread.threadId, seq: thread.lastSeq + 1, kind: .botMessage, author: Author(type: .bot), createdAt: testNow, status: .done, text: "x")
        store.apply(.itemCreated(new))
        store.stop()
        let next = self.store(FixtureTransport())
        next.threadCacheDirectory = folder
        #expect(next.thread(for: try #require(store.bot("scout"))).item("new") != nil)
    }

    /// The folder is gone, or belongs to a new sign-in, while a file is still on its way.
    @Test func aStoppedStoreWritesNoMessageAndNoDraft() async throws {
        let folder = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: folder) }
        let server = FaultTests.Uneven("/api/uploads", says: #"{"id":"f","name":"a.txt","mimeType":"text/plain","size":1,"url":"/api/uploads/f"}"#), store = store(server)
        store.outboxDirectory = folder.appendingPathComponent(Outbox.folderName)
        await store.refreshAll()
        let thread = store.thread(for: try #require(store.bot("scout")))
        let file = try store.outbox.add(name: "a.txt", mimeType: "text/plain", data: Data("x".utf8))
        try thread.post(MessageDraft(files: [file]))
        await server.wasAsked()
        let upload = Task { try await store.outbox.upload(file) }
        store.stop()
        try FileManager.default.removeItem(at: folder)
        server.letGo()
        _ = await upload.result
        thread.draft = MessageDraft(text: "x")
        thread.draft = MessageDraft()
        #expect(!FileManager.default.fileExists(atPath: folder.path))
    }

    // MARK: Answers

    /// The answer was made before the event came, and arrives after it.
    @Test func aLateListOfAccountsDoesNotUndoAnEvent() async throws {
        var server = FaultTests.Uneven("/api/calendars"), store = store(server)
        let calendars = try AcornJSON.decoder.decode(CalendarOverview.self, from: Data(CalendarAccountTests.overview.utf8))
        var reading = Task { [store] in await store.refreshCalendars() }
        await server.wasAsked()
        store.apply(.calendarsUpdated(calendars))
        server.letGo()
        await reading.value
        #expect(store.calendarAccounts == calendars)

        // The sheet for one account reads them in its own way.
        server = FaultTests.Uneven("/api/calendars")
        store = self.store(server)
        reading = Task { [store] in try? await store.loadCalendars() }
        await server.wasAsked()
        store.apply(.calendarsUpdated(calendars))
        server.letGo()
        await reading.value
        #expect(store.calendarAccounts == calendars)

        server = FaultTests.Uneven("/api/mail")
        store = self.store(server)
        let mail = try AcornJSON.decoder.decode(MailOverview.self, from: Data(#"{"accounts":[\#(MailAccountTests.account)]}"#.utf8))
        reading = Task { [store] in try? await store.refreshMail() }
        await server.wasAsked()
        store.apply(.mailUpdated(mail))
        server.letGo()
        await reading.value
        #expect(store.mail == mail)
    }

    @Test func skillsKeepTheirOrderWhenOneIsAdded() async throws {
        let server = ScriptedServer()
        func skill(_ n: String) -> String { #"{"name":"\#(n)","description":""}"# }
        server.on("GET /api/skills", 200, "[\(skill("report-10")),\(skill("report-2"))]")
        server.on("POST /api/skills", 201, skill("report-3"))
        let store = store(server)
        await store.refreshSkills()
        try await store.addSkill(SkillInput(content: "x"))
        #expect(store.skills.map(\.name) == ["report-2", "report-3", "report-10"])
    }

    @Test func filesThatCouldNotBeReadAreAskedForAgain() async {
        let server = ScriptedServer(), store = store(server)
        server.on("GET /api/files", 200, #"[{"name":"a.txt","path":"/a.txt","isDir":false,"size":1}]"#)
        server.offline = true
        #expect(await store.indexedFiles(root: .shared).isEmpty)
        server.offline = false
        #expect(await store.indexedFiles(root: .shared).map(\.name) == ["a.txt"])
    }

    /// Sign-ins live in the memory of the server.
    @Test func aSignInTheServerHasForgottenHasFailed() async throws {
        let server = ScriptedServer(), store = store(server)
        server.on("POST /api/agents/a/login", 200, #"{"id":"f1","agentId":"a","state":"waiting_user"}"#)
        server.on("GET /api/login-flows/f1", fails: .cannotConnectToHost)
        server.on("GET /api/login-flows/f1", 404, #"{"error":{"code":"login_not_found","message":"This sign-in does not exist or has expired."}}"#)
        let flow = try await store.startLogin(agentId: "a")
        await store.followLogin(flow.id)
        #expect(store.loginFlows["f1"]?.state == .failed)
        #expect(store.loginFlows["f1"]?.message == "This sign-in does not exist or has expired.")
        #expect(server.calls.count == 3)
    }

    @Test func aCatalogThatDidNotComeIsSaid() async {
        let server = ScriptedServer(), store = store(server)
        server.on("GET /api/connections", 200, "[]")
        server.on("GET /api/connection-catalog", 500, #"{"error":{"code":"x","message":"No catalog."}}"#)
        await store.refreshConnections()
        #expect(store.lastError?.message == "No catalog.")
    }

    @Test func oneCheckThatCannotBeReadDoesNotHideTheOthers() async throws {
        let server = ScriptedServer(), api = store(server).api
        server.on("GET /api/doctor", 200, #"{"checks":[{"name":"no id"},{"id":"disk","name":"Disk","state":"ok"}]}"#)
        server.on("GET /api/doctor", 200, "{}")
        #expect(try await api.checkServer().map(\.id) == ["disk"])
        // Nothing checked is not "all is well".
        await #expect(throws: AcornError.self) { try await api.checkServer() }
    }

    @Test func aLimitedDeviceForgetsTheAccountsOfTheUser() async throws {
        let store = store(FixtureTransport())
        defer { UserDefaults.standard.removeObject(forKey: AcornStore.rightsKey(store.account.id)) }
        await store.refreshChannels()
        await store.refreshCalendars()
        await store.refreshDevices()
        try await store.refreshBackups()
        store.agentSettings = AgentSettings()
        #expect(!store.channels.isEmpty && store.calendarAccounts != nil && !store.devices.isEmpty && store.backups != nil)
        store.take(rights: .chat)
        #expect(store.channels.isEmpty && store.calendarAccounts == nil && store.devices.isEmpty && store.backups == nil && store.agentSettings == nil)
    }

    @Test func theTimeZoneIsToldAgainAfterItFailed() async throws {
        let server = ScriptedServer(), store = store(server), call = "PATCH /api/devices/me"
        server.on(call, fails: .notConnectedToInternet)
        server.on(call, 200, #"{"id":"d","name":"x","platform":"macos","createdAt":"2026-01-01T00:00:00Z"}"#)
        func told() -> Int { server.calls.filter { $0 == call }.count }
        store.connected(isReconnect: false)
        try await until("the first try") { told() == 1 }
        store.connected(isReconnect: false)
        try await until("the second try") { told() == 2 }
        let sent = try AcornJSON.decoder.decode([String: String].self, from: #require(server.bodies.last))
        #expect(sent == ["timezone": TimeZone.current.identifier])
    }
}
