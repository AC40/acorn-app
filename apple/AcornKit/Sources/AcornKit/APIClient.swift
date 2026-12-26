import Foundation

/// Sends HTTP requests. URLSession in the apps; a fixture transport in tests.
public protocol HTTPTransport: Sendable {
    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse)
}

public struct URLSessionTransport: HTTPTransport {
    let session: URLSession
    public init(session: URLSession = .shared) { self.session = session }

    public func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        let (data, response) = try await session.data(for: request)
        guard let http = response as? HTTPURLResponse else { throw URLError(.badServerResponse) }
        return (data, http)
    }
}

public enum HTTPMethod: String, Sendable { case get = "GET", post = "POST", put = "PUT", patch = "PATCH", delete = "DELETE" }

/// REST client for one Acorn server. All calls throw `AcornError`.
public struct APIClient: Sendable {
    public let baseURL: URL
    public var token: String?
    public let transport: any HTTPTransport
    /// Finds the address that answers. Nil: only `baseURL`.
    public var route: ServerRoute?

    public init(baseURL: URL, token: String? = nil, transport: any HTTPTransport = URLSessionTransport()) {
        self.baseURL = baseURL
        self.token = token
        self.transport = transport
    }

    struct Empty: Codable, Sendable {}

    // MARK: Core

    public func makeRequest(_ method: HTTPMethod, _ path: String, query: [URLQueryItem] = [], body: Data? = nil, contentType: String = "application/json",
                            timeout: TimeInterval = 30) throws -> URLRequest {
        guard var comps = URLComponents(url: baseURL, resolvingAgainstBaseURL: false) else {
            throw AcornError(code: "network_bad_url", message: String(localized: "That isn't a valid server address."))
        }
        let basePath = comps.path.hasSuffix("/") ? String(comps.path.dropLast()) : comps.path
        comps.percentEncodedPath = basePath + path
        if !query.isEmpty { comps.setQuery(query) }
        guard let url = comps.url else { throw AcornError(code: "network_bad_url", message: String(localized: "That isn't a valid server address.")) }
        var req = URLRequest(url: url)
        req.httpMethod = method.rawValue
        req.timeoutInterval = timeout
        req.setValue("application/json", forHTTPHeaderField: "Accept")
        if let token { req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization") }
        if let body {
            req.httpBody = body
            req.setValue(contentType, forHTTPHeaderField: "Content-Type")
        }
        return req
    }

    public func raw(_ request: URLRequest) async throws -> Data {
        let data: Data
        let response: HTTPURLResponse
        do {
            (data, response) = try await noting(addressed(request)) { try await transport.send($0) }
        } catch {
            throw AcornError.from(error)
        }
        guard (200..<300).contains(response.statusCode) else {
            throw AcornError.answer(status: response.statusCode, body: data)
        }
        return data
    }

    public func request<T: Decodable>(_ method: HTTPMethod, _ path: String, query: [URLQueryItem] = [], body: (any Encodable)? = nil, timeout: TimeInterval = 30,
                                      as: T.Type = T.self) async throws -> T {
        let bodyData = try body.map { try AcornJSON.encoder.encode($0) }
        return try await Self.read(raw(makeRequest(method, path, query: query, body: bodyData, timeout: timeout)))
    }

    /// The same with a body that is no JSON: a sound, a zip.
    func request<T: Decodable>(_ method: HTTPMethod, _ path: String, query: [URLQueryItem] = [], data: Data, contentType: String, timeout: TimeInterval) async throws -> T {
        try await Self.read(raw(makeRequest(method, path, query: query, body: data, contentType: contentType, timeout: timeout)))
    }

    /// Reads the body of an answer.
    static func read<T: Decodable>(_ data: Data) throws -> T {
        do {
            return try AcornJSON.decoder.decode(T.self, from: data.isEmpty ? Data("{}".utf8) : data)
        } catch {
            if let part = AcornJSON.readablePart(of: T.self, in: data) { return part }
            UnreadParts.note(error, reading: T.self)
            throw AcornError.from(error)
        }
    }

    public func send(_ method: HTTPMethod, _ path: String, query: [URLQueryItem] = [], body: (any Encodable)? = nil) async throws {
        let bodyData = try body.map { try AcornJSON.encoder.encode($0) }
        _ = try await raw(makeRequest(method, path, query: query, body: bodyData))
    }

    private func localFile(_ url: URL) async throws -> Data {
        guard url.pathComponents.contains(Outbox.folderName) else { throw AcornError(code: "not_found", message: String(localized: "This file isn't on this device.")) }
        do { return try Data(contentsOf: url) } catch { throw AcornError(code: "not_found", message: String(localized: "This file isn't on this device anymore.")) }
    }

    static func esc(_ s: String) -> String {
        s.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed.subtracting(CharacterSet(charactersIn: "/"))) ?? s
    }
}

extension AcornError {
    /// The server's own words, or a general sentence for the status.
    static func answer(status: Int, body: Data) -> AcornError {
        guard let env = try? AcornJSON.decoder.decode(ErrorEnvelope.self, from: body) else { return httpStatus(status) }
        // The sentence is the only difference to a thing that is gone, which is a 404 `not_found` too.
        if status == 404, env.error.message == "There is no such API endpoint." { return .olderServer }
        return AcornError(code: env.error.code, message: env.error.message, hint: env.error.hint, status: status)
    }

