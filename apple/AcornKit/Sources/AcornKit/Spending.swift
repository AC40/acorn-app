import Foundation

public struct Spending: Codable, Hashable, Sendable {
    public var limitUsd: Double?
    @Lenient public var spentUsd: Double
    public var resetsAt: Date?
    @Lenient public var bots: [BotSpending]

    public init(limitUsd: Double? = nil, spentUsd: Double = 0, resetsAt: Date? = nil, bots: [BotSpending] = []) {
        self.limitUsd = limitUsd
        self.spentUsd = spentUsd
        self.resetsAt = resetsAt
        self.bots = bots
    }

    public func bot(_ id: String) -> BotSpending? { bots.first { $0.botId == id } }

    public func stops(_ botId: String) -> Bool {
        if let limitUsd, spentUsd >= limitUsd { return true }
        guard let b = bot(botId), let limit = b.limitUsd else { return false }
        return b.spentUsd >= limit
    }

    public static func amount(_ text: String) -> Double? {
        var s = text.filter { !$0.isWhitespace && $0 != "$" }
        let isSeparator: (Character) -> Bool = { $0 == "." || $0 == "," }
        let digits = s.lastIndex(where: isSeparator).map { s.distance(from: $0, to: s.endIndex) - 1 } ?? 0
        let isThousands = digits == 3 && !s.prefix { !isSeparator($0) }.allSatisfy { $0 == "0" }
        s.removeAll(where: isSeparator)
        guard !s.isEmpty, s.allSatisfy({ $0.isASCII && $0.isNumber }), let whole = Double(s) else { return nil }
        let value = isThousands ? whole : whole / pow(10, Double(digits))
        return value >= 0.01 && value <= 1_000_000 ? value : nil
    }
}

public struct BotSpending: Codable, Hashable, Sendable {
    public var botId: String
    public var limitUsd: Double?
    @Lenient public var spentUsd: Double

    public init(botId: String, limitUsd: Double? = nil, spentUsd: Double = 0) {
        self.botId = botId
        self.limitUsd = limitUsd
        self.spentUsd = spentUsd
    }
}

public struct SpendingStop: Codable, Hashable, Sendable {
    @Lenient public var limitUsd: Double
    @Lenient public var spentUsd: Double
    @Lenient public var forAll: Bool
    public var resetsAt: Date?
    public var fallback: Brain?
}

struct SpendingLimitPatch: Encodable {
    var botId: String?
    var limitUsd: Double?

    enum Key: String, CodingKey { case botId, limitUsd }

    func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: Key.self)
        try c.encodeIfPresent(botId, forKey: .botId)
        if let limitUsd { try c.encode(limitUsd, forKey: .limitUsd) } else { try c.encodeNil(forKey: .limitUsd) }
    }
}

private struct SpendingFallbackPatch: Encodable {
    var botId: String
    var useFallback = true
}

extension AcornStore {
    public func loadSpending() async { await refresh({ try await self.api.request(.get, "/api/usage/spending", as: Spending.self) }) { self.spending = $0 } }

    public func setSpendingLimit(_ usd: Double?, bot: String? = nil) async throws {
        spending = try await api.request(.patch, "/api/usage/spending", body: SpendingLimitPatch(botId: bot, limitUsd: usd))
    }

    public func useFallbackAtLimit(bot: String) async throws {
        spending = try await api.request(.patch, "/api/usage/spending", body: SpendingFallbackPatch(botId: bot))
    }
}
