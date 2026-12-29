import AcornFixtures
import Foundation
import Testing
@testable import AcornKit

@Suite("Buttons of a page")
@MainActor
struct PageActionTests {
    private let server: ScriptedServer
    private let app: AcornStore
    private let now = Date.now

    init() {
        server = ScriptedServer()
        app = AcornStore(account: Fixtures.account, transport: server)
    }

    private func open() async -> PageActionStore {
        server.on("GET /api/pages/p1/data", 200, #"{"actions":[{"key":"k1","name":"refresh","label":"Refresh","kind":"routine","target":"Daily","does":"Starts the routine “Daily”.","confirmed":false}]}"#)
        server.on("POST /api/pages/p1/actions/k1/run", 200, #"{"id":"run1","pageId":"p1","key":"k1","kind":"routine","state":"running","startedAt":"2026-12-22T10:00:00Z"}"#)
        let store = PageActionStore(pageId: "p1", store: app)
        await store.start()
        return store
    }

    private func press(_ bridge: PageBridgeSession, _ name: String = "refresh") async throws -> JSONValue {
        try await bridge.handle(["op": "action", "name": name], now: now)
    }

    @Test func blocks() {
        guard case .buttons(let b) = PageBlock.parse("button: Refresh now\nroutine: Daily: refresh\nstyle: primary\nbutton: Ask\nmessage: What is new?") else { Issue.record("buttons"); return }
        #expect(b == [.init(label: "Refresh now", kind: "routine", target: "Daily: refresh"), .init(label: "Ask", kind: "message", target: "What is new?")])
        for other in ["view: table\ndata: deals", ""] {
            guard case .invalid = PageBlock.parse(other) else { Issue.record("“\(other)” is not a button"); return }
        }
    }

    @Test func aPageThatIsGoneSaysSo() async {
        server.on("GET /api/pages/p1/data", 404, #"{"error":{"code":"not_found","message":"This page was deleted."}}"#)
        let store = PageActionStore(pageId: "p1", store: app)
        await store.start()
        guard case .failed(let e) = store.phase else { Issue.record("\(store.phase)"); return }
        #expect(e.message == "This page was deleted.")
    }

    @Test func theBridgeRefusesWhatItDoesNotKnow() throws {
        let bad: [Any] = ["action", [1], ["op": "rows"], ["op": 3], ["op": "action"], ["op": "action", "name": ""], ["op": "action", "name": 5],
                          ["op": "action", "name": String(repeating: "x", count: 101)], ["op": "action", "name": "refresh", "pageId": "p2"]]
        for b in bad { #expect(throws: PageBridge.Refused.self, "\(b)") { try PageBridge.buttonName(b) } }
        #expect(try PageBridge.buttonName(["op": "action", "name": "refresh"]) == "refresh")
    }

    @Test func aScriptCannotFloodTheServer() async {
        let bridge = PageBridgeSession(store: await open()) { _ in true }
        var refusals: [String: Int] = [:]
        for _ in 0..<60 {
            do { _ = try await press(bridge) } catch { refusals[(error as? PageBridge.Refused)?.message ?? "\(error)", default: 0] += 1 }
        }
        #expect(refusals["Too many requests at once. Wait a moment."] == 60 - PageBridge.requestsPerWindow)
    }

    @Test(.timeLimit(.minutes(1))) func aScriptPressesAButtonOnlyAfterAClickAndConsent() async throws {
        let store = await open()
        var asked = 0, answer = false
        let bridge = PageBridgeSession(store: store) { _ in asked += 1; return answer }
        await #expect(throws: PageBridge.Refused.self) { try await press(bridge) }
        bridge.gesture(at: now.addingTimeInterval(-5))
        await #expect(throws: PageBridge.Refused.self) { try await press(bridge) }
        #expect(asked == 0)
        bridge.gesture(at: now)
        #expect(try await press(bridge)["state"] == "cancelled")
        #expect(asked == 1 && !server.calls.contains { $0.contains("/actions/") })
        answer = true
        bridge.patience = .zero
        bridge.gesture(at: now)
        #expect(try await press(bridge)["state"] == "running")
        await #expect(throws: PageBridge.Refused.self) { try await press(bridge) }
        bridge.gesture(at: now)
        await #expect(throws: PageBridge.Refused.self) { try await press(bridge, "other") }
    }

    @Test(.timeLimit(.minutes(1))) func aScriptHearsHowTheRunEnded() async throws {
        let store = await open()
        let bridge = PageBridgeSession(store: store) { _ in true }
        func run() throws -> PageActionRun { try #require(store.actions.first?.run) }
        func start() async throws -> Task<JSONValue, any Error> {
            bridge.gesture(at: now)
            let end = Task { try await press(bridge) }
            while store.actions.first?.run?.state != .running { try Task.checkCancellation(); await Task.yield() }
            return end
        }
        var end = try await start()
        var done = try run()
        done.state = .done
        store.apply(.pageAction(done))
        #expect(try await end.value["state"] == "done")
        done.id = "run0"
        store.apply(.pageAction(done))
        end = try await start()
        store.stop()
        #expect(try await end.value["state"] == "running")
    }
}