    private static func httpStatus(_ status: Int) -> AcornError {
        switch status {
        case 401: return AcornError(code: "unauthorized", message: String(localized: "This device isn't signed in to the server anymore."), hint: String(localized: "Pair it again with a new code from `acorn pair`."), status: status)
        case 403: return AcornError(code: "forbidden", message: String(localized: "This device may not do that."), status: status)
        case 404: return AcornError(code: "not_found", message: String(localized: "The server doesn't know this item."), hint: String(localized: "It may have been deleted. Pull to refresh."), status: status)
        case 502, 503, 504: return AcornError(code: "unavailable", message: String(localized: "The server is starting or overloaded."), hint: String(localized: "Try again in a moment."), status: status)
        default: return AcornError(code: "http_\(status)", message: String(localized: "The server answered with an error (\(String(status)))."), status: status)
        }
    }
}

// MARK: - Endpoints

extension APIClient {
    // Server and pairing
    public func info() async throws -> ServerInfo { try await request(.get, "/api/info") }
    public func pair(_ body: PairRequest) async throws -> PairResponse { try await request(.post, "/api/pair", body: body) }
    public func devices() async throws -> [Device] { try await request(.get, "/api/devices") }
    public func revokeDevice(_ id: String) async throws { try await send(.delete, "/api/devices/\(Self.esc(id))") }
    @discardableResult
    public func updateThisDevice(_ patch: DevicePatch) async throws -> Device { try await request(.patch, "/api/devices/me", body: patch) }

    // Bots
    public func bots() async throws -> [Bot] { try await request(.get, "/api/bots") }
    public func bot(_ id: String) async throws -> Bot { try await request(.get, "/api/bots/\(Self.esc(id))") }
    public func createBot(_ input: BotInput) async throws -> Bot { try await request(.post, "/api/bots", body: input) }
    public func updateBot(_ id: String, _ patch: BotPatch) async throws -> Bot { try await request(.patch, "/api/bots/\(Self.esc(id))", body: patch) }
    public func deleteBot(_ id: String) async throws { try await send(.delete, "/api/bots/\(Self.esc(id))") }

    public func groups() async throws -> [BotGroup] { try await request(.get, "/api/groups") }
    public func createGroup(_ input: GroupInput) async throws -> BotGroup { try await request(.post, "/api/groups", body: input) }
    public func updateGroup(_ id: String, _ patch: GroupInput) async throws -> BotGroup {
        try await request(.patch, "/api/groups/\(Self.esc(id))", body: patch)
    }
    public func deleteGroup(_ id: String) async throws { try await send(.delete, "/api/groups/\(Self.esc(id))") }
    public func switchBrain(_ id: String, to brain: Brain) async throws -> Bot {
        struct Body: Encodable { var brain: Brain }
        return try await request(.post, "/api/bots/\(Self.esc(id))/brain", body: Body(brain: brain))
    }
    public func botTemplates() async throws -> [BotTemplate] { try await request(.get, "/api/bot-templates") }

    // Threads
    public func items(thread: String, before: Int? = nil, after: Int? = nil, limit: Int = 50) async throws -> ItemPage {
        var q = [URLQueryItem(name: "limit", value: String(limit))]
        if let before { q.append(URLQueryItem(name: "before", value: String(before))) }
        if let after { q.append(URLQueryItem(name: "after", value: String(after))) }
        return try await request(.get, "/api/threads/\(Self.esc(thread))/items", query: q)
    }
    public func sendMessage(thread: String, _ body: SendMessageRequest) async throws -> Item {
        try await request(.post, "/api/threads/\(Self.esc(thread))/messages", body: body)
    }
    public func cancelTurn(thread: String) async throws { try await send(.post, "/api/threads/\(Self.esc(thread))/cancel", body: Empty()) }
    public func markRead(thread: String, seq: Int) async throws {
        struct Body: Encodable { var seq: Int }
        try await send(.post, "/api/threads/\(Self.esc(thread))/read", body: Body(seq: seq))
    }
    public func removeQueued(thread: String, itemId: String) async throws {
        try await send(.delete, "/api/threads/\(Self.esc(thread))/queue/\(Self.esc(itemId))")
    }
    /// `PATCH …/queue/{itemId}`: changes a waiting message (text,
    /// attachments, mentions and reply). 409 `not_queued` once its turn started.
    public func editQueued(thread: String, itemId: String, _ body: SendMessageRequest) async throws -> Item {
        try await request(.patch, "/api/threads/\(Self.esc(thread))/queue/\(Self.esc(itemId))", body: body)
    }
    /// `POST …/queue/{itemId}/send-now`: stops the running turn and runs the message next.
    @discardableResult
    public func sendQueuedNow(thread: String, itemId: String) async throws -> Bool {
        struct Answer: Decodable { var stopped: Bool }
        let a: Answer = try await request(.post, "/api/threads/\(Self.esc(thread))/queue/\(Self.esc(itemId))/send-now", body: Empty())
        return a.stopped
    }
    /// `POST …/queue/{itemId}/steer`: gives the message to the running turn.
    public func steerQueued(thread: String, itemId: String) async throws -> SteerAnswer {
        try await request(.post, "/api/threads/\(Self.esc(thread))/queue/\(Self.esc(itemId))/steer", body: Empty())
    }
    /// `PUT …/queue`: the new order of the waiting messages → the queue.
    @discardableResult
    public func reorderQueue(thread: String, itemIds: [String]) async throws -> [String] {
        struct Body: Encodable { var itemIds: [String] }
        struct Answer: Decodable { var queue: [String] }
        let a: Answer = try await request(.put, "/api/threads/\(Self.esc(thread))/queue", body: Body(itemIds: itemIds))
        return a.queue
    }

