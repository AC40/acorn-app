import AcornFixtures
import Foundation
import Testing
@testable import AcornKit
@testable import AcornUI

private final class CopyPlaceServer: HTTPTransport, @unchecked Sendable {
    private let lock = NSLock()
    private var status: OffsiteStatus
    private var password: String?
    private var _refusesTest = true
    private var _isAway = false
    private var _test: Test = .answers
    private var _isTesting = false
    private let readsChanges: Bool

    enum Test { case answers, stopsWhenCancelled, answersAfterCancel }

    init(_ status: OffsiteStatus, readsChanges: Bool) {
        self.status = status
        self.readsChanges = readsChanges
    }

    var refusesTest: Bool { get { lock.withLock { _refusesTest } } set { lock.withLock { _refusesTest = newValue } } }
    var goesAwayAtTest: Bool { get { lock.withLock { _isAway } } set { lock.withLock { _isAway = newValue } } }
    var test: Test { get { lock.withLock { _test } } set { lock.withLock { _test = newValue } } }
    var isTesting: Bool { lock.withLock { _isTesting } }
    var now: OffsiteStatus { lock.withLock { status } }
    var copiesPassword: String? { lock.withLock { password } }
    private var isGone = false

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        if request.url!.path.hasSuffix("/offsite/test"), test != .answers {
            lock.withLock { _isTesting = true }
            do { try await Task.sleep(for: .seconds(600)) } catch { if test == .stopsWhenCancelled { throw URLError(.cancelled) } }
        }
        let (code, body): (Int, Data) = try lock.withLock {
            if isGone { throw URLError(.cannotConnectToHost) }
            switch "\(request.httpMethod ?? "GET") \(request.url!.path)" {
            case "GET /api/backups": break
            case "PATCH /api/backups/offsite":
                guard change(try AcornJSON.decoder.decode(OffsitePatch.self, from: request.httpBody ?? Data())) else { return (400, Self.no) }
            case "POST /api/backups/offsite/test":
                isGone = _isAway
                var changes: OffsitePatch?
                if readsChanges {
                    guard let read = try? AcornJSON.decoder.decode(OffsitePatch.self, from: request.httpBody ?? Data()) else { return (400, Self.unreadable) }
                    changes = read
                }
                if _refusesTest { return (400, Self.no) }
                if let changes, !change(changes) { return (400, Self.no) }
            default: return (404, Self.no)
            }
            return (200, try overview())
        }
        return (body, HTTPURLResponse(url: request.url!, statusCode: code, httpVersion: nil, headerFields: nil)!)
    }

    private static let no = Data(#"{"error":{"code":"unreachable","message":"No answer.","hint":"Is it on?"}}"#.utf8)

    private static let unreadable = Data(#"{"error":{"code":"bad_request","message":"The request is not valid."}}"#.utf8)

    private func overview() throws -> Data {
        let json = #"{"backups":[],"settings":{"every":"daily","time":"03:30","weekday":0,"keep":7,"maxBytes":1},"used":0,"offsite":"#
        return Data(json.utf8) + (try AcornJSON.encoder.encode(status)) + Data("}".utf8)
    }

    private func change(_ p: OffsitePatch) -> Bool {
        var s = status
        s.on = p.on ?? s.on
        s.folder = p.folder ?? s.folder
        s.host = p.host ?? s.host
        s.port = p.port ?? s.port
        s.user = p.user ?? s.user
        s.signIn = p.signIn ?? s.signIn
        if (s.host, s.user, s.port) != (status.host, status.user, status.port) { s.hasLogin = false }
        if p.login != nil { s.hasLogin = true }
        if p.password != nil { s.hasPassword = true }
        if s.signIn == .key { s.publicKey = s.publicKey ?? "ssh-ed25519 AAAA" }
        let reaches = !s.host.isEmpty && !s.user.isEmpty && (s.signIn == .key || s.hasLogin)
        if s.on, !s.hasPassword || !reaches { return false }
        status = s
        password = p.password ?? password
        return true
    }
}

@MainActor
@Suite("Another place for the copies")
struct OffsiteChangeTests {
    private static func nas(_ change: (inout OffsiteStatus) -> Void = { _ in }) throws -> OffsiteStatus {
        let json = #"{"on":true,"kind":"sftp","folder":"acorn","keep":14,"host":"nas.local","port":22,"user":"backup","signIn":"password","endpoint":"","region":"","bucket":"","accessKey":"","hasPassword":true,"hasLogin":true,"state":"ok"}"#
        var s = try AcornJSON.decoder.decode(OffsiteStatus.self, from: Data(json.utf8))
        change(&s)
        return s
    }

    private static func start(_ s: OffsiteStatus, readsChanges: Bool = false) -> (CopyPlaceServer, AcornStore) {
        let server = CopyPlaceServer(s, readsChanges: readsChanges)
        return (server, AcornStore(account: Fixtures.account, transport: server))
    }

    private static func patch(_ change: (inout OffsitePatch) -> Void) -> OffsitePatch {
        var p = OffsitePatch()
        change(&p)
        return p
    }

    @Test(arguments: [false, true]) func aServerThatReadsNoChangesIsKnownWhetherItsOldPlaceWorksOrNot(refusesTest: Bool) async throws {
        let old = try Self.nas()
        for readsChanges in [false, true] {
            let (server, store) = Self.start(old, readsChanges: readsChanges)
            server.refusesTest = refusesTest
            #expect(try await store.api.offsiteTestReadsChanges() == readsChanges)
            #expect(server.now == old && store.backups == nil)
        }
    }

    @Test func aServerThatIsAwayIsNotTakenForAnOlderOne() async {
        let server = ScriptedServer(), api = AcornStore(account: Fixtures.account, transport: server).api
        server.offline = true
        let error = await #expect(throws: AcornError.self) { try await api.offsiteTestReadsChanges() }
        #expect(error?.isConnectivity == true)
    }

    @Test func thePlaceIsSentWithItsTest() async throws {
        let old = try Self.nas()
        let (server, store) = Self.start(old, readsChanges: true)
        server.refusesTest = false
        try await store.moveOffsite(from: old, to: Self.patch { $0.host = "box.local"; $0.login = "x" }, password: "a new password")
        #expect(server.now.host == "box.local" && server.now.on && server.now.hasLogin && server.copiesPassword == "a new password")
        #expect(store.backups?.offsite == server.now)
    }

    @Test func aFailedTestCostsNoSignIn() async throws {
        let old = try Self.nas()
        let (server, store) = Self.start(old, readsChanges: true)
        await #expect(throws: AcornError(code: "unreachable", message: "No answer.", hint: "Is it on?", status: 400)) {
            try await store.moveOffsite(from: old, to: Self.patch { $0.host = "box.local"; $0.login = "x" }, password: "a new password")
        }
        #expect(server.now == old && server.copiesPassword == nil)
    }

    @Test func aChangeSomewhereElseDuringTheTestIsSaidAndStays() async throws {
        let server = ScriptedServer(), store = AcornStore(account: Fixtures.account, transport: server)
        server.on("POST /api/backups/offsite/test", 409, #"{"error":{"code":"conflict","message":"It was changed during the test.","hint":"Test again."}}"#)
        await #expect(throws: AcornError(code: "conflict", message: "It was changed during the test.", hint: "Test again.", status: 409)) {
            try await store.moveOffsite(from: Self.nas(), to: Self.patch { $0.host = "box.local" }, password: nil)
        }
        #expect(server.calls == ["POST /api/backups/offsite/test"])
    }

    @Test(arguments: [false, true]) func cancelOfATestWithItsPlaceKeepsTheOldOne(answersAfterCancel: Bool) async throws {
        let old = try Self.nas()
        let (server, store) = Self.start(old, readsChanges: true)
        server.refusesTest = false
        server.test = answersAfterCancel ? .answersAfterCancel : .stopsWhenCancelled
        let steps = Task { try await store.moveOffsite(from: old, to: Self.patch { $0.folder = "other" }, password: nil) }
        try await until("the test runs") { server.isTesting }
        steps.cancel()
        await #expect(throws: AcornError.from(CancellationError())) { try await steps.value }
        #expect(server.now == old && store.backups?.offsite == old && store.lastError == nil)
    }

    @Test func aPlaceThatWorksTakesOver() async throws {
        let old = try Self.nas()
        let (server, store) = Self.start(old)
        server.refusesTest = false
        try await store.moveOffsiteOnOlderServer(from: old, to: Self.patch { $0.host = "box.local"; $0.login = "x" }, password: "a new password")
        #expect(server.now.host == "box.local" && server.now.on && server.copiesPassword == "a new password")
        #expect(store.backups?.offsite?.host == "box.local")
    }

    @Test func aPlaceThatDoesNotWorkLeavesTheOldOneAsItWas() async throws {
        for (old, new) in [(try Self.nas(), Self.patch { $0.folder = "other" }),
                           (try Self.nas { $0.signIn = .key; $0.hasLogin = false; $0.publicKey = "k" }, Self.patch { $0.host = "box.local"; $0.signIn = .password; $0.login = "x" })] {
            let (server, store) = Self.start(old)
            #expect(!old.losesLogin(with: new))
            await #expect(throws: AcornError(code: "unreachable", message: "No answer.", hint: "Is it on?", status: 400)) {
                try await store.moveOffsiteOnOlderServer(from: old, to: new, password: "a new password")
            }
            #expect(server.now.placePatch == old.placePatch && server.now.on)
            #expect(server.copiesPassword == nil)
        }
    }

    @Test func aSignInThatIsLostIsSaid() async throws {
        let old = try Self.nas(), new = Self.patch { $0.host = "box.local"; $0.login = "x" }
        let (server, store) = Self.start(old)
        #expect(old.losesLogin(with: new))
        let error = await #expect(throws: AcornError.self) { try await store.moveOffsiteOnOlderServer(from: old, to: new, password: nil) }
        #expect(error?.message == "No answer." && error?.hint?.contains("Offsite backups to backup@nas.local are paused") == true)
        #expect(server.now.placePatch == old.placePatch && !server.now.on)
    }

    @Test func aLostSignInIsSaidAfterEachTry() async throws {
        let old = try Self.nas(), new = Self.patch { $0.host = "box.local"; $0.login = "x" }
        let (server, store) = Self.start(old)
        await #expect(throws: AcornError.self) { try await store.moveOffsiteOnOlderServer(from: old, to: new, password: nil) }
        let left = try #require(store.backups?.offsite)
        #expect(!left.losesLogin(with: new))
        let error = await #expect(throws: AcornError.self) { try await store.moveOffsiteOnOlderServer(from: left, to: new, password: nil) }
        #expect(error?.hint?.contains("Offsite backups to backup@nas.local are paused") == true)
        #expect(server.now.placePatch == old.placePatch && !server.now.on && !server.now.hasLogin)
    }

    @Test func aNewSignInForTheSamePlaceIsSaid() async throws {
        let old = try Self.nas()
        let (server, store) = Self.start(old)
        let error = await #expect(throws: AcornError.self) { try await store.moveOffsiteOnOlderServer(from: old, to: Self.patch { $0.login = "x" }, password: nil) }
        #expect(error?.hint?.contains("Only the new credentials for backup@nas.local") == true && server.now.on)
    }

    @Test func aServerThatGoesAwayIsSaid() async throws {
        let old = try Self.nas()
        let (server, store) = Self.start(old)
        server.goesAwayAtTest = true
        let error = await #expect(throws: AcornError.self) { try await store.moveOffsiteOnOlderServer(from: old, to: Self.patch { $0.folder = "other" }, password: nil) }
        #expect(error?.hint?.contains("Couldn’t revert to backup@nas.local") == true)
    }

    @Test(arguments: [false, true]) func cancelStopsTheStepsAndLeavesTheOldPlace(answersAfterCancel: Bool) async throws {
        let old = try Self.nas()
        let (server, store) = Self.start(old)
        server.refusesTest = false
        server.test = answersAfterCancel ? .answersAfterCancel : .stopsWhenCancelled
        let steps = Task { try await store.moveOffsiteOnOlderServer(from: old, to: Self.patch { $0.folder = "other" }, password: "a new password") }
        try await until("the test runs") { server.isTesting }
        steps.cancel()
        await #expect(throws: AcornError.from(CancellationError())) { try await steps.value }
        #expect(server.now == old && server.copiesPassword == nil)
        #expect(store.backups?.offsite?.placePatch == old.placePatch && store.backups?.offsite?.on == true)
        #expect(store.lastError == nil)
    }

    @Test func cancelOfTheFirstPlaceLeavesNone() async throws {
        let none = try Self.nas { $0.on = false; $0.host = ""; $0.hasPassword = false; $0.hasLogin = false }
        let (server, store) = Self.start(none)
        server.test = .stopsWhenCancelled
        let steps = Task { try await store.moveOffsiteOnOlderServer(from: none, to: Self.patch { $0.host = "nas.local"; $0.login = "x" }, password: "a new password") }
        try await until("the test runs") { server.isTesting }
        steps.cancel()
        await #expect(throws: AcornError.from(CancellationError())) { try await steps.value }
        #expect(server.now.host.isEmpty && !server.now.on && server.copiesPassword == nil)
        #expect(store.backups?.offsite?.isSetUp == false && store.lastError == nil)
    }

    @Test func aSignInThatACancelCostsIsSaid() async throws {
        let old = try Self.nas()
        let (server, store) = Self.start(old)
        server.test = .stopsWhenCancelled
        let steps = Task { try await store.moveOffsiteOnOlderServer(from: old, to: Self.patch { $0.host = "box.local"; $0.login = "x" }, password: nil) }
        try await until("the test runs") { server.isTesting }
        steps.cancel()
        await #expect(throws: AcornError.from(CancellationError())) { try await steps.value }
        #expect(server.now.placePatch == old.placePatch && !server.now.on)
        #expect(store.lastError?.message.contains("Offsite backups to backup@nas.local are paused") == true)
    }

    @Test func aRefusedChangeCostsNothing() async throws {
        let old = try Self.nas()
        let (server, store) = Self.start(old)
        let error = await #expect(throws: AcornError.self) { try await store.moveOffsiteOnOlderServer(from: old, to: Self.patch { $0.host = "" }, password: nil) }
        #expect(error?.hint == "Is it on?" && server.now == old)
    }

    @Test func aKeyIsMadeBesideThePlaceInUse() async throws {
        let old = try Self.nas()
        let (server, store) = Self.start(old)
        #expect(!old.losesLogin(with: old.keyPatch))
        try await store.makeOffsiteKey(from: old, form: Self.patch { $0.host = "half" })
        #expect(server.now.publicKey != nil && server.now.placePatch == old.placePatch && server.now.on && server.now.hasLogin)
    }

    @Test func theFirstPlaceIsKeptWithItsKey() async throws {
        let none = try Self.nas { $0.on = false; $0.host = ""; $0.hasPassword = false; $0.hasLogin = false }
        let (server, store) = Self.start(none)
        try await store.makeOffsiteKey(from: none, form: Self.patch { $0.host = "nas.local"; $0.signIn = .key })
        #expect(server.now.host == "nas.local" && server.now.publicKey != nil)
    }
}

