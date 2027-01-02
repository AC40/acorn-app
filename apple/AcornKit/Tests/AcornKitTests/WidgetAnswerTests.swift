import AcornFixtures
import Foundation
import Testing
@testable import AcornKit

private let account = ServerAccount(serverURL: URL(string: "http://box:7777")!, token: "t", deviceId: "d", serverName: "box")

private final class RequestServer: HTTPTransport, @unchecked Sendable {
    private let lock = NSLock()
    private var log: [String] = []
    private var steps: String?
    var request: String
    var state = "pending"
    var decidedBy = "null"
    var onDecide: (Int, String) = (200, "{}")
    var devices = #"[{"id":"other","name":"Mac","platform":"macos","createdAt":"2026-12-22T10:00:00Z","rights":"all"},{"id":"d","name":"Mac","platform":"macos","createdAt":"2026-12-22T10:00:00Z","rights":"approve"}]"#
    var offline = false

    init(_ fields: String = #""kind":"execute","risk":"medium","summary":"run a command","preview":"brew upgrade""#) { request = fields }

    var calls: [String] { lock.withLock { log } }
    var showsAllSteps: String? { lock.withLock { steps } }

    func send(_ r: URLRequest) async throws -> (Data, HTTPURLResponse) {
        let line = "\(r.httpMethod ?? "GET") \(r.url!.path)" + (r.httpBody.map { " " + String(decoding: $0, as: UTF8.self) } ?? "")
        lock.withLock {
            log.append(line)
            steps = r.value(forHTTPHeaderField: "X-Acorn-Shows-All-Steps")
        }
        if offline { throw URLError(.cannotConnectToHost) }
        var status = 200, body = "[]"
        switch (r.httpMethod ?? "GET", r.url!.path) {
        case ("GET", "/api/approvals"):
            let onlyWaiting = r.url!.query?.contains("pending") == true
            if !onlyWaiting || state == "pending" {
                body = #"[{"id":"a1","botId":"b1","threadId":"t1","state":"\#(state)","decidedBy":\#(decidedBy),"createdAt":"2026-12-22T10:00:00Z",\#(request)}]"#
            }
        case ("GET", "/api/devices"): body = devices
        case ("GET", "/api/chat-list"): body = "{}"
        case ("POST", "/api/approvals/a1"): (status, body) = onDecide
        default: break
        }
        return (Data(body.utf8), HTTPURLResponse(url: r.url!, statusCode: status, httpVersion: nil, headerFields: nil)!)
    }
}

@Suite("Answers from a widget")
struct WidgetAnswerTests {
    private let space = SharedSpace(root: FileManager.default.temporaryDirectory.appendingPathComponent("widget-answer-" + UUID().uuidString))

    private func answer(_ s: RequestServer, allow: Bool = true, account id: String = account.id) async -> WidgetAnswer {
        await WidgetAnswerer(space: space, credentials: InMemoryCredentialStore([account]), transport: s).answer("a1", account: id, allow: allow)
    }

    private func glance(_ s: RequestServer) async -> Glance? {
        await GlanceLoader(space: space, credentials: InMemoryCredentialStore([account]), transport: s).load().glance
    }

    @Test func allowsAndDeniesOnce() async {
        let s = RequestServer()
        let yes = await answer(s)
        #expect(yes.outcome == .allowed)
        #expect(s.calls.last == #"POST /api/approvals/a1 {"decision":"allow_once"}"#)
        #expect(s.showsAllSteps == "1")
        #expect(space.read(.widgetAnswer, as: WidgetAnswer.self)?.text == "Allowed once")
        #expect(await answer(s, allow: false).outcome == .denied)
        #expect(s.calls.last == #"POST /api/approvals/a1 {"decision":"deny"}"#)
    }

    @Test(arguments: [
        #""kind":"execute","risk":"high","summary":"delete a folder""#,
        #""kind":"question","title":"Which one?""#,
        #""kind":"secret_request","title":"Key""#,
        #""kind":"mail","risk":"medium","summary":"send a mail","editable":"email""#,
        #""kind":"apple","risk":"medium","summary":"send a message","tool":"message_send""#,
        #""kind":"other","risk":"low","summary":"go on","options":[{"id":"x","name":"Plan A","kind":"answer"}]"#,
        #""kind":"edit","risk":"low","summary":"change an event","changes":[{"label":"Time","before":"9","after":"10"}]"#,
        #""kind":"mcp","risk":"low","summary":"use “create page” in Notion""#,
        #""kind":"mcp","risk":"low","summary":"use “create page” in Notion","shownInFull":false"#,
        #""kind":"acorn","server":"acorn","tool":"group_create","risk":"low","summary":"make a group chat with a, b","shownInFull":true"#,
        #""kind":"execute","risk":"medium","summary":"run a command","review":{"decision":"deny","reason":"odd"}"#,
    ])
    func whatNeedsACloserLookIsOnlyOpened(_ fields: String) async {
        let s = RequestServer(fields)
        #expect(await glance(s)?.approvals.first?.canAnswer == false)
        #expect(await answer(s).outcome == .failed)
        #expect(!s.calls.contains { $0.hasPrefix("POST") })
    }