    /// `POST /api/items/{id}/reactions`: adds the user's reaction.
    public func addReaction(item: String, emoji: String) async throws -> Item {
        struct Body: Encodable { var emoji: String }
        return try await request(.post, "/api/items/\(Self.esc(item))/reactions", body: Body(emoji: emoji))
    }
    /// `DELETE /api/items/{id}/reactions?emoji=`: removes the user's reaction.
    public func removeReaction(item: String, emoji: String) async throws -> Item {
        try await request(.delete, "/api/items/\(Self.esc(item))/reactions", query: [URLQueryItem(name: "emoji", value: emoji)])
    }

    /// `POST /api/items/{id}/stop`: ends one running command or subagent of
    /// a turn; the turn goes on. 409 `not_running` when it has ended.
    @discardableResult
    public func stopWork(item: String) async throws -> Item {
        try await request(.post, "/api/items/\(Self.esc(item))/stop", body: Empty())
    }

    /// `GET /api/link-previews?url=`: the title and icon of a web page. 404
    /// `no_preview` or `previews_off`.
    public func linkPreview(_ url: URL) async throws -> LinkPreview {
        try await request(.get, "/api/link-previews", query: [URLQueryItem(name: "url", value: url.absoluteString)])
    }
    public func linkPreviewsEnabled() async throws -> Bool {
        let s: LinkPreview.Settings = try await request(.get, "/api/link-previews/settings")
        return s.enabled
    }
    public func setLinkPreviews(_ on: Bool) async throws {
        try await send(.put, "/api/link-previews/settings", body: LinkPreview.Settings(enabled: on))
    }

    /// `GET /api/search`. `newest` sorts by time instead of relevance.
    public func search(_ text: String, botId: String? = nil, groupId: String? = nil, kinds: [ItemKind] = [], before: Int? = nil, limit: Int = 20,
                       newest: Bool = false) async throws -> SearchPage {
        var q = [URLQueryItem(name: "q", value: text), URLQueryItem(name: "limit", value: String(limit))]
        if let botId { q.append(URLQueryItem(name: "botId", value: botId)) }
        if let groupId { q.append(URLQueryItem(name: "groupId", value: groupId)) }
        if !kinds.isEmpty { q.append(URLQueryItem(name: "kind", value: kinds.map(\.rawValue).joined(separator: ","))) }
        if let before { q.append(URLQueryItem(name: "before", value: String(before))) }
        if newest { q.append(URLQueryItem(name: "order", value: "newest")) }
        return try await request(.get, "/api/search", query: q)
    }

    /// `POST /api/uploads` (multipart, field `file`).
    public func upload(fileName: String, mimeType: String, data: Data) async throws -> AttachmentRef {
        let boundary = "acorn-\(UUID().uuidString)"
        let body = MultipartFile.head(name: fileName, mimeType: mimeType, boundary: boundary) + data + MultipartFile.end(boundary: boundary)
        return try await request(.post, "/api/uploads", data: body, contentType: "multipart/form-data; boundary=\(boundary)", timeout: 300)
    }

    // Agents and providers
    public func agents() async throws -> [AgentInfo] { try await request(.get, "/api/agents") }
    public func updateAgent(_ id: String) async throws { try await send(.post, "/api/agents/\(Self.esc(id))/update", body: Empty()) }
    /// Asks the registry now; the answer is the new list.
    public func checkAgentUpdates() async throws -> [AgentInfo] { try await request(.post, "/api/agents/check-updates", body: Empty()) }
    public func agentSettings() async throws -> AgentSettings { try await request(.get, "/api/agent-settings") }
    public func saveAgentSettings(_ s: AgentSettings) async throws -> AgentSettings { try await request(.put, "/api/agent-settings", body: s) }
    public func setFavorite(_ model: FavoriteModel, _ on: Bool) async throws -> [FavoriteModel] {
        struct Body: Encodable { var kind: BrainKind; var agentId: String?; var provider: String?; var model: String; var favorite: Bool }
        let body = Body(kind: model.kind, agentId: model.agentId, provider: model.provider, model: model.model, favorite: on)
        return try await request(.put, "/api/favorite-models", body: body, as: FavoritesAnswer.self).favorites
    }
    public func installAgent(_ id: String) async throws { try await send(.post, "/api/agents/\(Self.esc(id))/install", body: Empty()) }
    public func startLogin(agent id: String, methodId: String? = nil) async throws -> LoginFlow {
        struct Body: Encodable { var methodId: String? }
        return try await request(.post, "/api/agents/\(Self.esc(id))/login", body: Body(methodId: methodId))
    }
    public func loginFlow(_ id: String) async throws -> LoginFlow { try await request(.get, "/api/login-flows/\(Self.esc(id))") }
    public func sendLoginInput(_ id: String, text: String) async throws {
        struct Body: Encodable { var text: String }
        try await send(.post, "/api/login-flows/\(Self.esc(id))/input", body: Body(text: text))
    }
    public func cancelLogin(_ id: String) async throws { try await send(.delete, "/api/login-flows/\(Self.esc(id))") }
    public func logoutAgent(_ id: String) async throws { try await send(.post, "/api/agents/\(Self.esc(id))/logout", body: Empty()) }
    public func uninstallAgent(_ id: String) async throws { try await send(.delete, "/api/agents/\(Self.esc(id))") }
    public func providers() async throws -> [ProviderInfo] { try await request(.get, "/api/providers") }
    public func saveProvider(_ id: String, _ input: ProviderInput) async throws -> ProviderInfo {
        try await request(.put, "/api/providers/\(Self.esc(id))", body: input)
    }
    public func deleteProvider(_ id: String) async throws { try await send(.delete, "/api/providers/\(Self.esc(id))") }
    public func brains() async throws -> BrainCatalog { try await request(.get, "/api/brains") }

