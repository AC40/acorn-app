import Foundation
import Testing
@testable import AcornKit
import AcornFixtures

/// Holds each answer until it is told how it goes.
nonisolated private final class SlowServer: HTTPTransport, @unchecked Sendable {
    private let lock = NSLock()
    private var waiting: CheckedContinuation<Int, Never>?
    var isAsked: Bool { lock.withLock { waiting != nil } }

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        let path = request.url?.path ?? ""
        guard request.httpMethod == "POST", path.contains("/approvals/") || path.hasSuffix("/cancel") else { return try await FixtureTransport().send(request) }
        let status = await withCheckedContinuation { c in lock.withLock { waiting = c } }
        return (Data("{}".utf8), HTTPURLResponse(url: request.url!, statusCode: status, httpVersion: nil, headerFields: nil)!)
    }

    func answer(_ status: Int) { lock.withLock { waiting.take() }?.resume(returning: status) }
}

@Suite("Shown before the server answers")
@MainActor
struct AnswerAtOnceTests {
    private func home() async throws -> (AcornStore, SlowServer, Bot, ThreadStore) {
        let server = SlowServer()
        let store = AcornStore(account: ServerAccount(serverURL: URL(string: "http://test.invalid")!, token: "t", deviceId: "d", serverName: "s"), transport: server)
        await Fixtures.load(store, threadsFor: ["scout"])
        let bot = try #require(store.bot("scout"))
        return (store, server, bot, store.thread(for: bot))
    }

    private func ask(_ store: AcornStore, _ bot: Bot, _ thread: ThreadStore, input: [String: Any] = [:]) throws -> ApprovalRequest {
        var json: [String: Any] = ["id": "apr-now", "botId": bot.id, "threadId": bot.threadId, "itemId": "itm-now", "title": "Run a command", "kind": "execute",
                                   "risk": "low", "options": [], "state": "pending", "createdAt": "2026-12-20T10:00:00Z"]
        json.merge(input) { $1 }
        let request = try AcornJSON.decoder.decode(ApprovalRequest.self, from: JSONSerialization.data(withJSONObject: json))
        store.apply(.itemCreated(Item(id: "itm-now", threadId: bot.threadId, seq: thread.lastSeq + 1, kind: .approval, author: Author(type: .bot, id: bot.id),
                                      createdAt: Date(), status: .done, data: try JSONValue(encoding: request))))
        store.apply(.approvalRequested(request))
        return request
    }

    private func state(_ thread: ThreadStore) -> ApprovalState? {
        if case .approval(let a)? = thread.item("itm-now")?.payload { a.state } else { nil }
    }

    private func asked(_ server: SlowServer) async throws { try await until("the server is asked") { server.isAsked } }

    @Test(arguments: [(ApprovalDecision.allowOnce, ApprovalState.allowed), (.deny, .denied)])
    func theCardIsAnsweredAtOnce(_ decision: ApprovalDecision, _ shown: ApprovalState) async throws {
        let (store, server, bot, thread) = try await home()
        let request = try ask(store, bot, thread)
        let work = Task { try await store.decide(request, decision) }
        try await asked(server)
        #expect(state(thread) == shown)
        #expect(!store.approvals.contains { $0.id == request.id })
        server.answer(200)
        try await work.value
        #expect(state(thread) == shown && store.unconfirmedAnswers.isEmpty)
    }

    @Test func aFailedAnswerIsTakenBack() async throws {
        let (store, server, bot, thread) = try await home()
        let request = try ask(store, bot, thread)
        let work = Task { try await store.decide(request, .allowOnce) }
        try await asked(server)
        server.answer(500)
        await #expect(throws: AcornError.self) { try await work.value }
        #expect(state(thread) == .pending)
        #expect(store.approvals.contains { $0.id == request.id })
    }

    /// Someone else was faster: what the server said stays, whatever became of this answer.
    @Test func theServersWordStays() async throws {
        let (store, server, bot, thread) = try await home()
        var request = try ask(store, bot, thread)
        let work = Task { [request] in try await store.decide(request, .allowOnce) }
        try await asked(server)
        request.state = .expired
        store.apply(.approvalResolved(request))
        server.answer(500)
        await #expect(throws: AcornError.self) { try await work.value }
        #expect(state(thread) == .expired)
    }

    /// A question's form holds what the user typed: it stays until the server has the answer.
    @Test func aQuestionWaitsForTheServer() async throws {
        let (store, server, bot, thread) = try await home()
        let request = try ask(store, bot, thread, input: ["kind": "question"])
        try #require(request.isQuestion)
        let work = Task { try await store.decide(request, .answer, answer: "Blue") }
        try await asked(server)
        #expect(state(thread) == .pending)
        server.answer(200)
        try await work.value
    }

    @Test func stoppingShowsAtOnce() async throws {
        let (store, server, bot, thread) = try await home()
        func work() -> BotStatus { BotStatus(state: .working, detail: "Reading", currentTurnId: "turn") }
        store.apply(.botStatus(BotStatusEvent(botId: bot.id, status: work())))
        let failed = Task { try await thread.cancelTurn() }
        try await asked(server)
        #expect(store.bot(bot.id)?.status.detail == "Stopping…")
        #expect(store.bot(bot.id)?.status.state == .working)
        server.answer(500)
        await #expect(throws: AcornError.self) { try await failed.value }
        #expect(store.bot(bot.id)?.status == work())

        let went = Task { try await thread.cancelTurn() }
        try await asked(server)
        store.apply(.botStatus(BotStatusEvent(botId: bot.id, status: BotStatus(state: .idle))))
        server.answer(200)
        try await went.value
        #expect(store.bot(bot.id)?.status == BotStatus(state: .idle))
    }
}
