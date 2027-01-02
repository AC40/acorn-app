import Foundation

public struct AlertReply: Hashable, Sendable {
    public var threadId: String
    public var questionId: String?
    public var groupItemId: String?

    public init(threadId: String, questionId: String? = nil, groupItemId: String? = nil) {
        self.threadId = threadId
        self.questionId = questionId
        self.groupItemId = groupItemId
    }
}

extension APIClient {
    public func reply(_ text: String, with reply: AlertReply) async throws {
        if let question = reply.questionId {
            try await decide(approval: question, ApprovalDecisionRequest(.answer, answer: text))
        } else {
            _ = try await sendMessage(thread: reply.threadId, SendMessageRequest(text: text, clientId: UUID().uuidString,
                                                                                 replyTo: reply.groupItemId.map { ReplyTarget(itemId: $0) }))
        }
    }
}

extension AcornStore {
    public func reply(_ text: String, with reply: AlertReply, waitingForSend limit: Duration = .seconds(20)) async throws -> Bool {
        if let question = approvals.first(where: { $0.id == reply.questionId }) {
            guard question.isQuestion else { throw AcornError(code: "not_a_question", message: String(localized: "This request needs a decision in Acorn.")) }
            try await decide(question, .answer, answer: text)
            return true
        }
        guard reply.questionId == nil, let thread = chat(threadId: reply.threadId) else {
            try await api.reply(text, with: reply)
            return true
        }
        let ref = reply.groupItemId.map { ReplyRef(itemId: $0, seq: 0, author: Author(type: .bot), excerpt: "") }
        let message = try thread.post(MessageDraft(text: text, replyTo: ref))
        let sending = Task { await outbox.flush() }
        let end = ContinuousClock.now + limit
        func stage() -> LocalSend.Stage? { outbox.messages(thread: reply.threadId).first { $0.id == message.id }?.send.stage }
        while ContinuousClock.now < end, let now = stage(), now != .failed { try? await Task.sleep(for: .milliseconds(100)) }
        sending.cancel()
        return stage() == nil
    }

    public func keepAsDraft(_ text: String, threadId: String) {
        guard let thread = chat(threadId: threadId) else { return }
        thread.draft = thread.draft.adding(MessageDraft(text: text))
        saveDrafts()
    }

    private func chat(threadId: String) -> ThreadStore? {
        if let group = group(threadId: threadId) { return thread(for: group) }
        return bots.first { $0.threadId == threadId }.map { thread(for: $0) }
    }
}