@MainActor
@Suite("Parts of the setup pages")
struct SettingsSetupTests {
    @Test func aNewPasswordIsLongAndTypedTwice() {
        #expect(NewPassword().problem == nil && !NewPassword().isReady)
        #expect(NewPassword(text: "short").problem != nil && !NewPassword(text: "short", again: "short").isReady)
        #expect(NewPassword(text: "long enough").problem == nil && NewPassword(text: "long enough", again: "long").problem != nil)
        #expect(!NewPassword(text: "long enough").isReady && !NewPassword(text: "long enough", again: "long enouhg").isReady)
        #expect(NewPassword(text: "long enough", again: "long enough").isReady)
    }

    @Test func aSwitchOfAChannelChangesOnlyItself() throws {
        func sent(_ i: ChannelInput) throws -> String { String(decoding: try AcornJSON.encoder.encode(i), as: UTF8.self) }
        let fields: [(ChatSwitch, String)] = [(.notifications, "sendNotifications"), (.approvals, "sendApprovals"), (.answers, "mirrorAll"), (.allBots, "notifyAllBots")]
        for (s, field) in fields {
            #expect(try sent(TelegramInfo.turning(s, on: true)) == #"{"telegram":{"\#(field)":true}}"#)
            #expect(try sent(SlackInfo.turning(s, on: false)) == #"{"slack":{"\#(field)":false}}"#)
            let on = Data(#"{"\#(field)":true}"#.utf8)
            let telegram = try AcornJSON.decoder.decode(TelegramInfo.self, from: on), slack = try AcornJSON.decoder.decode(SlackInfo.self, from: on)
            for other in ChatSwitch.allCases { #expect(telegram.isOn(other) == (other == s) && slack.isOn(other) == (other == s), "\(field)") }
        }
    }

    @Test func searchOnALimitedDeviceFindsOnlyWhatItHas() async {
        let store = Fixtures.store()
        await Fixtures.load(store, threadsFor: [])
        let app = AppModel(store: store)
        let everything: Set<String> = ["Software update", "Checks", "Diagnostics", "Add a device", "Model prices"]
        func groups() -> Set<String> {
            Set((app.searchSettings("server", limit: .max) + app.searchSettings("device", limit: .max) + app.searchSettings("prices", limit: .max) + app.searchSettings("log", limit: .max)).compactMap {
                if case .settings(let t) = $0.place { t.group } else { nil }
            })
        }
        #expect(groups().isSuperset(of: everything))
        store.deviceRights = .chat
        #expect(groups().isDisjoint(with: everything) && app.searchSettings("address", limit: .max).contains { $0.title == "Addresses" })
        store.deviceRights = .approve
        #expect(app.searchSettings("approval", limit: .max).filter { if case .settings(let t) = $0.place { t.section == .rules } else { false } }.map(\.title) == ["Face ID for high-risk requests"])
    }

    @Test func calendarServicesThatCannotBeReadAreAnError() async throws {
        let server = ScriptedServer()
        server.on("GET /api/calendars", 500, #"{"error":{"code":"internal","message":"No."}}"#)
        server.on("GET /api/calendars", 200, #"{"accounts":[],"providers":[{"id":"icloud","name":"iCloud"}]}"#)
        let store = AcornStore(account: Fixtures.account, transport: server)
        await #expect(throws: AcornError.self) { try await store.loadCalendars() }
        #expect(store.calendarAccounts == nil && store.lastError == nil)
        try await store.loadCalendars()
        #expect(store.calendarAccounts?.providers.map(\.id) == ["icloud"])
    }
}