    // Memory
    public func memories(bot: String, query: String? = nil) async throws -> [Memory] {
        let q = query.flatMap { $0.isEmpty ? nil : [URLQueryItem(name: "q", value: $0)] } ?? []
        return try await request(.get, "/api/bots/\(Self.esc(bot))/memories", query: q)
    }
    public func addMemory(bot: String, _ input: MemoryInput) async throws -> Memory { try await request(.post, "/api/bots/\(Self.esc(bot))/memories", body: input) }
    public func updateMemory(_ id: String, _ patch: MemoryPatch) async throws -> Memory { try await request(.patch, "/api/memories/\(Self.esc(id))", body: patch) }
    public func deleteMemory(_ id: String) async throws { try await send(.delete, "/api/memories/\(Self.esc(id))") }

    // Background tasks
    public func tasks(bot: String? = nil, batch: String? = nil, limit: Int = 100) async throws -> [BotTask] {
        var q = [URLQueryItem(name: "limit", value: String(limit))]
        if let bot { q.append(URLQueryItem(name: "botId", value: bot)) }
        if let batch { q.append(URLQueryItem(name: "batchId", value: batch)) }
        return try await request(.get, "/api/tasks", query: q)
    }
    public func task(_ id: String) async throws -> BotTask { try await request(.get, "/api/tasks/\(Self.esc(id))") }
    public func stopTask(_ id: String) async throws -> BotTask { try await request(.post, "/api/tasks/\(Self.esc(id))/stop", body: Empty()) }
    public func retryTask(_ id: String) async throws -> BotTask { try await request(.post, "/api/tasks/\(Self.esc(id))/retry", body: Empty()) }
    public func stopTasks(bot: String? = nil, batch: String? = nil) async throws {
        struct Body: Encodable { var botId: String?; var batchId: String? }
        try await send(.post, "/api/tasks/stop", body: Body(botId: bot, batchId: batch))
    }
    public func deleteTask(_ id: String) async throws { try await send(.delete, "/api/tasks/\(Self.esc(id))") }

    // Routines
    public func routines(bot: String? = nil) async throws -> [Routine] {
        try await request(.get, "/api/routines", query: bot.map { [URLQueryItem(name: "botId", value: $0)] } ?? [])
    }
    public func createRoutine(_ input: RoutineInput) async throws -> Routine { try await request(.post, "/api/routines", body: input) }
    public func updateRoutine(_ id: String, _ input: RoutineInput) async throws -> Routine { try await request(.patch, "/api/routines/\(Self.esc(id))", body: RoutinePatch(input: input)) }
    public func deleteRoutine(_ id: String) async throws { try await send(.delete, "/api/routines/\(Self.esc(id))") }
    public func runRoutine(_ id: String) async throws { try await send(.post, "/api/routines/\(Self.esc(id))/run", body: Empty()) }
    public func routineRuns(_ id: String) async throws -> [RoutineRun] { try await request(.get, "/api/routines/\(Self.esc(id))/runs") }
    public func setRoutineEnabled(_ id: String, _ enabled: Bool) async throws -> Routine {
        try await request(.patch, "/api/routines/\(Self.esc(id))", body: RoutineEnabledPatch(enabled: enabled))
    }
    public func routineReports(_ id: String) async throws -> [RoutineReport] { try await request(.get, "/api/routines/\(Self.esc(id))/reports") }
    public func forgetRoutineReports(_ id: String) async throws { try await send(.delete, "/api/routines/\(Self.esc(id))/reports") }
    /// Answers a suggested routine. `routine` is the form the user changed.
    public func addSuggestion(item: String, routine: RoutineInput? = nil) async throws -> SuggestionResult {
        try await request(.post, "/api/items/\(Self.esc(item))/routine-suggestion", body: SuggestionAnswer(action: "add", routine: routine))
    }
    public func dismissSuggestion(item: String) async throws -> SuggestionResult {
        try await request(.post, "/api/items/\(Self.esc(item))/routine-suggestion", body: SuggestionAnswer(action: "dismiss"))
    }
    /// "Not now" on a sign-in card.
    public func dismissSignIn(item: String) async throws -> Item {
        try await request(.post, "/api/items/\(Self.esc(item))/sign-in/dismiss", body: Empty())
    }
    public func stopRoutineRun(routine: String, run: String) async throws -> RoutineRun {
        try await request(.post, "/api/routines/\(Self.esc(routine))/runs/\(Self.esc(run))/stop", body: Empty())
    }
    public func webhookSecrets(routine: String, trigger: String) async throws -> WebhookSecrets {
        try await request(.get, "/api/routines/\(Self.esc(routine))/triggers/\(Self.esc(trigger))/key")
    }
    public func newWebhookKey(routine: String, trigger: String) async throws -> WebhookSecrets {
        try await request(.post, "/api/routines/\(Self.esc(routine))/triggers/\(Self.esc(trigger))/key", body: Empty())
    }
    public func checkWatch(routine: String, trigger: String) async throws {
        try await send(.post, "/api/routines/\(Self.esc(routine))/triggers/\(Self.esc(trigger))/check", body: Empty())
    }

