import Foundation

public struct RuleSuggestion: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    @Lenient public var botId: String
    @Lenient public var title: String
    @Lenient public var description: String
    @Lenient public var count: Int
    @Lenient public var days: Int
}

extension AcornStore {
    public func answer(suggestion id: String, accept: Bool) async throws {
        try await api.answerSuggestion(id, accept: accept)
        if accept { await loadRules() } else { declinedSuggestions.insert(id) }
    }
}
