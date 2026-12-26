import Foundation

// MARK: - Usage report (`GET /api/usage`)

/// The time span of a usage report. Days are days in the user's time zone.
public enum UsageRange: String, CaseIterable, Identifiable, Sendable {
    case today, week = "7d", thirtyDays = "30d", month
    public var id: String { rawValue }
    public var title: String {
        switch self {
        case .today: String(localized: "Today")
        case .week: String(localized: "7 days")
        case .thirtyDays: String(localized: "30 days")
        case .month: String(localized: "Month")
        }
    }
}

/// Token and cost sums. `inputTokens` is input without the cache.
public struct UsageTotals: Codable, Hashable, Sendable, HasDefaultValue {
    public static var defaultValue: Self { Self() }

    @Lenient public var inputTokens: Int
    @Lenient public var outputTokens: Int
    @Lenient public var cacheReadTokens: Int
    @Lenient public var cacheWriteTokens: Int
    @Lenient public var totalTokens: Int
    @Lenient public var turns: Int
    /// Money spent on API keys: real where the provider reports it, else an estimate.
    @Lenient public var costUsd: Double
    @Lenient public var costEstimated: Bool
    /// API turns on a model with no known price.
    @Lenient public var unpricedTurns: Int
    /// What subscription agents said their use is worth at API prices. Not billed.
    @Lenient public var agentCostUsd: Double
    /// What voice calls heard and said.
    @Lenient public var audioSeconds: Double
    @Lenient public var characters: Int

    public init(inputTokens: Int = 0, outputTokens: Int = 0, cacheReadTokens: Int = 0, cacheWriteTokens: Int = 0,
                totalTokens: Int? = nil, turns: Int = 0, costUsd: Double = 0, costEstimated: Bool = false,
                unpricedTurns: Int = 0, agentCostUsd: Double = 0, audioSeconds: Double = 0, characters: Int = 0) {
        self.inputTokens = inputTokens
        self.outputTokens = outputTokens
        self.cacheReadTokens = cacheReadTokens
        self.cacheWriteTokens = cacheWriteTokens
        self.totalTokens = totalTokens ?? (inputTokens + outputTokens + cacheReadTokens + cacheWriteTokens)
        self.turns = turns
        self.costUsd = costUsd
        self.costEstimated = costEstimated
        self.unpricedTurns = unpricedTurns
        self.agentCostUsd = agentCostUsd
        self.audioSeconds = audioSeconds
        self.characters = characters
    }

    /// Cache reads and writes together.
    public var cacheTokens: Int { cacheReadTokens + cacheWriteTokens }
}

/// One local day of a report.
public struct UsageDay: Decodable, Hashable, Identifiable, Sendable {
    /// "YYYY-MM-DD".
    public var date: String
    public var totals: UsageTotals
    public var id: String { date }

    public init(date: String, totals: UsageTotals) {
        self.date = date
        self.totals = totals
    }

    enum CodingKeys: String, CodingKey { case date }
    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        date = try c.decode(String.self, forKey: .date)
        totals = try UsageTotals(from: decoder)
    }

    /// Noon of the day in `timeZone`, for charts.
    public func day(in timeZone: TimeZone) -> Date? {
        let parts = date.split(separator: "-").compactMap { Int($0) }
        guard parts.count == 3 else { return nil }
        var cal = Calendar(identifier: .gregorian)
        cal.timeZone = timeZone
        return cal.date(from: DateComponents(year: parts[0], month: parts[1], day: parts[2], hour: 12))
    }
}

public enum UsageKind: String, OpenEnum {
    case acp, api, unknown
    public static var unknownValue: Self { .unknown }
}

/// A row of a breakdown (by bot, model, provider or routine).
public struct UsageGroup: Decodable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    public var kind: UsageKind?
    public var provider: String?
    public var totals: UsageTotals

    public init(id: String, name: String, kind: UsageKind? = nil, provider: String? = nil, totals: UsageTotals) {
        self.id = id
        self.name = name
        self.kind = kind
        self.provider = provider
        self.totals = totals
    }

    enum CodingKeys: String, CodingKey { case id, name, kind, provider }
    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = try c.decode(String.self, forKey: .name)
        kind = try c.decodeIfPresent(UsageKind.self, forKey: .kind)
        provider = try c.decodeIfPresent(String.self, forKey: .provider)
        totals = try UsageTotals(from: decoder)
    }
}