    /// A signing secret for calls of a service: the service's own, or a new one.
    public func setSigningSecret(routine: String, trigger: String, secret: String?) async throws -> String {
        struct Body: Encodable { var secret: String?; var generate: Bool }
        struct Answer: Decodable { var signingSecret: String }
        let a: Answer = try await request(.put, "/api/routines/\(Self.esc(routine))/triggers/\(Self.esc(trigger))/signing-secret",
                                          body: Body(secret: secret, generate: secret == nil))
        return a.signingSecret
    }
    public func deleteSigningSecret(routine: String, trigger: String) async throws {
        try await send(.delete, "/api/routines/\(Self.esc(routine))/triggers/\(Self.esc(trigger))/signing-secret")
    }

    // Apps whose events start routines
    public func eventCatalog() async throws -> EventCatalog { try await request(.get, "/api/event-sources") }
    public func connectEventAccount(_ input: EventAccountInput) async throws -> EventAccount {
        try await request(.post, "/api/event-accounts", body: input)
    }
    public func deleteEventAccount(_ id: String) async throws { try await send(.delete, "/api/event-accounts/\(Self.esc(id))") }
    public func eventOptions(account: String) async throws -> EventOptions {
        try await request(.get, "/api/event-accounts/\(Self.esc(account))/options")
    }
    public func eventSample(botId: String, event: EventConfig) async throws -> EventSample {
        struct Body: Encodable { var botId: String; var event: EventConfig }
        return try await request(.post, "/api/event-sources/sample", body: Body(botId: botId, event: event))
    }

    // Approvals
    public func approvals(state: String? = "pending") async throws -> [ApprovalRequest] {
        try await request(.get, "/api/approvals", query: state.map { [URLQueryItem(name: "state", value: $0)] } ?? [])
    }
    public func decide(approval id: String, _ body: ApprovalDecisionRequest) async throws {
        try await send(.post, "/api/approvals/\(Self.esc(id))", body: body)
    }
    public func saveSecret(approval id: String, value: String, allBots: Bool) async throws {
        struct Body: Encodable { var value: String; var allBots: Bool }
        try await send(.post, "/api/approvals/\(Self.esc(id))/secret", body: Body(value: value, allBots: allBots))
    }
    public func askAgain(approval id: String) async throws { try await send(.post, "/api/approvals/\(Self.esc(id))/again") }
    public func approvalSettings() async throws -> ApprovalSettings { try await request(.get, "/api/approval-settings") }
    public func updateApprovalSettings(_ s: ApprovalSettings) async throws -> ApprovalSettings { try await request(.patch, "/api/approval-settings", body: s) }
    public func safetySettings() async throws -> SafetySettings { try await request(.get, "/api/safety") }
    public func updateSafetySettings(_ s: SafetySettings) async throws -> SafetySettings { try await request(.patch, "/api/safety", body: s) }
    /// "Allow anyway": what the safety check blocked.
    public func overrule(approval id: String) async throws -> ApprovalRequest { try await request(.post, "/api/approvals/\(Self.esc(id))/overrule") }
    public func autoDecisions(_ filter: AutoDecisionFilter, before: String? = nil) async throws -> AutoDecisionPage {
        try await request(.get, "/api/decisions", query: filter.items(before: before))
    }
    /// One decision, with the rules it can become.
    public func autoDecision(_ id: String) async throws -> AutoDecision { try await request(.get, "/api/decisions/\(Self.esc(id))") }
    public func makeRule(decision id: String, action: RuleAction, scope: RuleScope?) async throws -> ApprovalRule {
        struct Body: Encodable { var action: RuleAction; var choice: String?; var allBots: Bool; var end: String? }
        return try await request(.post, "/api/decisions/\(Self.esc(id))/rule", body: Body(action: action, choice: scope?.choice, allBots: scope?.allBots ?? false, end: scope?.end))
    }
    public func approvalRules() async throws -> [ApprovalRule] { try await request(.get, "/api/approval-rules", query: [URLQueryItem(name: "ended", value: "1")]) }
    public func createRule(_ input: ApprovalRuleInput) async throws -> ApprovalRule { try await request(.post, "/api/approval-rules", body: input) }
    public func ruleSuggestions() async throws -> [RuleSuggestion] { try await request(.get, "/api/rule-suggestions") }
    public func answerSuggestion(_ id: String, accept: Bool) async throws { try await send(.post, "/api/rule-suggestions/\(Self.esc(id))", body: ["accept": accept]) }
    public func previewRule(_ input: ApprovalRuleInput) async throws -> RulePreview { try await request(.post, "/api/approval-rules/preview", body: input) }
    public func updateRule(_ id: String, _ input: ApprovalRuleInput) async throws -> ApprovalRule { try await request(.patch, "/api/approval-rules/\(Self.esc(id))", body: input) }
    public func deleteRule(_ id: String) async throws { try await send(.delete, "/api/approval-rules/\(Self.esc(id))") }

