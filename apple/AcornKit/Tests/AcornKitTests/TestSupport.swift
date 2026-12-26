import AcornFixtures
import Foundation
import Testing
@testable import AcornKit

// What several suites need: made-up servers, short ways to write events and
// requests, and one way to wait.

/// The moment "now" in tests that hand the time over.
let testNow = Date(timeIntervalSince1970: 1_800_000_000)

/// Waits until something holds. A fault fails the test by name instead of
/// hanging the whole run. The limit is long because the pictures are drawn on
/// the main actor at the same time, and each step of a test waits its turn.
@MainActor
func until(_ what: String, _ holds: @MainActor () async -> Bool, sourceLocation: SourceLocation = #_sourceLocation) async throws {
    let end = ContinuousClock.now + .seconds(60)
    while !(await holds()) {
        guard ContinuousClock.now < end else {
            Issue.record("timed out: \(what)", sourceLocation: sourceLocation)
            return
        }
        try await Task.sleep(for: .milliseconds(5))
    }
}

// MARK: - Servers

/// A server that answers by method and path, and notes what it gets. What it
/// has no answer for goes to `otherwise`, or is a 404.
final class ScriptedServer: HTTPTransport, FileTransport, @unchecked Sendable {
    private enum Answer { case reply(Int, String), broken(URLError.Code) }
    private let lock = NSLock()
    private let otherwise: (any HTTPTransport)?
    private var answers: [String: [Answer]] = [:]
    private var _requests: [URLRequest] = []
    private var _offline = false
    private var _delay: Duration = .zero

    init(otherwise: (any HTTPTransport)? = nil) { self.otherwise = otherwise }

    /// In the order they came; an upload has its file as the body.
    var requests: [URLRequest] { lock.withLock { _requests } }
    var calls: [String] { requests.map(Self.call) }
    var bodies: [Data] { requests.compactMap(\.httpBody) }
    var offline: Bool { get { lock.withLock { _offline } } set { lock.withLock { _offline = newValue } } }
    var delay: Duration { get { lock.withLock { _delay } } set { lock.withLock { _delay = newValue } } }

    /// Answers of a path come in order; the last one stays.
    func on(_ call: String, _ status: Int, _ body: String) { add(.reply(status, body), to: call) }
    /// The connection breaks off with this error.
    func on(_ call: String, fails code: URLError.Code) { add(.broken(code), to: call) }
    private func add(_ answer: Answer, to call: String) { lock.withLock { answers[call, default: []].append(answer) } }

    private static func call(_ r: URLRequest) -> String { "\(r.httpMethod ?? "GET") \(r.url!.path)" }

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        try await Task.sleep(for: delay)
        let answer: Answer? = lock.withLock {
            _requests.append(request)
            if _offline { return .broken(.cannotConnectToHost) }
            let call = Self.call(request)
            guard let list = answers[call] else { return nil }
            if list.count > 1 { answers[call] = Array(list.dropFirst()) }
            return list.first
        }
        let status: Int, body: String
        switch answer {
        case .reply(let s, let b): (status, body) = (s, b)
        case .broken(let code): throw URLError(code)
        case nil:
            if let otherwise { return try await otherwise.send(request) }
            (status, body) = (404, "{}")
        }
        return (Data(body.utf8), HTTPURLResponse(url: request.url!, statusCode: status, httpVersion: nil, headerFields: nil)!)
    }

    func upload(_ request: URLRequest, file: URL, progress: @escaping @Sendable (Double) -> Void) async throws -> (Data, HTTPURLResponse) {
        progress(0.5)
        var whole = request
        whole.httpBody = try Data(contentsOf: file)
        return try await send(whole)
    }
}

/// The server's answer to a new message: queued until its turn starts. Its
/// text is the `deliver` the app sent ("" when none), so a test can check it.
/// Everything else is the fixtures.
nonisolated struct QueuedEchoTransport: HTTPTransport {
    var id = "srv-1"
    var status = "queued"

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        let url = request.url!
        guard request.httpMethod == "POST", url.path.hasSuffix("/messages"), let body = request.httpBody,
              let sent = try JSONSerialization.jsonObject(with: body) as? [String: Any] else {
            return try await FixtureTransport().send(request)
        }
        let item: [String: Any] = ["id": id, "threadId": url.pathComponents[3], "seq": 9999, "kind": "user_message",
                                   "author": ["type": "user"], "createdAt": "2026-12-18T12:00:00Z", "updatedAt": "2026-12-18T12:00:00Z",
                                   "status": status, "text": sent["deliver"] ?? "",
                                   "data": ["attachments": [], "voice": false, "clientId": sent["clientId"] ?? ""]]
        return (try JSONSerialization.data(withJSONObject: item),
                HTTPURLResponse(url: url, statusCode: 200, httpVersion: "HTTP/1.1", headerFields: ["Content-Type": "application/json"])!)
    }
}

// MARK: - What comes from the server

/// An event as it comes over the live connection.
func event(_ type: String, _ data: String) throws -> ServerEvent {
    try AcornJSON.decoder.decode(EventEnvelope.self, from: Data(#"{"type":"\#(type)","seq":1,"data":\#(data)}"#.utf8)).event
}

/// A request that waits for the user. `more` adds fields or replaces them.
func approval(_ id: String, bot: String = "b1", thread: String = "t1", kind: String = "execute", state: String = "pending",
              title: String = "Run a command", preview: String? = "ls -la", at: Date = testNow, _ more: [String: Any] = [:]) -> ApprovalRequest {
    var json: [String: Any] = ["id": id, "botId": bot, "threadId": thread, "itemId": "item-" + id, "turnId": "turn1", "title": title,
                               "kind": kind, "risk": "low", "options": [], "state": state, "createdAt": RFC3339.format(at)]
    if let preview { json["preview"] = preview }
    json.merge(more) { $1 }
    return try! AcornJSON.decoder.decode(ApprovalRequest.self, from: JSONSerialization.data(withJSONObject: json))
}

/// An item of the thread of Pip.
func item(_ id: String, _ kind: ItemKind, turn: String?, text: String?, data: JSONValue? = nil, at: Date = testNow) -> Item {
    Item(id: id, threadId: "t1", seq: 1, turnId: turn, kind: kind, author: Author(type: kind == .userMessage ? .user : .bot),
         createdAt: at, status: .done, text: text, data: data)
}

// MARK: - Notifications

/// What the policies know: Pip (b1) writes in t1, Scout (b2) in t2.
func ctx(focused: String? = nil, replayed: Bool = false, prefs: NotificationPrefs = NotificationPrefs()) -> NotificationPolicy.Context {
    NotificationPolicy.Context(now: testNow, replayed: replayed, focusedBotId: focused, prefs: prefs,
                               botName: { ["b1": "Pip", "b2": "Scout"][$0] },
                               botIdForThread: { ["t1": "b1", "t2": "b2"][$0] })
}

/// The notifications a policy wants on screen.
func posts(_ actions: [NotificationPolicy.Action]) -> [LocalAlert] {
    actions.compactMap { if case .post(let a) = $0 { return a } else { return nil } }
}
