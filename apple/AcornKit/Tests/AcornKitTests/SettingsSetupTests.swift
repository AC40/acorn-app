import AcornFixtures
import Foundation
import Testing
@testable import AcornKit
@testable import AcornUI

/// The part of the server that knows where the copies go, with its rules: a
/// change is stored at once, a saved sign-in goes when its place changes, and
/// copies that are on need everything to reach their place.
private final class CopyPlaceServer: HTTPTransport, @unchecked Sendable {
    private let lock = NSLock()
    private var status: OffsiteStatus
    private var password: String?
    private var _refusesTest = true
    private var _isAway = false

    init(_ status: OffsiteStatus) { self.status = status }

    var refusesTest: Bool { get { lock.withLock { _refusesTest } } set { lock.withLock { _refusesTest = newValue } } }
    /// It answers the test and then nothing more.
    var goesAwayAtTest: Bool { get { lock.withLock { _isAway } } set { lock.withLock { _isAway = newValue } } }
    var now: OffsiteStatus { lock.withLock { status } }
    /// The password of the copies that was set last.
    var copiesPassword: String? { lock.withLock { password } }
    private var isGone = false

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        let (code, body): (Int, Data) = try lock.withLock {
            if isGone { throw URLError(.cannotConnectToHost) }
            switch "\(request.httpMethod ?? "GET") \(request.url!.path)" {
            case "GET /api/backups": break
            case "PATCH /api/backups/offsite":
                guard change(try AcornJSON.decoder.decode(OffsitePatch.self, from: request.httpBody ?? Data())) else { return (400, Self.no) }
            case "POST /api/backups/offsite/test":
                isGone = _isAway
                if _refusesTest { return (400, Self.no) }
            default: return (404, Self.no)
            }
            return (200, try overview())
        }
        return (body, HTTPURLResponse(url: request.url!, statusCode: code, httpVersion: nil, headerFields: nil)!)
    }

    private static let no = Data(#"{"error":{"code":"unreachable","message":"No answer.","hint":"Is it on?"}}"#.utf8)

    private func overview() throws -> Data {
        let json = #"{"backups":[],"settings":{"every":"daily","time":"03:30","weekday":0,"keep":7,"maxBytes":1},"used":0,"offsite":"#
        return Data(json.utf8) + (try AcornJSON.encoder.encode(status)) + Data("}".utf8)
    }

    private func change(_ p: OffsitePatch) -> Bool {
        var s = status
        s.on = p.on ?? s.on
        s.kind = p.kind ?? s.kind
        s.folder = p.folder ?? s.folder
        s.host = p.host ?? s.host
        s.port = p.port ?? s.port
        s.user = p.user ?? s.user
        s.signIn = p.signIn ?? s.signIn
        s.endpoint = p.endpoint ?? s.endpoint
        s.bucket = p.bucket ?? s.bucket
        s.accessKey = p.accessKey ?? s.accessKey
        if (s.kind, s.host, s.user, s.endpoint) != (status.kind, status.host, status.user, status.endpoint) || s.port != status.port || s.accessKey != status.accessKey { s.hasLogin = false }
        if p.login != nil { s.hasLogin = true }
        if p.password != nil { s.hasPassword = true }
        if s.kind == .sftp, s.signIn == .key { s.publicKey = s.publicKey ?? "ssh-ed25519 AAAA" }
        let reaches = s.kind == .sftp ? !s.host.isEmpty && !s.user.isEmpty && (s.signIn == .key || s.hasLogin) : !s.bucket.isEmpty && s.hasLogin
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

    private static func start(_ s: OffsiteStatus) -> (CopyPlaceServer, AcornStore) {
        let server = CopyPlaceServer(s)
        return (server, AcornStore(account: Fixtures.account, transport: server))
    }

    private static func patch(_ change: (inout OffsitePatch) -> Void) -> OffsitePatch {
        var p = OffsitePatch()
        change(&p)
        return p
    }

    @Test func aPlaceThatWorksTakesOver() async throws {
        let old = try Self.nas()
        let (server, store) = Self.start(old)
        server.refusesTest = false
        try await store.moveOffsite(from: old, to: Self.patch { $0.host = "box.local"; $0.login = "x" }, password: "a new password")
        #expect(server.now.host == "box.local" && server.now.on && server.copiesPassword == "a new password")
        #expect(store.backups?.offsite?.host == "box.local")
    }

    /// The folder does not cost the sign-in, and neither does a key.
    @Test func aPlaceThatDoesNotWorkLeavesTheOldOneAsItWas() async throws {
        for (old, new) in [(try Self.nas(), Self.patch { $0.folder = "other" }),
                           (try Self.nas { $0.signIn = .key; $0.hasLogin = false; $0.publicKey = "k" }, Self.patch { $0.host = "box.local"; $0.signIn = .password; $0.login = "x" })] {
            let (server, store) = Self.start(old)
            #expect(!old.losesLogin(with: new))
            await #expect(throws: AcornError(code: "unreachable", message: "No answer.", hint: "Is it on?", status: 400)) {
                try await store.moveOffsite(from: old, to: new, password: "a new password")
            }
            #expect(server.now.placePatch == old.placePatch && server.now.on)
            // The copies keep their password too.
            #expect(server.copiesPassword == nil)
        }
    }

    @Test func aSignInThatIsLostIsSaid() async throws {
        let old = try Self.nas(), new = Self.patch { $0.host = "box.local"; $0.login = "x" }
        let (server, store) = Self.start(old)
        #expect(old.losesLogin(with: new))
        let error = await #expect(throws: AcornError.self) { try await store.moveOffsite(from: old, to: new, password: nil) }
        #expect(error?.message == "No answer." && error?.hint?.contains("Offsite backups to backup@nas.local are paused") == true)
        // Never on with a place that nobody has tried.
        #expect(server.now.placePatch == old.placePatch && !server.now.on)
    }

    /// The second try starts from a place that has lost its sign-in already.
    @Test func aLostSignInIsSaidAfterEachTry() async throws {
        let old = try Self.nas(), new = Self.patch { $0.host = "box.local"; $0.login = "x" }
        let (server, store) = Self.start(old)
        await #expect(throws: AcornError.self) { try await store.moveOffsite(from: old, to: new, password: nil) }
        let left = try #require(store.backups?.offsite)
        #expect(!left.losesLogin(with: new))
        let error = await #expect(throws: AcornError.self) { try await store.moveOffsite(from: left, to: new, password: nil) }
        #expect(error?.hint?.contains("Offsite backups to backup@nas.local are paused") == true)
        #expect(server.now.placePatch == old.placePatch && !server.now.on && !server.now.hasLogin)
    }

    /// A new password for the same place takes the seat of the old one.
    @Test func aNewSignInForTheSamePlaceIsSaid() async throws {
        let old = try Self.nas()
        let (server, store) = Self.start(old)
        let error = await #expect(throws: AcornError.self) { try await store.moveOffsite(from: old, to: Self.patch { $0.login = "x" }, password: nil) }
        #expect(error?.hint?.contains("Only the new credentials for backup@nas.local") == true && server.now.on)
    }

    @Test func aServerThatGoesAwayIsSaid() async throws {
        let old = try Self.nas()
        let (server, store) = Self.start(old)
        server.goesAwayAtTest = true
        let error = await #expect(throws: AcornError.self) { try await store.moveOffsite(from: old, to: Self.patch { $0.folder = "other" }, password: nil) }
        #expect(error?.hint?.contains("Couldn’t revert to backup@nas.local") == true)
    }

    /// What the server refuses changes nothing, so nothing has to go back.
    @Test func aRefusedChangeCostsNothing() async throws {
        let old = try Self.nas()
        let (server, store) = Self.start(old)
        let error = await #expect(throws: AcornError.self) { try await store.moveOffsite(from: old, to: Self.patch { $0.host = "" }, password: nil) }
        #expect(error?.hint == "Is it on?" && server.now == old)
    }

    @Test func aKeyIsMadeBesideThePlaceInUse() async throws {
        let old = try Self.nas()
        let (server, store) = Self.start(old)
        #expect(!old.losesLogin(with: old.keyPatch))
        try await store.makeOffsiteKey(from: old, form: Self.patch { $0.host = "half" })
        #expect(server.now.publicKey != nil && server.now.placePatch == old.placePatch && server.now.on && server.now.hasLogin)

        // A storage has its sign-in in the same place as SFTP.
        let s3 = try Self.nas { $0.kind = .s3; $0.endpoint = "https://s3.example.com"; $0.bucket = "mine"; $0.accessKey = "a" }
        let (other, second) = Self.start(s3)
        #expect(s3.losesLogin(with: s3.keyPatch))
        await #expect(throws: AcornError.self) { try await second.makeOffsiteKey(from: s3, form: OffsitePatch()) }
        #expect(other.now.publicKey != nil && other.now.placePatch == s3.placePatch && !other.now.on)
    }

    /// The user goes to the other server with the key and comes back later.
    @Test func theFirstPlaceIsKeptWithItsKey() async throws {
        let none = try Self.nas { $0.on = false; $0.host = ""; $0.hasPassword = false; $0.hasLogin = false }
        let (server, store) = Self.start(none)
        try await store.makeOffsiteKey(from: none, form: Self.patch { $0.host = "nas.local"; $0.signIn = .key })
        #expect(server.now.host == "nas.local" && server.now.publicKey != nil)
    }

    @Test func anAddressIsTheSameInEveryForm() throws {
        let s3 = try Self.nas { $0.kind = .s3; $0.endpoint = "https://s3.example.com" }
        for typed in ["s3.example.com", "https://s3.example.com/", "https://s3.example.com"] {
            #expect(s3.keepsLogin(with: Self.patch { $0.endpoint = typed }), "\(typed)")
        }
        #expect(!s3.keepsLogin(with: Self.patch { $0.endpoint = "http://s3.example.com" }))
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

    /// Each switch sends its own field, for the kind of its channel.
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

    /// The pages leave these groups out on a limited device.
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
        // The page of the rules is there for one thing only.
        store.deviceRights = .approve
        #expect(app.searchSettings("approval", limit: .max).filter { if case .settings(let t) = $0.place { t.section == .rules } else { false } }.map(\.title) == ["Face ID for high-risk requests"])
    }

    /// A sheet that needs the services can say why they are not there.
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