    // Secrets
    public func secrets() async throws -> [Secret] { try await request(.get, "/api/secrets") }
    public func createSecret(_ input: SecretInput) async throws -> Secret { try await request(.post, "/api/secrets", body: input) }
    public func updateSecret(_ id: String, _ input: SecretInput) async throws -> Secret { try await request(.patch, "/api/secrets/\(Self.esc(id))", body: input) }
    public func deleteSecret(_ id: String) async throws { try await send(.delete, "/api/secrets/\(Self.esc(id))") }

    // Connections
    public func connections() async throws -> [Connection] { try await request(.get, "/api/connections") }
    public func createConnection(_ input: ConnectionInput) async throws -> Connection { try await request(.post, "/api/connections", body: input) }
    public func updateConnection(_ id: String, _ input: ConnectionInput) async throws -> Connection { try await request(.patch, "/api/connections/\(Self.esc(id))", body: input) }
    public func deleteConnection(_ id: String) async throws { try await send(.delete, "/api/connections/\(Self.esc(id))") }
    /// The server starts the program of the connection, which may be downloaded
    /// first, and gives it three minutes.
    public func testConnection(_ id: String) async throws -> Connection { try await request(.post, "/api/connections/\(Self.esc(id))/test", body: Empty(), timeout: 200) }
    /// Starts a browser sign-in. `redirect` asks the server to send the browser to
    /// `acorn://oauth-done?connection=<id>` after a sign-in on the server's own page, so the
    /// sign-in sheet closes by itself. `loopback` is this app's own return address
    /// (`LoopbackReceiver.redirectURL`); the server uses it when it is not reached over https,
    /// and the answer then says `callback == "loopback"`.
    public func startOAuth(connection id: String, loopback: String? = nil) async throws -> OAuthStart {
        struct Body: Encodable { var redirect: String; var loopback: String? }
        return try await request(.post, "/api/connections/\(Self.esc(id))/oauth/start",
                                 body: Body(redirect: DeepLink.oauthDone(connectionId: id).url.absoluteString, loopback: loopback))
    }
    /// Hands the server the sign-in answer this app received on its loopback address
    /// (`state`, `code`, `iss`, or `error` and `error_description`).
    public func finishOAuth(_ answer: [String: String]) async throws {
        struct Body: Encodable { var state, code, iss, error, errorDescription: String? }
        try await send(.post, "/api/connections/oauth/finish",
                       body: Body(state: answer["state"], code: answer["code"], iss: answer["iss"], error: answer["error"], errorDescription: answer["error_description"]))
    }
    public func connectionCatalog() async throws -> [ConnectionTemplate] { try await request(.get, "/api/connection-catalog") }

    // Channels (Telegram, Slack, email)

    /// The server tries a new sign-in with the messenger or the mail server
    /// before it answers, and gives them up to two minutes.
    private static let channelTimeout: TimeInterval = 130

    public func channels() async throws -> [Channel] { try await request(.get, "/api/channels") }
    public func createChannel(_ input: ChannelInput) async throws -> Channel { try await request(.post, "/api/channels", body: input, timeout: Self.channelTimeout) }
    public func updateChannel(_ id: String, _ input: ChannelInput) async throws -> Channel { try await request(.patch, "/api/channels/\(Self.esc(id))", body: input, timeout: Self.channelTimeout) }
    public func deleteChannel(_ id: String) async throws { try await send(.delete, "/api/channels/\(Self.esc(id))") }
    /// Telegram, Slack: a new one-time link code.
    public func newChannelLink(_ id: String) async throws -> Channel { try await request(.post, "/api/channels/\(Self.esc(id))/link", body: Empty()) }
    public func unlinkChannelChat(_ id: String, chatId: String) async throws -> Channel {
        try await request(.delete, "/api/channels/\(Self.esc(id))/chats/\(Self.esc(chatId))")
    }
    /// "Send test" (Telegram, Slack) or "Check now" (email).
    public func testChannel(_ id: String) async throws -> ChannelTestResult { try await request(.post, "/api/channels/\(Self.esc(id))/test", body: Empty(), timeout: Self.channelTimeout) }
    /// Email: sign in again with a new Zoho grant code.
    public func channelSignIn(_ id: String, _ input: EmailInput) async throws -> Channel { try await request(.post, "/api/channels/\(Self.esc(id))/signin", body: input, timeout: Self.channelTimeout) }

    // Skills and agent commands
    public func skills() async throws -> [Skill] {
        try await request(.get, "/api/skills", as: [Skill].self)
    }
    public func skill(_ name: String) async throws -> Skill { try await request(.get, "/api/skills/\(Self.esc(name))") }
    public func createSkill(_ input: SkillInput) async throws -> Skill { try await request(.post, "/api/skills", body: input) }
    public func updateSkill(_ name: String, content: String) async throws -> Skill {
        try await request(.put, "/api/skills/\(Self.esc(name))", body: SkillInput(content: content))
    }
    public func deleteSkill(_ name: String) async throws { try await send(.delete, "/api/skills/\(Self.esc(name))") }
    public func commands(bot id: String) async throws -> [AgentCommand] {
        try await request(.get, "/api/bots/\(Self.esc(id))/commands", as: [AgentCommand].self)
    }