    @Test func wordsThatAreCutAreNotAllowed() async {
        let s = RequestServer(#""kind":"execute","risk":"medium","summary":"run a command","preview":"\#(String(repeating: "x", count: 181))""#)
        #expect(await glance(s)?.approvals.first?.canAnswer == false)
        let short = await glance(RequestServer(#""kind":"execute","risk":"medium","summary":"run a command","preview":"brew upgrade","warnings":[{"kind":"costs","text":"Costs money"}],"outside":["a page"]"#))?.approvals.first
        #expect(short?.canAnswer == true)
        #expect(short?.target == "brew upgrade")
        #expect(short?.note == "Costs money · Has read text from others")
    }

    @Test func aFasterAnswerIsNamed() async {
        let s = RequestServer()
        s.state = "denied"
        s.decidedBy = #""Mac""#
        let late = await answer(s)
        #expect(late.outcome == .already && late.text == "Already denied on Mac")
        s.state = "expired"
        #expect(await answer(s).text == "This request ran out")
        let race = RequestServer()
        race.onDecide = (409, #"{"error":{"code":"already_decided","message":"no"}}"#)
        #expect(await answer(race).outcome == .already)
    }

    @Test func faultsAreSaid() async {
        let s = RequestServer()
        #expect(await answer(s, account: "another").outcome == .failed)
        #expect(s.calls.isEmpty)
        s.onDecide = (403, #"{"error":{"code":"device_limited","message":"This device may only chat."}}"#)
        #expect(await answer(s).text == "Not answered. This device may only chat.")
        s.offline = true
        #expect(await answer(s).text == "Not answered. The server isn't answering.")
    }

    @Test func theAppLockKeepsTheButtonsAway() async {
        let s = RequestServer()
        #expect(await glance(s)?.mayApprove == true)
        space.writeSettingsFromApp(SharedSettings(lock: AppLockSettings(isOn: true, hidesContent: false)))
        #expect(await glance(s)?.mayApprove == false)
        let calls = s.calls.count
        #expect(await answer(s).outcome == .failed)
        #expect(s.calls.count == calls)
    }

    @Test func aLimitedDeviceGetsNoButtons() async {
        let s = RequestServer()
        s.devices = #"[{"id":"d","name":"Mac","platform":"macos","createdAt":"2026-12-22T10:00:00Z","rights":"chat"}]"#
        #expect(await glance(s)?.mayApprove == false)
        s.devices = #"[{"id":"d","name":"Mac","platform":"macos","createdAt":"2026-12-22T10:00:00Z"}]"#
        #expect(await glance(s)?.mayApprove == true)
        s.devices = "[]"
        #expect(await glance(s)?.mayApprove == false)
    }

    @Test func theOutcomeLeavesByItself() {
        let a = WidgetAnswer(approvalId: "a", outcome: .allowed, text: "", at: Date(timeIntervalSince1970: 100))
        #expect(a.isFresh(at: Date(timeIntervalSince1970: 129)) && !a.isFresh(at: Date(timeIntervalSince1970: 130)))
    }
}

@Test func answerInWidgetNamesItselfAsTheLastOne() {
    let at = Date(timeIntervalSince1970: 1_000_000)
    func waiting(_ created: Date) -> GlanceApproval {
        GlanceApproval(id: "a2", chatId: "b", botName: "Mira", avatar: Avatar(colors: [], seed: 1), text: "open a page", createdAt: created)
    }
    let yes = WidgetAnswer(approvalId: "a1", outcome: .allowed, text: "Allowed once", at: at)
    #expect(yes.line(over: []) == "Allowed once")
    #expect(yes.line(over: [waiting(at - 60)]) == "Last answer: Allowed once")
    #expect(yes.line(over: [waiting(at - 60), waiting(at + 1)]) == nil)
    let failed = WidgetAnswer(approvalId: "a1", outcome: .failed, text: "Not answered.", at: at)
    #expect(failed.line(over: [waiting(at + 1)]) == "Not answered.")
}
