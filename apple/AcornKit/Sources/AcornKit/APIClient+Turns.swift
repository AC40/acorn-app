import Foundation

// Failed turns, the session behind a chat, and questions on the side.

extension APIClient {
    public func retryItem(_ id: String) async throws -> Item { try await request(.post, "/api/items/\(Self.esc(id))/retry", body: Empty()) }
    public func setRecovery(_ id: String, auto: Bool) async throws -> Item {
        struct Body: Encodable { var auto: Bool }
        return try await request(.post, "/api/items/\(Self.esc(id))/recovery", body: Body(auto: auto))
    }
    public func turnSettings() async throws -> TurnSettings { try await request(.get, "/api/turn-settings") }
    public func saveTurnSettings(_ s: TurnSettings) async throws -> TurnSettings { try await request(.put, "/api/turn-settings", body: s) }

    /// True when it waits for the running turn.
    public func compactSession(bot id: String) async throws -> Bool {
        try await request(.post, "/api/bots/\(Self.esc(id))/session/compact", body: Empty(), as: QueuedAnswer.self).queued
    }
    public func freshSession(bot id: String) async throws -> Bool {
        try await request(.post, "/api/bots/\(Self.esc(id))/session/fresh", body: Empty(), as: QueuedAnswer.self).queued
    }
    public func undoFreshSession(bot id: String) async throws { try await send(.post, "/api/bots/\(Self.esc(id))/session/fresh/undo", body: Empty()) }
    public func previewSwitch(bot id: String, to brain: Brain) async throws -> SwitchPreview {
        struct Body: Encodable { var brain: Brain }
        return try await request(.post, "/api/bots/\(Self.esc(id))/brain/preview", body: Body(brain: brain))
    }

    public func side(bot id: String) async throws -> SideChat? { try await request(.get, "/api/bots/\(Self.esc(id))/side", as: SideEnvelope.self).side }
    public func askSide(bot id: String, _ body: SendMessageRequest) async throws -> SideAnswer { try await request(.post, "/api/bots/\(Self.esc(id))/side", body: body) }
    public func moveSide(_ id: String) async throws -> SideMoved { try await request(.post, "/api/side/\(Self.esc(id))/move", body: Empty()) }
    public func closeSide(_ id: String) async throws { try await send(.delete, "/api/side/\(Self.esc(id))") }
}
