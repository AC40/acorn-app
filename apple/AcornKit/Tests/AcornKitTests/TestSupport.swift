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
