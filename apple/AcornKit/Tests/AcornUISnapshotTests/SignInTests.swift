import Foundation
import Testing
import UserNotifications
@testable import AcornKit
@testable import AcornUI
import AcornFixtures

@Suite("Sign-in")
struct SignInTests {
    nonisolated final class Closed: CredentialStore, @unchecked Sendable {
        let inner: InMemoryCredentialStore
        var isOpen = false
        init(_ accounts: [ServerAccount]) { inner = InMemoryCredentialStore(accounts) }
        func readAccounts() throws -> [ServerAccount] {
            guard isOpen else { throw AcornError(code: "keychain_-25308", message: "Couldn't read the sign-in from the keychain.") }
            return inner.loadAccounts()
        }
        func saveAccounts(_ accounts: [ServerAccount]) throws {
            guard isOpen else { throw AcornError(code: "keychain_-25308", message: "Couldn't save the server sign-in to the keychain.") }
            try inner.saveAccounts(accounts)
        }
    }

    @Test func aPairLinkFillsTheWayIn() {
        let app = AppModel(credentials: InMemoryCredentialStore([]), transport: FixtureTransport())
        #expect(app.isOnboarding)
        app.handle(url: URL(string: "acorn://pair?url=http%3A%2F%2Fhome-server%3A7777&code=123456")!)
        #expect(app.onboarding.code == "123456")
        #expect(app.onboarding.serverText.contains("home-server"))
        #expect(app.onboarding.step == .connect)
    }

    @Test func aSavedServerOpensAtOnce() {
        let app = AppModel(credentials: InMemoryCredentialStore([Fixtures.account]), transport: FixtureTransport())
        #expect(!app.isOnboarding)
        #expect(app.store?.account == Fixtures.account)
        app.store?.stop()
    }

    @Test func aClosedKeychainIsNoEmptyOne() {
        let keychain = Closed([Fixtures.account])
        let app = AppModel(credentials: keychain, transport: FixtureTransport())
        #expect(app.signInProblem != nil && !app.isOnboarding && app.store == nil)
        let shared = InMemoryCredentialStore([Fixtures.account])
        let hub = SystemHub(space: SharedSpace(root: FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)), shared: shared,
                            authenticator: FakeAuthenticator(), transport: FixtureTransport())
        hub.start(app: app, covers: false)
        #expect(shared.loadAccounts() == [Fixtures.account])
        keychain.isOpen = true
        app.readSignIn()
        #expect(app.signInProblem == nil && app.accounts == [Fixtures.account] && app.store != nil)
        app.store?.stop()
        #expect(keychain.inner.loadAccounts() == [Fixtures.account])
    }

    @Test func signingOutNeedsTheKeychain() throws {
        let keychain = Closed([Fixtures.account])
        keychain.isOpen = true
        let app = AppModel(credentials: keychain, transport: FixtureTransport())
        defer { app.store?.stop() }
        keychain.isOpen = false
        #expect(throws: AcornError.self) { try app.signOut(Fixtures.account) }
        #expect(app.accounts == [Fixtures.account] && app.store != nil && !app.isOnboarding)
        keychain.isOpen = true
        try app.signOut(Fixtures.account)
        #expect(app.accounts.isEmpty && app.store == nil && app.isOnboarding && keychain.inner.loadAccounts().isEmpty)
    }

    @Test func unsentMessagesFollowTheNewSignIn() async throws {
        let server = URL(string: "http://\(UUID().uuidString.lowercased()).example:7777")!
        let old = ServerAccount(serverURL: server, token: "old", deviceId: "dev_old", serverName: "box")
        let pairs = ScriptedServer(otherwise: FixtureTransport()), info = String(decoding: Fixtures.data("info"), as: UTF8.self)
        pairs.on("POST /api/pair", 200, #"{"token":"new","device":{"id":"dev_new","name":"Mac","platform":"macos","createdAt":"2026-12-22T10:00:00Z"},"server":\#(info)}"#)
        let app = AppModel(credentials: InMemoryCredentialStore([old]), transport: pairs)
        let folder = try #require(SnapshotCache.outboxDirectory(for: old))
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        try Data("bytes".utf8).write(to: folder.appendingPathComponent("kept.txt"))
        _ = try await app.pair(server: server, code: "1234")
        let new = try #require(app.store?.account)
        defer { try? app.signOut(new) }
        #expect(new.deviceId == "dev_new" && app.accounts == [new])
        let moved = try #require(SnapshotCache.outboxDirectory(for: new)).appendingPathComponent("kept.txt")
        #expect(FileManager.default.fileExists(atPath: moved.path))
        #expect(!FileManager.default.fileExists(atPath: folder.path))
    }

    @Test func unsentMessagesThatCannotMoveStayOnTheDisk() throws {
        let server = URL(string: "http://\(UUID().uuidString.lowercased()).example:7777")!
        let old = ServerAccount(serverURL: server, token: "old", deviceId: "dev_old", serverName: "box")
        let new = ServerAccount(serverURL: server, token: "new", deviceId: "dev_new", serverName: "box")
        defer { for a in [old, new] { SnapshotCache.remove(for: a) } }
        for a in [old, new] {
            let folder = try #require(SnapshotCache.outboxDirectory(for: a))
            try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
            try Data(a.token.utf8).write(to: folder.appendingPathComponent("kept.txt"))
        }
        SnapshotCache.move(from: old, to: new)
        let kept = try #require(SnapshotCache.outboxDirectory(for: old)).appendingPathComponent("kept.txt")
        #expect(try String(contentsOf: kept, encoding: .utf8) == "old")
    }

    @Test func anUploadAsksOnlyForWhatIsThere() {
        let urls = ["a.txt", "b.txt"].map { URL(fileURLWithPath: "/tmp/\($0)") }
        var u = FileUpload(urls: urls, root: .shared, path: "/notes")
        #expect(u.target(of: urls[0]) == "/notes/a.txt")
        u.taken = ["b.txt"]
        #expect(u.question == "Replace “b.txt”?" && u.withoutTaken.urls == [urls[0]])
        #expect(FileUpload(urls: urls, root: .shared, path: "/").target(of: urls[0]) == "/a.txt")
    }

    @Test func aFolderIsNamedAndNotSkippedInSilence() async {
        await #expect(throws: AcornError.self) { try await FileUpload.read(FileManager.default.temporaryDirectory) }
    }

    @Test func aSheetClosesOnlyWhenSaved() async throws {
        let saver = SheetSaver()
        var closed = 0, fails = true
        func save() async throws {
            saver.save(then: { closed += 1 }) { if fails { throw AcornError(code: "x", message: "No.") } }
            try await until("the save has ended") { !saver.isSaving }
        }
        try await save()
        #expect(closed == 0 && saver.error?.message == "No.")
        fails = false
        try await save()
        #expect(closed == 1 && saver.error == nil)
    }
}

