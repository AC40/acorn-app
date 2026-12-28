public enum ControlBot: Equatable, Sendable {
    case nobody
    case nameless(String)
    case asChosen
    case named(GlanceChat)

    public static func find(chosen: String?, hidesNames: Bool, chats load: @Sendable () async throws -> [GlanceChat]) async -> ControlBot {
        if hidesNames { return chosen.map(ControlBot.nameless) ?? .nobody }
        guard let chats = try? await load() else { return .asChosen }
        if let chosen { return chats.first { $0.id == chosen }.map(ControlBot.named) ?? .asChosen }
        return chats.first { !$0.isGroup && !$0.away }.map(ControlBot.named) ?? .nobody
    }
}
