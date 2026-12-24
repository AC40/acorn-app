import Foundation

/// What Siri, Shortcuts and the Action button do: the same requests as the
/// app makes, so the server checks them in the same way. It never answers
/// an approval.
public struct BotService: Sendable {
    public enum Reply: Hashable, Sendable {
        case answer(String, item: String)
        /// The turn ended without words (it only did something).
        case done
        /// It works longer than we may wait.
        case working
        /// It waits for the user's OK.
        case needsApproval(id: String, text: String)
        case failed(String)
    }

    public let account: ServerAccount
    let api: APIClient
    /// The time between two looks at the thread.
    var pause: Duration = .milliseconds(800)

    public init(account: ServerAccount, transport: any HTTPTransport = URLSessionTransport.brief) {
        self.account = account
        api = APIClient(baseURL: account.serverURL, token: account.token, transport: transport)
    }

    public func glance() async throws -> Glance {
        try await Glance(accountId: account.id, bots: api.bots(), groups: (try? api.groups()) ?? [], routines: (try? api.routines()) ?? [],
                         chatList: (try? api.chatList()) ?? ChatList())
    }

    @discardableResult
    public func send(_ text: String, to chat: GlanceChat, clientId: String = UUID().uuidString.lowercased()) async throws -> Item {
        try await api.sendMessage(thread: chat.threadId, SendMessageRequest(text: text, clientId: clientId))
    }

    public func run(routine id: String) async throws { try await api.runRoutine(id) }

    /// Sends a question and waits for the answer, at most `limit`.
    public func ask(_ text: String, chat: GlanceChat, waiting limit: Duration = .seconds(25)) async throws -> Reply {
        let sent = try await send(text, to: chat)
        let end = ContinuousClock.now + limit
        while ContinuousClock.now < end {
            try await Task.sleep(for: pause)
            // A request that fails here is only one look: the question is on its way.
            guard let page = try? await api.items(thread: chat.threadId, after: sent.seq - 1, limit: 200) else { continue }
            if let reply = Self.reply(in: page.items, to: sent.id) { return reply }
        }
        return .working
    }

    /// Reads the outcome of the message's turn from the thread. Nil: not yet.
    static func reply(in items: [Item], to question: String) -> Reply? {
        guard let mine = items.first(where: { $0.id == question }) else { return nil }
        if mine.status == .cancelled { return .failed("The message was removed before it started.") }
        guard let turn = mine.turnId else { return nil }
        let own = items.filter { $0.turnId == turn && $0.id != question }
        for i in own {
            if case .approval(let a) = i.payload, a.state == .pending {
                return .needsApproval(id: a.id, text: a.isPermission ? a.wish : a.title)
            }
        }
        guard let end = own.last(where: { $0.kind == .turnSummary }) else { return nil }
        let words = own.filter { $0.kind == .assistantMessage }.compactMap { i -> (String, String)? in
            let t = (i.text ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            return t.isEmpty ? nil : (t, i.id)
        }
        if let e = own.last(where: { $0.kind == .error }), words.last.map({ id in items.firstIndex { $0.id == id.1 }! < items.firstIndex { $0.id == e.id }! }) ?? true {
            return .failed(e.text ?? "The bot could not answer.")
        }
        if let last = words.last { return .answer(last.0, item: last.1) }
        return end.status == .cancelled ? .failed("The answer was stopped.") : .done
    }
}