@Suite("Answers to notifications", .timeLimit(.minutes(1)))
struct NotificationAnswerTests {
    nonisolated final class Box: HTTPTransport, @unchecked Sendable {
        private let lock = NSLock()
        private var asked: [String] = []
        let status: Int
        init(status: Int = 200) { self.status = status }
        var decided: [String] { lock.withLock { asked } }

        func send(_ r: URLRequest) async throws -> (Data, HTTPURLResponse) {
            guard r.httpMethod == "POST", r.url!.path.hasPrefix("/api/approvals/") else { return try await FixtureTransport().send(r) }
            lock.withLock { asked.append(r.url!.host()! + " " + (r.value(forHTTPHeaderField: "Authorization") ?? "")) }
            let body = status == 200 ? "{}" : #"{"error":{"code":"x","message":"No."}}"#
            return (Data(body.utf8), HTTPURLResponse(url: r.url!, statusCode: status, httpVersion: nil, headerFields: nil)!)
        }
    }

    private func account(_ name: String) -> ServerAccount {
        ServerAccount(serverURL: URL(string: "http://\(name)-\(UUID().uuidString.lowercased()).example:7777")!, token: name, deviceId: "d", serverName: name)
    }

    private func start(_ server: Box) -> (AppModel, LocalNotifier, one: ServerAccount, two: ServerAccount) {
        let one = account("one"), two = account("two")
        let app = AppModel(credentials: InMemoryCredentialStore([one, two]), transport: server)
        app.activate(one)
        return (app, LocalNotifier(app: app), one, two)
    }

    private func finish(_ app: AppModel) {
        app.store?.stop()
        for a in app.accounts { SnapshotCache.remove(for: a) }
    }