    // Usage
    public func usage(range: UsageRange, botId: String? = nil) async throws -> UsageReport {
        var q = [URLQueryItem(name: "range", value: range.rawValue)]
        if let botId { q.append(URLQueryItem(name: "botId", value: botId)) }
        return try await request(.get, "/api/usage", query: q)
    }
    public func usageLimits(refresh: Bool = false) async throws -> [ProviderLimits] {
        let q = refresh ? [URLQueryItem(name: "refresh", value: "1")] : []
        return try await request(.get, "/api/usage/limits", query: q, as: UsageLimitsPayload.self).providers
    }

    // Pages
    public func pages(botId: String? = nil, query: String? = nil) async throws -> [Page] {
        var q: [URLQueryItem] = []
        if let botId { q.append(URLQueryItem(name: "botId", value: botId)) }
        if let query, !query.isEmpty { q.append(URLQueryItem(name: "q", value: query)) }
        return try await request(.get, "/api/pages", query: q, as: [Page].self)
    }
    public func page(_ id: String) async throws -> Page { try await request(.get, "/api/pages/\(Self.esc(id))") }
    public func deletePage(_ id: String) async throws { try await send(.delete, "/api/pages/\(Self.esc(id))") }
    public func pageVersions(_ id: String) async throws -> [PageVersion] {
        try await request(.get, "/api/pages/\(Self.esc(id))/versions", as: [PageVersion].self)
    }
    public func pageVersion(_ id: String, version: Int) async throws -> PageVersion {
        try await request(.get, "/api/pages/\(Self.esc(id))/versions/\(version)")
    }
    public func restorePage(_ id: String, version: Int) async throws -> Page {
        struct Body: Encodable { var version: Int }
        return try await request(.post, "/api/pages/\(Self.esc(id))/restore", body: Body(version: version))
    }

    // Files
    public func files(root: FileRoot, path: String = "/") async throws -> [FileEntry] {
        try await request(.get, "/api/files", query: [URLQueryItem(name: "root", value: root.queryValue), URLQueryItem(name: "path", value: path)])
    }
    public func fileContent(root: FileRoot, path: String) async throws -> Data {
        var req = try makeRequest(.get, "/api/files/content", query: [URLQueryItem(name: "root", value: root.queryValue), URLQueryItem(name: "path", value: path)])
        req.setValue("*/*", forHTTPHeaderField: "Accept")
        req.timeoutInterval = 300
        return try await raw(req)
    }
    public func putFile(root: FileRoot, path: String, data: Data) async throws {
        var req = try makeRequest(.put, "/api/files/content", query: [URLQueryItem(name: "root", value: root.queryValue), URLQueryItem(name: "path", value: path)],
                                  body: data, contentType: "application/octet-stream")
        req.timeoutInterval = 300
        _ = try await raw(req)
    }
    public func deleteFile(root: FileRoot, path: String) async throws {
        try await send(.delete, "/api/files", query: [URLQueryItem(name: "root", value: root.queryValue), URLQueryItem(name: "path", value: path)])
    }

    /// A suggested next message after the last answer of a thread.
    public func suggestion(thread: String) async throws -> MessageSuggestion {
        try await request(.post, "/api/threads/\(Self.esc(thread))/suggestion")
    }

