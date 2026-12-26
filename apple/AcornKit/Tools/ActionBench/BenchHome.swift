import AcornFixtures
import AcornKit
import BenchKit
import Foundation

/// A server in memory with the size of a well used home: 40 bots with long
/// threads, requests, 120 notes, and the fixtures for all other pages. Each
/// answer takes as long as over a good phone connection, and what a real
/// server says by the live connection comes through `onEvent`.
nonisolated final class BenchHome: HTTPTransport, @unchecked Sendable {
    static let latency = Double(ProcessInfo.processInfo.environment["BENCH_LATENCY_MS"] ?? "") ?? 40
    static let botCount = 40

    /// The last line of a thread, to know its end when it is on screen.
    static func lastLine(_ thread: String) -> String { "This is the end of \(thread)." }
    static func botId(_ i: Int) -> String { "bot_b\(i)" }
    static func threadId(_ i: Int) -> String { "thr_b\(i)" }

    /// Events of the live connection, given on the main thread.
    @MainActor static var onEvent: ((ServerEvent) -> Void)?

    private let lock = NSLock()
    private var threads: [String: [Item]] = [:]
    private var approvals: [String: ApprovalRequest] = [:]
    private var list = ChatList()
    private let fixtures = FixtureTransport()
    private let bots: Data
    private let notes: Data

    init() {
        bots = try! JSONSerialization.data(withJSONObject: (0..<Self.botCount).map { i in
            var b = Gen.bot(Self.botId(i), name: "\(Gen.word(i).capitalized) \(i)", handle: "b\(i)", seed: i * 31 + 7)
            b["lastItemPreview"] = Gen.sentence(i, 14)
            b["lastActivityAt"] = RFC3339.format(Gen.start.addingTimeInterval(-Double(i) * 3700))
            b["unreadCount"] = 0
            return b
        })
        notes = try! JSONSerialization.data(withJSONObject: (0..<120).map { i in
            ["id": "ntf_b\(i)", "botId": Self.botId(i % Self.botCount), "title": "\(Gen.word(i).capitalized) report", "body": Gen.assistant(i),
             "createdAt": RFC3339.format(Gen.start.addingTimeInterval(-Double(i) * 5400)), "read": i >= 8] as [String: Any]
        })
        for i in 0..<Self.botCount {
            var items = Gen.items(thread: Self.threadId(i), botId: Self.botId(i), count: i < 12 ? 400 : 60)
            let end = items[items.count - 1]
            items.append(Item(id: end.id + "_end", threadId: end.threadId, seq: end.seq + 1, turnId: end.turnId, kind: .assistantMessage,
                              author: Author(type: .bot, id: Self.botId(i), name: "Bot"), createdAt: end.createdAt.addingTimeInterval(9), status: .done,
                              text: Gen.assistant(i + 3) + "\n" + Self.lastLine(end.threadId), data: [:]))
            threads[end.threadId] = items
        }
    }

    // MARK: What happens there

    func items(_ thread: String) -> [Item] { lock.withLock { threads[thread] ?? [] } }
    func append(_ item: Item) { lock.withLock { threads[item.threadId, default: []].append(item) } }

    /// A bot asks for permission: the request and its card in the thread.
    func ask(bot i: Int, _ n: Int) -> (ApprovalRequest, Item) {
        let thread = Self.threadId(i), id = "apr_\(i)_\(n)"
        let seq = (items(thread).last?.seq ?? 0) + 1
        let json: [String: Any] = [
            "id": id, "botId": Self.botId(i), "threadId": thread, "itemId": "itm_" + id, "turnId": "turn_ask_\(n)", "title": "Run a command", "kind": "execute",
            "input": ["command": "git push origin main"], "preview": "git push origin main", "risk": "medium",
            "options": [["id": "allow", "name": "Allow once", "kind": "allow_once"], ["id": "reject", "name": "Deny", "kind": "reject_once"]],
            "state": "pending", "createdAt": RFC3339.format(Date()),
        ]
        let request = try! AcornJSON.decoder.decode(ApprovalRequest.self, from: JSONSerialization.data(withJSONObject: json))
        let item = Item(id: "itm_" + id, threadId: thread, seq: seq, turnId: "turn_ask_\(n)", kind: .approval, author: Author(type: .bot, id: Self.botId(i), name: "Bot"),
                        createdAt: Date(), status: .done, text: "Run a command", data: try! JSONValue(encoding: request))
        lock.withLock { approvals[id] = request }
        append(item)
        return (request, item)
    }

    private func tell(_ event: ServerEvent) async { await MainActor.run { Self.onEvent?(event) } }

    // MARK: Requests

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        try await Task.sleep(for: .milliseconds(Self.latency))
        let url = request.url!, method = request.httpMethod ?? "GET"
        let parts = url.path.split(separator: "/").map(String.init)
        func respond(_ data: Data, _ status: Int = 200) -> (Data, HTTPURLResponse) {
            (data, HTTPURLResponse(url: url, statusCode: status, httpVersion: "HTTP/1.1", headerFields: ["Content-Type": "application/json"])!)
        }
        let body = request.httpBody.flatMap { try? JSONSerialization.jsonObject(with: $0) as? [String: Any] } ?? [:]
        switch (method, parts.dropFirst().first ?? "", parts.count) {
        case ("GET", "bots", 2): return respond(bots)
        case ("GET", "notifications", 2): return respond(notes)
        case ("GET", "groups", 2), ("GET", "tasks", 2): return respond(Data("[]".utf8))
        case ("GET", "approvals", 2): return respond(try AcornJSON.encoder.encode(lock.withLock { approvals.values.filter { $0.state == .pending } }))
        case ("GET", "search", _): return respond(Data(#"{"hits":[],"hasMore":false}"#.utf8))
        case ("GET", "chat-list", 2): return respond(try AcornJSON.encoder.encode(lock.withLock { list }))
        case ("PATCH", "chat-list", 4):
            let answer = lock.withLock {
                if let on = body["pinned"] as? Bool { list.pins.removeAll { $0 == parts[3] }; if on { list.pins.append(parts[3]) } }
                return list
            }
            return respond(try AcornJSON.encoder.encode(answer))
        case ("GET", "threads", 4) where parts[3] == "items": return respond(try page(parts[2], url))
        case ("POST", "threads", 4) where parts[3] == "messages":
            let thread = parts[2]
            let item = Item(id: "itm_sent_\(UUID())", threadId: thread, seq: (items(thread).last?.seq ?? 0) + 1, turnId: "turn_sent", kind: .userMessage,
                            author: Author(type: .user, name: "You"), createdAt: Date(), status: .done, text: body["text"] as? String,
                            data: ["attachments": [], "voice": false, "clientId": .string(body["clientId"] as? String ?? "")])
            append(item)
            await tell(.itemCreated(item))
            return respond(try AcornJSON.encoder.encode(item))
        case ("POST", "threads", 4) where parts[3] == "cancel":
            await tell(.botStatus(Ev.status("bot_" + parts[2].dropFirst(4), BotStatus(state: .idle))))
        case ("POST", "approvals", 3):
            guard var a = lock.withLock({ approvals[parts[2]] }) else { break }
            a.state = body["decision"] as? String == "deny" ? .denied : .allowed
            lock.withLock { approvals[parts[2]] = a }
            await tell(.approvalResolved(a))
        default: return try await fixtures.send(request)
        }
        return respond(Data("{}".utf8))
    }

    private func page(_ thread: String, _ url: URL) throws -> Data {
        let query = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems ?? []
        func q(_ name: String) -> Int? { query.first { $0.name == name }?.value.flatMap(Int.init) }
        let all = items(thread), limit = q("limit") ?? 50
        if let after = q("after") {
            let newer = all.filter { $0.seq > after }
            return try AcornJSON.encoder.encode(ItemPage(items: Array(newer.prefix(limit)), hasMore: newer.count > limit))
        }
        let older = q("before").map { b in all.filter { $0.seq < b } } ?? all
        return try AcornJSON.encoder.encode(ItemPage(items: Array(older.suffix(limit)), hasMore: older.count > limit))
    }
}
