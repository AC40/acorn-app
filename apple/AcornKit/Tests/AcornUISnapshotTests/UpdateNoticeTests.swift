import AcornFixtures
import Foundation
import Testing
@testable import AcornKit
@testable import AcornUI

@MainActor
@Suite("The notice of a new version", .serialized)
struct UpdateNoticeTests {
    static func status(_ json: String = "") throws -> ServerUpdate {
        try AcornJSON.decoder.decode(ServerUpdate.self, from: Data(Self.json(json).utf8))
    }

    static func json(_ more: String = "") -> String {
        // The last of two equal keys would not count: `more` brings its own state.
        let state = more.contains("\"state\"") ? "" : #","state":"idle""#
        let version = more.contains("\"version\"") ? "" : #","version":"0.4.1""#
        let can = more.contains("\"can\"") ? "" : #","can":true"#
        return #"{"checkedAt":null,"at":null,"busy":[]"# + state + version + can + (more.isEmpty ? "" : "," + more) + "}"
    }

    private func offer(_ status: ServerUpdate?, latest: String? = "0.4.2", age: TimeInterval = 0, app: String = "0.4.1", isMac: Bool = true, linked: String? = nil) -> UpdateOffer? {
        let now = Date(timeIntervalSinceReferenceDate: 1_000_000)
        return .make(status: status, latest: latest, since: now.addingTimeInterval(-age), app: app, isMac: isMac, linked: linked.map { ("Phone", $0) }, now: now)
    }

    @Test func itNamesOnlyWhatIsOld() throws {
        let both = try #require(offer(try Self.status()))
        #expect(both.version == "0.4.2" && both.server?.from == "0.4.1" && both.mac == .init(from: "0.4.1", to: "0.4.2") && both.count == 2 && both.macWaits && both.phone == nil && both.canStart)
        #expect(offer(try Self.status(#""version":"0.4.2""#))?.server == nil)
        #expect(offer(try Self.status(), app: "0.4.2")?.mac == nil)
        #expect(offer(try Self.status(#""version":"0.4.2""#), app: "0.4.2") == nil)
        #expect(offer(try Self.status(), latest: nil) == nil)
        // The server looked, and this device did not.
        #expect(offer(try Self.status(#""latest":"0.4.2","newer":true"#), latest: nil)?.server != nil)
        // A device that may not set up the server knows only itself.
        #expect(offer(nil)?.mac?.from == "0.4.1")
    }

    @Test func aServerWithoutAButtonShowsItsCommand() throws {
        let docker = try #require(offer(try Self.status(#""can":false,"reason":"Docker","command":"docker compose pull && docker compose up -d""#), app: "0.4.2"))
        #expect(docker.server?.command?.hasPrefix("docker") == true && !docker.canStart)
        #expect(offer(try Self.status(#""can":false,"reason":"Managed server.""#), app: "0.4.2") == nil, "its host updates it")
    }