    /// Downloads an attachment or other server path that needs auth. Only from
    /// this server: the request carries the token of the device.
    public func download(serverPath: String) async throws -> Data {
        // A picture of a message that is not sent yet is still on this device.
        if let url = URL(string: serverPath), url.isFileURL { return try await localFile(url) }
        guard let url = URL(string: ServerAddress.full(serverPath, server: baseURL)),
              url.scheme == baseURL.scheme, url.host() == baseURL.host(), url.port == baseURL.port else {
            throw AcornError(code: "bad_file_url", message: String(localized: "This file isn't on your server."))
        }
        var req = URLRequest(url: url)
        if let token { req.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization") }
        req.timeoutInterval = 300
        return try await raw(req)
    }

    // The list of bots (see `ChatList`). Every change answers the whole list.
    public func chatList() async throws -> ChatList { try await request(.get, "/api/chat-list") }
    public func updateChat(_ id: String, _ patch: ChatPlacePatch) async throws -> ChatList {
        try await request(.patch, "/api/chat-list/chats/\(Self.esc(id))", body: patch)
    }
    public func setPins(_ ids: [String]) async throws -> ChatList {
        struct Body: Encodable { var ids: [String] }
        return try await request(.put, "/api/chat-list/pins", body: Body(ids: ids))
    }
    public func addSection(name: String, chatIds: [String] = []) async throws -> ChatList {
        struct Body: Encodable { var name: String; var chatIds: [String] }
        return try await request(.post, "/api/chat-list/sections", body: Body(name: name, chatIds: chatIds))
    }
    public func updateSection(_ id: String, name: String? = nil, folded: Bool? = nil, index: Int? = nil) async throws -> ChatList {
        struct Body: Encodable { var name: String?; var folded: Bool?; var index: Int? }
        return try await request(.patch, "/api/chat-list/sections/\(Self.esc(id))", body: Body(name: name, folded: folded, index: index))
    }
    public func deleteSection(_ id: String) async throws -> ChatList { try await request(.delete, "/api/chat-list/sections/\(Self.esc(id))") }

    /// Where a message is: its thread and its place there.
    public func item(_ id: String) async throws -> Item { try await request(.get, "/api/items/\(Self.esc(id))") }
    public func markUnread(thread: String) async throws { try await send(.post, "/api/threads/\(Self.esc(thread))/unread", body: Empty()) }
    public func duplicateBot(_ id: String, name: String?, memory: Bool) async throws -> Bot {
        struct Body: Encodable { var name: String?; var memory: Bool }
        return try await request(.post, "/api/bots/\(Self.esc(id))/duplicate", body: Body(name: name, memory: memory))
    }

    // Deleted things
    public func deletedThings() async throws -> [DeletedThing] { try await request(.get, "/api/deleted", as: [DeletedThing].self) }
    public func restoreDeleted(_ kind: DeletedKind, id: String) async throws -> RestoreResult {
        try await request(.post, "/api/deleted/\(kind.rawValue)/\(Self.esc(id))/restore", body: Empty())
    }
    public func purgeDeleted(_ kind: DeletedKind, id: String) async throws { try await send(.delete, "/api/deleted/\(kind.rawValue)/\(Self.esc(id))") }

    // Notifications
    public func markNotificationsUnread(ids: [String]) async throws {
        struct Body: Encodable { var ids: [String] }
        try await send(.post, "/api/notifications/unread", body: Body(ids: ids))
    }
    /// nil ends the snooze now.
    public func snoozeNotification(_ id: String, until: Date?) async throws -> AcornNotification {
        try await request(.post, "/api/notifications/\(Self.esc(id))/snooze", body: SnoozeBody(until: until))
    }
    public func deleteNotification(_ id: String) async throws { try await send(.delete, "/api/notifications/\(Self.esc(id))") }
    public func notifications() async throws -> [AcornNotification] { try await request(.get, "/api/notifications") }
    public func markNotificationsRead(ids: [String]) async throws {
        struct Body: Encodable { var ids: [String] }
        try await send(.post, "/api/notifications/read", body: Body(ids: ids))
    }
    public func markAllNotificationsRead() async throws {
        struct Body: Encodable { var all = true }
        try await send(.post, "/api/notifications/read", body: Body())
    }

    // Voice
    public func voiceInfo() async throws -> VoiceInfo { try await request(.get, "/api/voice") }
    public func saveVoiceSettings(_ patch: VoiceSettingsPatch) async throws -> VoiceSettings {
        try await request(.patch, "/api/voice/settings", body: patch)
    }
    /// Opens a voice session with the bot of a thread.
    public func startVoice(thread: String) async throws -> VoiceJoin {
        try await request(.post, "/api/threads/\(Self.esc(thread))/voice", body: Empty())
    }
    /// Turns a recording into text on the server.
    public func transcribe(fileName: String, data: Data) async throws -> String {
        struct Out: Decodable { var text: String }
        let out: Out = try await request(.post, "/api/voice/transcribe", query: [URLQueryItem(name: "name", value: fileName)], data: data,
                                         contentType: "application/octet-stream", timeout: 300)
        return out.text
    }

    /// Makes sound (mp3 or wav) of a piece of text with the bot's voice, or
    /// with `voiceId` of `provider` (nil = ElevenLabs).
    public func speech(text: String, botId: String? = nil, voiceId: String? = nil, provider: String? = nil) async throws -> Data {
        struct Body: Encodable { var text: String; var botId: String?; var voiceId: String?; var provider: String? }
        var req = try makeRequest(.post, "/api/voice/speech", body: AcornJSON.encoder.encode(Body(text: text, botId: botId, voiceId: voiceId, provider: provider)))
        req.setValue("audio/mpeg, audio/wav, application/json", forHTTPHeaderField: "Accept")
        req.timeoutInterval = 60
        return try await raw(req)
    }

    // Names and terms that speech should know
    public func voiceTerms() async throws -> [VoiceTerm] { try await request(.get, "/api/voice/terms", as: [VoiceTerm].self) }
    /// Adds a term (`id` nil) or changes one.
    public func saveVoiceTerm(_ id: String?, _ input: VoiceTermInput) async throws -> VoiceTerm {
        if let id { return try await request(.patch, "/api/voice/terms/\(Self.esc(id))", body: input) }
        return try await request(.post, "/api/voice/terms", body: input)
    }
    public func deleteVoiceTerm(_ id: String) async throws { try await send(.delete, "/api/voice/terms/\(Self.esc(id))") }

    /// The WebSocket URL for `/api/ws`, resuming after `since` when given. The
    /// token goes in the header only: a proxy writes addresses into its log.
    public func webSocketURL(since: Int?, at base: URL? = nil) -> URL? {
        guard var comps = URLComponents(url: base ?? baseURL, resolvingAgainstBaseURL: false) else { return nil }
        comps.scheme = comps.scheme == "https" ? "wss" : "ws"
        let basePath = comps.path.hasSuffix("/") ? String(comps.path.dropLast()) : comps.path
        comps.path = basePath + "/api/ws"
        if let since { comps.setQuery([URLQueryItem(name: "since", value: String(since))]) }
        return comps.url
    }
}

extension URLComponents {
    /// `queryItems` leaves a "+" as it is, and a server reads that as a space.
    mutating func setQuery(_ items: [URLQueryItem]) {
        queryItems = items
        percentEncodedQuery = percentEncodedQuery?.replacingOccurrences(of: "+", with: "%2B")
    }
}
