import Foundation

// Spending limits: what the bots may cost in a month, each and together.

/// `GET/PATCH /api/usage/spending`.
public struct Spending: Codable, Hashable, Sendable {
    /// The limit for all bots together; nil: none.
    public var limitUsd: Double?
    @Lenient public var spentUsd: Double
    public var resetsAt: Date?
    /// The bots with a limit or with spending this month.
    @Lenient public var bots: [BotSpending]

    public init(limitUsd: Double? = nil, spentUsd: Double = 0, resetsAt: Date? = nil, bots: [BotSpending] = []) {
        self.limitUsd = limitUsd
        self.spentUsd = spentUsd
        self.resetsAt = resetsAt
        self.bots = bots
    }

    public func bot(_ id: String) -> BotSpending? { bots.first { $0.botId == id } }

    /// Whether a limit stops this bot now.
    public func stops(_ botId: String) -> Bool {
        if let limitUsd, spentUsd >= limitUsd { return true }
        guard let b = bot(botId), let limit = b.limitUsd else { return false }
        return b.spentUsd >= limit
    }

    /// The amount somebody typed: "25", "$1,200", "12,50". Nil when it is no
    /// limit the server takes.
    public static func amount(_ text: String) -> Double? {
        var s = text.filter { !$0.isWhitespace && $0 != "$" }
        let isSeparator: (Character) -> Bool = { $0 == "." || $0 == "," }
        // Three digits after the last separator are thousands, unless only
        // zeros or nothing stand in front: "0.125" is a part of a dollar.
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

/// The limit that stopped a turn (`Recovery.spending`).
public struct SpendingStop: Codable, Hashable, Sendable {
    @Lenient public var limitUsd: Double
    @Lenient public var spentUsd: Double
    /// It is the limit for all bots, not the bot's own.
    @Lenient public var forAll: Bool
    public var resetsAt: Date?
    /// The fallback brain that could go on without cost.
    public var fallback: Brain?
}

/// Sets a limit; nil takes it away.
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

    /// The limit of a bot, or of all together (`bot` nil).
    public func setSpendingLimit(_ usd: Double?, bot: String? = nil) async throws {
        spending = try await api.request(.patch, "/api/usage/spending", body: SpendingLimitPatch(botId: bot, limitUsd: usd))
    }

    /// The bot goes on with its fallback brain at the limit, until the month ends.
    public func useFallbackAtLimit(bot: String) async throws {
        spending = try await api.request(.patch, "/api/usage/spending", body: SpendingFallbackPatch(botId: bot))
    }
}