    @Test func thePhoneSpeaksOnlyWhenItsMacDidNotUpdateIt() throws {
        let new = try Self.status(#""version":"0.4.2""#)
        #expect(offer(new, age: 3600, isMac: false) == nil)
        let late = try #require(offer(new, age: 90_000, isMac: false))
        #expect(late.phone?.from == "0.4.1" && late.mac == nil && !late.canStart)
    }

    @Test func theIPhoneOfThisMacIsInTheList() throws {
        let new = try Self.status(#""version":"0.4.2""#)
        let all = try #require(offer(try Self.status(), linked: "0.4.1"))
        #expect(all.count == 3 && all.linked == .init(name: "Phone", from: "0.4.1", to: "0.4.2"))
        #expect(offer(new, app: "0.4.2", linked: "0.4.1")?.count == 1)
        #expect(offer(new, app: "0.4.2", linked: "0.4.2") == nil)
    }

    /// The server takes releases, this Mac nightly versions, or the other way round.
    @Test func eachPartHasItsOwnVersion() throws {
        let night = "0.4.3-nightly.12"
        #expect(offer(try Self.status(#""version":"0.4.2""#), latest: night)?.server == nil)
        let mixed = try #require(offer(try Self.status(#""latest":"0.4.2","newer":true"#), latest: night))
        #expect(mixed.server?.to == "0.4.2" && mixed.mac?.to == night && mixed.version == night)
        #expect(offer(try Self.status(#""nightlies":true"#), latest: night)?.server?.to == night)
    }

    // MARK: The whole way

    @Test func oneRowUpdatesOnlyItsPart() async throws {
        let server = ScriptedServer(), installs = Installed(), phones = Installed()
        server.on("GET /api/update", 200, Self.json())
        server.on("GET /api/update", 200, Self.json(#""state":"done","version":"0.4.2","to":"0.4.2""#))
        server.on("POST /api/update", 202, Self.json(#""state":"running","to":"0.4.2""#))
        let defaults = try #require(UserDefaults(suiteName: "update-\(UUID().uuidString)"))
        let notice = UpdateNotice(found: AppUpdate(latest: "0.4.2", defaults: defaults), defaults: defaults, appVersion: "0.4.1", isMac: true, second: .milliseconds(2),
                                  installMac: { installs.count += 1; return nil },
                                  linked: { ("Phone", "0.4.0") }, installPhone: { phones.count += 1; return AcornError(code: "phone_away", message: "away") })
        let store = AcornStore(account: Fixtures.account, transport: server)
        let watch = Task { await notice.watch(store) }
        defer { watch.cancel() }
        try await wait("the offer") { notice.status != nil }
        await notice.update(.mac)
        #expect(installs.count == 0 && !server.calls.contains("POST /api/update"), "the server goes first")
        await notice.update(.server)
        try await wait("the server") { notice.status?.state == .done }
        try await Task.sleep(for: .milliseconds(100))
        #expect(installs.count == 0, "only the server was asked for")
        await notice.update(.mac)
        #expect(installs.count == 1 && phones.count == 0)
        await notice.update(.phone)
        #expect(phones.count == 1 && notice.stage == .failed("away"))
    }

    /// This device does not find what a server with another choice would install.
    @Test func aServerWithAnotherChoiceLooksItself() async throws {
        let server = ScriptedServer()
        server.on("GET /api/update", 200, Self.json(#""version":"0.4.2","nightlies":true"#))
        server.on("POST /api/update/check", 200, Self.json(#""version":"0.4.2","nightlies":true,"latest":"0.4.3-nightly.5","newer":true"#))
        let (notice, store, _) = try rig(server, installs: Installed(), app: "0.4.2")
        let watch = Task { await notice.watch(store) }
        defer { watch.cancel() }
        try await wait("the offer") { notice.offer?.server?.to == "0.4.3-nightly.5" }
        #expect(notice.offer?.mac == nil)
    }

    private final class Installed { var count = 0 }

    private func rig(_ server: ScriptedServer, installs: Installed, mac: Bool = true, app: String = "0.4.1") throws -> (UpdateNotice, AcornStore, UserDefaults) {
        let defaults = try #require(UserDefaults(suiteName: "update-\(UUID().uuidString)"))
        let notice = UpdateNotice(found: AppUpdate(latest: "0.4.2"), defaults: defaults, appVersion: app, isMac: mac, second: .milliseconds(2)) { installs.count += 1; return nil }
        return (notice, AcornStore(account: Fixtures.account, transport: server), defaults)
    }

    private func wait(_ what: String, _ until: () -> Bool) async throws {
        // Long, because all tests run at the same time: a busy computer is slow, not wrong.
        let end = ContinuousClock.now + .seconds(60)
        while !until(), .now < end { try await Task.sleep(for: .milliseconds(2)) }
        try #require(until(), "\(what)")
    }

    @Test func theServerGoesFirstAndTheMacFollows() async throws {
        let server = ScriptedServer(), installs = Installed()
        server.on("GET /api/update", 200, Self.json())
        server.on("GET /api/update", 200, Self.json(#""state":"running","to":"0.4.2","step":"Restarting the server""#))
        server.on("GET /api/update", fails: .cannotConnectToHost)
        server.on("GET /api/update", 200, Self.json(#""state":"done","version":"0.4.2","to":"0.4.2""#))
        server.on("POST /api/update", 202, Self.json(#""state":"running","to":"0.4.2","step":"Creating backup""#))
        let (notice, store, _) = try rig(server, installs: installs)
        let watch = Task { await notice.watch(store) }
        defer { watch.cancel() }
        try await wait("the offer") { notice.status != nil }
        await notice.update()
        #expect(installs.count == 0, "the server first")
        try await wait("the Mac") { installs.count == 1 }
        #expect(notice.offer?.server == nil)
    }

    @Test func theMacDoesNotFollowAServerThatKeptItsVersion() async throws {
        let server = ScriptedServer(), installs = Installed()
        server.on("GET /api/update", 200, Self.json())
        server.on("POST /api/update", 202, Self.json(#""state":"running","to":"0.4.2""#))
        let (notice, store, _) = try rig(server, installs: installs)
        let watch = Task { await notice.watch(store) }
        defer { watch.cancel() }
        try await wait("the offer") { notice.status != nil }
        await notice.update()
        try await wait("the end") { notice.status?.state == .idle }
        try await Task.sleep(for: .milliseconds(200))
        #expect(installs.count == 0)
    }

    /// The notice of the Mac app shows before the server answered.
    @Test func aPressBeforeTheServerAnsweredUpdatesTheServerFirst() async throws {
        let server = ScriptedServer(), installs = Installed()
        server.on("GET /api/update", 200, Self.json())
        server.on("POST /api/update", 202, Self.json(#""state":"running","to":"0.4.2""#))
        let (notice, store, _) = try rig(server, installs: installs)
        let watch = Task { await notice.watch(store) }
        defer { watch.cancel() }
        try await wait("the page") { server.calls.contains("GET /api/update") }
        await notice.update()
        #expect(installs.count == 0 && server.calls.contains("POST /api/update"))
    }

    /// Its first question is answered only when the test says so.
    private final class SlowFirstAnswer: HTTPTransport, @unchecked Sendable {
        let server: ScriptedServer
        private let lock = NSLock()
        private var asked = false, open = false
        init(_ server: ScriptedServer) { self.server = server }
        var isAsked: Bool { lock.withLock { asked } }
        func release() { lock.withLock { open = true } }
        func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
            let answer = try await server.send(request)
            let isFirst = lock.withLock { defer { asked = true }; return !asked }
            while isFirst, !lock.withLock({ open }) { try await Task.sleep(for: .milliseconds(2)) }
            return answer
        }
    }

    @Test func anAnswerFromBeforeThePressChangesNothing() async throws {
        let server = ScriptedServer(), slow = SlowFirstAnswer(server)
        server.on("GET /api/update", 200, Self.json()) // the watch, held back
        server.on("GET /api/update", 200, Self.json()) // the press asks itself
        server.on("GET /api/update", 200, Self.json(#""state":"running","to":"0.4.2""#))
        server.on("POST /api/update", 202, Self.json(#""state":"running","to":"0.4.2""#))
        let (notice, _, _) = try rig(server, installs: Installed())
        let store = AcornStore(account: Fixtures.account, transport: slow)
        let watch = Task { await notice.watch(store) }
        defer { watch.cancel() }
        try await wait("the first question") { slow.isAsked }
        await notice.update()
        #expect(notice.status?.state == .running)
        var seen: Set<ServerUpdate.State> = []
        slow.release()
        for _ in 0..<100 { if let s = notice.status?.state { seen.insert(s) }; try await Task.sleep(for: .milliseconds(2)) }
        #expect(seen == [.running])
    }

    @Test func laterKeepsTheMacAsItIs() async throws {
        let server = ScriptedServer(), installs = Installed()
        server.on("GET /api/update", 200, Self.json())
        server.on("GET /api/update", 200, Self.json(#""state":"done","version":"0.4.2","to":"0.4.2""#))
        server.on("POST /api/update", 202, Self.json(#""state":"running","to":"0.4.2""#))
        let defaults = try #require(UserDefaults(suiteName: "update-\(UUID().uuidString)"))
        let notice = UpdateNotice(found: AppUpdate(latest: "0.4.2"), defaults: defaults, appVersion: "0.4.1", isMac: true, second: .milliseconds(60)) { installs.count += 1; return nil }
        let store = AcornStore(account: Fixtures.account, transport: server)
        let watch = Task { await notice.watch(store) }
        defer { watch.cancel() }
        try await wait("the offer") { notice.status != nil }
        await notice.update()
        try await wait("the countdown") { if case .restarting = notice.stage { true } else { false } }
        notice.later()
        try await Task.sleep(for: .milliseconds(500))
        #expect(installs.count == 0)
        guard case .offer(let left) = notice.stage else { Issue.record("the notice stays"); return }
        #expect(left.server == nil && left.mac?.from == "0.4.1")
    }

    @Test func aRecordingIsNotCutOff() async throws {
        let installs = Installed()
        let (notice, _, _) = try rig(ScriptedServer(), installs: installs)
        notice.isBusyHere = { true }
        await notice.update()
        #expect(installs.count == 0)
        if case .failed = notice.stage {} else { Issue.record("it says why") }
    }

    @Test func aDismissalHoldsForOneVersion() async throws {
        let (notice, _, defaults) = try rig(ScriptedServer(), installs: Installed())
        #expect(notice.stage != nil)
        await notice.dismiss()
        #expect(notice.stage == nil)
        func again(_ version: String) -> UpdateNotice { UpdateNotice(found: AppUpdate(latest: version), defaults: defaults, appVersion: "0.4.1", isMac: true) { nil } }
        #expect(again("0.4.2").stage == nil && again("0.4.3").stage != nil)
    }

    @Test func anUpdateThatFailedSaysSoAndTheMacStays() async throws {
        let server = ScriptedServer(), installs = Installed()
        server.on("GET /api/update", 200, Self.json())
        server.on("GET /api/update", 200, Self.json(#""state":"failed","to":"0.4.2","message":"no space""#))
        server.on("POST /api/update", 202, Self.json(#""state":"running","to":"0.4.2""#))
        server.on("DELETE /api/update", 200, Self.json())
        let (notice, store, _) = try rig(server, installs: installs)
        let watch = Task { await notice.watch(store) }
        defer { watch.cancel() }
        try await wait("the offer") { notice.status != nil }
        await notice.update()
        try await wait("the failure") { notice.stage == .failed("no space") }
        #expect(installs.count == 0)
        await notice.dismiss()
        #expect(notice.stage == nil && server.calls.contains("DELETE /api/update"))
    }

    @Test func automaticUpdatesAreOneCall() async throws {
        let server = ScriptedServer()
        server.on("GET /api/update", 200, Self.json(#""canAuto":true,"auto":false"#))
        server.on("PUT /api/update", 200, Self.json(#""canAuto":true,"auto":true"#))
        let (notice, store, _) = try rig(server, installs: Installed())
        let watch = Task { await notice.watch(store) }
        defer { watch.cancel() }
        try await wait("the state") { notice.status?.canAuto == true }
        await notice.setAuto(true)
        #expect(notice.status?.auto == true && server.bodies.contains(Data(#"{"auto":true}"#.utf8)))
    }
}
