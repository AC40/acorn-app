import Foundation

/// A narrow allow rule for what the user allowed again and again. The server
/// finds it and builds it; the app only says yes or no.
public struct RuleSuggestion: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    @Lenient public var botId: String
    @Lenient public var title: String
    /// What the rule would be called in the list of rules.
    @Lenient public var description: String
    @Lenient public var count: Int
    @Lenient public var days: Int
}

extension AcornStore {
    /// A yes makes the rule, a no counts for good.
    public func answer(suggestion id: String, accept: Bool) async throws {
        do {
            try await api.answerSuggestion(id, accept: accept)
            if accept { await loadRules() } else { declinedSuggestions.insert(id) }
        } catch { throw AcornError.from(error) }
    }
}
