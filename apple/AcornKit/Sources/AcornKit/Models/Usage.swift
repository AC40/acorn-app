import Foundation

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

public struct UsageTotals: Codable, Hashable, Sendable, HasDefaultValue {
    public static var defaultValue: Self { Self() }

    @Lenient public var inputTokens: Int
    @Lenient public var outputTokens: Int
    @Lenient public var cacheReadTokens: Int
    @Lenient public var cacheWriteTokens: Int
    @Lenient public var totalTokens: Int
    @Lenient public var turns: Int
    @Lenient public var costUsd: Double
    @Lenient public var costEstimated: Bool
    @Lenient public var unpricedTurns: Int
    @Lenient public var agentCostUsd: Double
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

    public var cacheTokens: Int { cacheReadTokens + cacheWriteTokens }
}

public struct UsageDay: Decodable, Hashable, Identifiable, Sendable {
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
    @Lenient public var timeZone: String
    @Lenient public var totals: UsageTotals
    @Lenient public var days: [UsageDay]
    @Lenient public var byBot: [UsageGroup]
    @Lenient public var byModel: [UsageGroup]
    @Lenient public var byProvider: [UsageGroup]
    @Lenient public var byRoutine: [UsageGroup]
    public var pricesAsOf: String?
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

public enum LimitStatus: String, OpenEnum {
    case ok, notReported = "not_reported", error, unknown
    public static var unknownValue: Self { .unknown }
}

public enum LimitWindowKind: String, OpenEnum {
    case session, weekly, monthly, other
    public static var unknownValue: Self { .other }
}

public struct LimitWindow: Decodable, Hashable, Identifiable, Sendable {
    public var id: String
    @Lenient public var label: String
    @Lenient public var kind: LimitWindowKind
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

public struct LimitBalance: Decodable, Hashable, Sendable {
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

    public var usedFraction: Double? {
        guard let limit, limit > 0 else { return nil }
        let u = used ?? remaining.map { limit - $0 }
        return u.map { min(1, max(0, $0 / limit)) }
    }
}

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

public struct UsageLimitsPayload: Decodable, Hashable, Sendable {
    @Lenient public var providers: [ProviderLimits]
    public init(providers: [ProviderLimits] = []) { self.providers = providers }
}