    @Test func allowOnceReachesTheServerThatAsked() async {
        let server = Box(), (app, notifier, one, two) = start(server)
        defer { finish(app) }
        await notifier.respond(to: .init(link: nil, approvalId: "a1", canAllow: true, account: two.id), action: LocalNotifier.allowAction)
        #expect(server.decided == [two.serverURL.host()! + " Bearer two"])
        #expect(app.store?.account == one)
    }

    @Test func anAllowFromBeforeTheLockOpensTheAppAndDecidesNothing() async {
        var risky = AppLockSettings()
        risky.confirmsRisky = true
        for lock in [AppLockSettings(isOn: true), risky] {
            let server = Box(), (app, notifier, one, _) = start(server)
            defer { finish(app) }
            let space = SharedSpace(root: FileManager.default.temporaryDirectory.appendingPathComponent("acorn-answer-\(UUID().uuidString)"))
            space.writeSettingsFromApp(SharedSettings(lock: lock))
            let hub = SystemHub(space: space, shared: nil, authenticator: FakeAuthenticator(), transport: FixtureTransport())
            hub.start(app: app, covers: false)
            var opened: [URL] = []
            notifier.openLink = { opened.append($0) }
            await notifier.respond(to: .init(link: DeepLink.inbox.url, approvalId: "not-loaded", canAllow: true, account: one.id), action: LocalNotifier.allowAction)
            #expect(server.decided.isEmpty && opened == [DeepLink.inbox.url])
            withExtendedLifetime(hub) {}
        }
    }

    @Test func withTheLockOnANotificationHasNoAnswerButtons() {
        var alert = LocalAlert(id: "n", kind: .approval, botId: "b", title: "Pip", body: "x", link: .inbox, approvalId: "a1")
        alert.canAllow = true
        for hides in [true, false] {
            #expect(LocalNotifier.answerButtons(for: alert, lock: AppLockSettings(isOn: true, hidesContent: hides), mayApprove: true) == nil)
        }
        #expect(LocalNotifier.answerButtons(for: alert, lock: AppLockSettings(), mayApprove: true) == LocalNotifier.approvalCategory)
        #expect(LocalNotifier.answerButtons(for: alert, lock: AppLockSettings(), mayApprove: false) == nil)
        #expect(LocalNotifier.answerButtons(for: alert, lock: AppLockSettings(), mayApprove: true, isTextHuge: true) == LocalNotifier.openToAllowCategory)
    }

    @Test func anAnswerThatFailedShowsWhereAndWhy() async {
        let server = Box(status: 500), (app, notifier, _, two) = start(server)
        defer { finish(app) }
        await notifier.respond(to: .init(link: nil, approvalId: "a1", account: two.id), action: LocalNotifier.denyAction)
        #expect(app.store?.account == two && app.store?.lastError?.message == "No.")
    }

    @Test func aClickOpensItsOwnServer() async {
        let (app, notifier, _, two) = start(Box())
        defer { finish(app) }
        let old = two.serverURL.absoluteString + "#older"
        await notifier.respond(to: .init(link: DeepLink.meetings.url, account: old), action: UNNotificationDefaultActionIdentifier)
        #expect(app.store?.account == two && app.selection == .library(.meetings))
    }

    @Test func theSystemHearsOnTheMainThreadThatAClickIsDone() async {
        for action in [UNNotificationDefaultActionIdentifier, LocalNotifier.denyAction, UNNotificationDismissActionIdentifier] {
            let server = Box(), (app, notifier, _, two) = start(server)
            defer { finish(app) }
            let note = NotificationNote(link: DeepLink.meetings.url, approvalId: "a1", account: two.id)
            let onMain = await withCheckedContinuation { heard in
                DispatchQueue.global().async { notifier.take(note, action: action) { heard.resume(returning: Thread.isMainThread) } }
            }
            #expect(onMain, "\(action)")
            #expect((app.selection == .library(.meetings)) == (action == UNNotificationDefaultActionIdentifier), "\(action)")
            #expect(server.decided.count == (action == LocalNotifier.denyAction ? 1 : 0), "\(action)")
        }
    }

    @Test func aServerThatWasForgottenIsNamedAsTheReason() async {
        let server = Box(), (app, notifier, one, _) = start(server)
        defer { finish(app) }
        app.selection = .library(.files)
        await notifier.respond(to: .init(link: DeepLink.bot("b").url, approvalId: "a1", canAllow: true, account: "http://gone#d"), action: LocalNotifier.allowAction)
        #expect(server.decided.isEmpty && app.store?.account == one && app.selection == .inbox && app.notice != nil)
    }