public struct UsageReport: Decodable, Hashable, Sendable {
    @Lenient public var range: String
    public var from: Date?
    public var to: Date?
    /// IANA name of the user's time zone, which the days follow.
    @Lenient public var timeZone: String
    @Lenient public var totals: UsageTotals
    @Lenient public var days: [UsageDay]
    @Lenient public var byBot: [UsageGroup]
    @Lenient public var byModel: [UsageGroup]
    @Lenient public var byProvider: [UsageGroup]
    @Lenient public var byRoutine: [UsageGroup]
    /// The day the price table was last checked ("YYYY-MM-DD").
    public var pricesAsOf: String?
    /// The same for the voice prices; nil without a call.
    public var voicePricesAsOf: String?

    public init(range: String, from: Date? = nil, to: Date? = nil, timeZone: String = TimeZone.current.identifier,
                totals: UsageTotals = UsageTotals(), days: [UsageDay] = [], byBot: [UsageGroup] = [], byModel: [UsageGroup] = [],
                byProvider: [UsageGroup] = [], byRoutine: [UsageGroup] = [], pricesAsOf: String? = nil) {
        self.range = range
        self.from = from
        self.to = to
        self.timeZone = timeZone
        self.totals = totals
        self.days = days
        self.byBot = byBot
        self.byModel = byModel
        self.byProvider = byProvider
        self.byRoutine = byRoutine
        self.pricesAsOf = pricesAsOf
    }

    public var zone: TimeZone { TimeZone(identifier: timeZone) ?? .current }
}

// MARK: - Plan limits (`GET /api/usage/limits`)

public enum LimitStatus: String, OpenEnum {
    case ok, notReported = "not_reported", error, unknown
    public static var unknownValue: Self { .unknown }
}

public enum LimitWindowKind: String, OpenEnum {
    case session, weekly, monthly, other
    public static var unknownValue: Self { .other }
}

/// A plan window, such as Claude's 5-hour session or its week.
public struct LimitWindow: Decodable, Hashable, Identifiable, Sendable {
    public var id: String
    @Lenient public var label: String
    @Lenient public var kind: LimitWindowKind
    /// 0–100.
    @Lenient public var usedPercent: Double
    public var resetsAt: Date?

    public init(id: String, label: String, kind: LimitWindowKind = .other, usedPercent: Double, resetsAt: Date? = nil) {
        self.id = id
        self.label = label
        self.kind = kind
        self.usedPercent = usedPercent
        self.resetsAt = resetsAt
    }
}

/// Money or credits left on an account or key.
public struct LimitBalance: Decodable, Hashable, Sendable {
    /// "USD" or "credits".
    public var currency: String
    public var remaining: Double?
    public var limit: Double?
    public var used: Double?
    @Lenient public var label: String

    public init(currency: String = "USD", remaining: Double? = nil, limit: Double? = nil, used: Double? = nil, label: String) {
        self.currency = currency
        self.remaining = remaining
        self.limit = limit
        self.used = used
        self.label = label
    }

    /// Part of the limit used, 0–1, when both sides are known.
    public var usedFraction: Double? {
        guard let limit, limit > 0 else { return nil }
        let u = used ?? remaining.map { limit - $0 }
        return u.map { min(1, max(0, $0 / limit)) }
    }
}

/// Plan limits of one signed-in agent, or the balance of one API key.
public struct ProviderLimits: Decodable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    @Lenient public var kind: UsageKind
    @Lenient public var status: LimitStatus
    public var plan: String?
    @Lenient public var windows: [LimitWindow]
    @Lenient public var balances: [LimitBalance]
    public var error: String?
    public var hint: String?
    public var checkedAt: Date?
    /// API keys only: what Acorn recorded since the 1st of the month.
    public var monthSpendUsd: Double?

    public init(id: String, name: String, kind: UsageKind = .acp, status: LimitStatus = .ok, plan: String? = nil,
                windows: [LimitWindow] = [], balances: [LimitBalance] = [], error: String? = nil, hint: String? = nil,
                checkedAt: Date? = nil, monthSpendUsd: Double? = nil) {
        self.id = id
        self.name = name
        self.kind = kind
        self.status = status
        self.plan = plan
        self.windows = windows
        self.balances = balances
        self.error = error
        self.hint = hint
        self.checkedAt = checkedAt
        self.monthSpendUsd = monthSpendUsd
    }
}

/// `{providers: [ProviderLimits]}`, from `GET /api/usage/limits` and the `usage.limits` event.
public struct UsageLimitsPayload: Decodable, Hashable, Sendable {
    @Lenient public var providers: [ProviderLimits]
    public init(providers: [ProviderLimits] = []) { self.providers = providers }
}