    nonisolated final class Mailbox: HTTPTransport, @unchecked Sendable {
        let status: Int
        private let lock = NSLock()
        private var sent: [(path: String, body: [String: Any])] = []
        init(status: Int = 200) { self.status = status }
        var posts: [(path: String, body: [String: Any])] { lock.withLock { sent } }

        func send(_ r: URLRequest) async throws -> (Data, HTTPURLResponse) {
            guard r.httpMethod == "POST", r.url!.path.hasPrefix("/api/approvals/") || r.url!.path.hasSuffix("/messages") else { return try await FixtureTransport().send(r) }
            let body = try r.httpBody.flatMap { try JSONSerialization.jsonObject(with: $0) as? [String: Any] } ?? [:]
            lock.withLock { sent.append((r.url!.path, body)) }
            let item = #"{"id":"i","threadId":"t","seq":1,"kind":"user_message","author":{"type":"user"},"createdAt":"2026-12-18T12:00:00Z","updatedAt":"2026-12-18T12:00:00Z","status":"done","text":"x"}"#
            return (Data((status == 200 ? item : #"{"error":{"code":"already_decided","message":"Too late."}}"#).utf8),
                    HTTPURLResponse(url: r.url!, statusCode: status, httpVersion: nil, headerFields: nil)!)
        }
    }

    private func replying(_ server: Mailbox) -> (AppModel, LocalNotifier, two: ServerAccount) {
        let one = account("one"), two = account("two")
        let app = AppModel(credentials: InMemoryCredentialStore([one, two]), transport: server)
        app.activate(one)
        return (app, LocalNotifier(app: app), two)
    }

    @Test func aReplyAnswersTheQuestionOrWritesToTheChat() async {
        let server = Mailbox(), (app, notifier, two) = replying(server)
        defer { finish(app) }
        await notifier.respond(to: .init(link: nil, account: two.id, reply: AlertReply(threadId: "t", questionId: "q")), action: LocalNotifier.replyAction, text: " The blue one ")
        await notifier.respond(to: .init(link: nil, account: two.id, reply: AlertReply(threadId: "t", groupItemId: "i9")), action: LocalNotifier.replyAction, text: "Thanks")
        #expect(server.posts.map(\.path) == ["/api/approvals/q", "/api/threads/t/messages"])
        #expect(server.posts.first?.body["note"] as? String == "The blue one" && server.posts.first?.body["decision"] as? String == "allow_once")
        #expect(server.posts.last?.body["text"] as? String == "Thanks" && (server.posts.last?.body["replyTo"] as? [String: Any])?["itemId"] as? String == "i9")
    }

    @Test func aReplyNeverDecidesAnApproval() async {
        let server = Mailbox(), (app, notifier, two) = replying(server)
        defer { finish(app) }
        for note in [NotificationNote(link: nil, approvalId: "a1", account: two.id),
                     NotificationNote(link: nil, approvalId: "a1", account: two.id, reply: AlertReply(threadId: "t", questionId: "a1"))] {
            await notifier.respond(to: note, action: LocalNotifier.replyAction, text: "yes, allow it")
        }
        await notifier.respond(to: .init(link: nil, account: two.id, reply: AlertReply(threadId: "t", questionId: "q")), action: LocalNotifier.replyAction, text: "  ")
        #expect(server.posts.isEmpty)
        var alert = LocalAlert(id: "n", kind: .approval, botId: "b", title: "Pip", body: "x", link: .inbox, approvalId: "a1", reply: AlertReply(threadId: "t"))
        #expect(LocalNotifier.replyField(for: alert, lock: nil, mayApprove: true) == nil)
        alert.approvalId = nil
        #expect(LocalNotifier.replyField(for: alert, lock: nil, mayApprove: false) == LocalNotifier.replyCategoryId)
        #expect(LocalNotifier.replyField(for: alert, lock: AppLockSettings(isOn: true), mayApprove: true) == nil)
        alert.reply?.questionId = "q"
        #expect(LocalNotifier.replyField(for: alert, lock: nil, mayApprove: false) == nil)
    }

    @Test func aReplyThatCameTooLateIsNotLostInSilence() async {
        let server = Mailbox(status: 409), (app, notifier, two) = replying(server)
        defer { finish(app) }
        var told: [String] = []
        notifier.deliver = { told.append($0.content.title + "|" + $0.content.body) }
        await notifier.respond(to: .init(link: nil, account: two.id, reply: AlertReply(threadId: "t", questionId: "q")), action: LocalNotifier.replyAction, text: "Blue")
        #expect(told == ["Your reply was not sent|Too late.\n“Blue”"])
    }

    @Test func aNoteSurvivesTheSystem() {
        let full = NotificationNote(link: nil, account: "a", reply: AlertReply(threadId: "t", questionId: "q", groupItemId: "i"))
        #expect(NotificationNote(full.userInfo) == full)
        for canAllow in [true, false] {
            let note = NotificationNote(link: DeepLink.inbox.url, approvalId: "a1", canAllow: canAllow, account: "a")
            #expect(NotificationNote(note.userInfo) == note)
        }
    }

    @Test func aRequestThatIsNotShownInFullIsOpenedAndNotAllowed() async {
        let server = Box(), (app, notifier, one, _) = start(server)
        defer { finish(app) }
        let alert = LocalAlert(id: "n", kind: .approval, botId: "b", title: "Pip", body: "x…", link: .inbox, approvalId: "a1")
        #expect(LocalNotifier.answerButtons(for: alert, lock: AppLockSettings(), mayApprove: true) == LocalNotifier.openToAllowCategory)
        var opened: [URL] = []
        notifier.openLink = { opened.append($0) }
        let note = NotificationNote(link: DeepLink.inbox.url, approvalId: "a1", account: one.id)
        await notifier.respond(to: note, action: LocalNotifier.allowAction)
        #expect(server.decided.isEmpty && opened == [DeepLink.inbox.url])
        await notifier.respond(to: note, action: LocalNotifier.denyAction)
        #expect(server.decided.count == 1)
    }
}

@Suite("Signing an agent in")
struct AgentSignInTests {
    nonisolated final class Server: HTTPTransport, @unchecked Sendable {
        private let lock = NSLock()
        private var asked: [String] = []
        private let gate: AsyncStream<Void>
        private let open: AsyncStream<Void>.Continuation
        init() { (gate, open) = AsyncStream.makeStream() }
        var calls: [String] { lock.withLock { asked } }
        func answer() { open.finish() }

        func send(_ r: URLRequest) async throws -> (Data, HTTPURLResponse) {
            lock.withLock { asked.append("\(r.httpMethod ?? "GET") \(r.url!.path)") }
            if r.httpMethod == "POST" { for await _ in gate {} }
            return (Data(#"{"id":"f1","agentId":"a","state":"waiting_user"}"#.utf8), HTTPURLResponse(url: r.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!)
        }
    }

    private let agent = Fixtures.decode([AgentInfo].self, "agents")[0]

    @Test func aClosedSheetEndsTheSignIn() async {
        let server = Server(), store = AcornStore(account: Fixtures.account, transport: server), signIn = AgentSignIn()
        server.answer()
        await signIn.start(agent, method: "m", store)
        #expect(signIn.flowId == "f1" && signIn.methodId == "m" && !signIn.isStarting)
        await signIn.close(store)
        #expect(server.calls.last == "DELETE /api/login-flows/f1")
    }

    @Test func anotherWayEndsTheFirstOne() async {
        let server = Server(), store = AcornStore(account: Fixtures.account, transport: server), signIn = AgentSignIn()
        server.answer()
        await signIn.start(agent, method: nil, store)
        await signIn.start(agent, method: "m", store)
        #expect(server.calls == ["POST /api/agents/\(agent.id)/login", "DELETE /api/login-flows/f1", "POST /api/agents/\(agent.id)/login"])
        #expect(signIn.flowId == "f1" && signIn.methodId == "m" && signIn.error == nil)
    }

    @Test func alsoOneTheServerWasStillStarting() async throws {
        let server = Server(), store = AcornStore(account: Fixtures.account, transport: server), signIn = AgentSignIn()
        async let started: Void = signIn.start(agent, method: nil, store)
        try await until("the server was asked") { !server.calls.isEmpty }
        #expect(signIn.isStarting)
        await signIn.close(store)
        #expect(server.calls.count == 1)
        server.answer()
        await started
        #expect(server.calls.last == "DELETE /api/login-flows/f1")
    }
}
