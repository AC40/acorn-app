import Foundation

// MARK: - Usage report (`GET /api/usage`)

/// The time span of a usage report. Days are days in the user's time zone.
public enum UsageRange: String, CaseIterable, Identifiable, Sendable {
    case today, week = "7d", thirtyDays = "30d", month
    public var id: String { rawValue }
    public var title: String {
        switch self {
        case .today: "Today"
        case .week: "7 days"
        case .thirtyDays: "30 days"
        case .month: "Month"
        }
    }
}

/// Token and cost sums. `inputTokens` is input without the cache.
public struct UsageTotals: Codable, Hashable, Sendable {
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

    public init(inputTokens: Int = 0, outputTokens: Int = 0, cacheReadTokens: Int = 0, cacheWriteTokens: Int = 0,
                totalTokens: Int? = nil, turns: Int = 0, costUsd: Double = 0, costEstimated: Bool = false,
                unpricedTurns: Int = 0, agentCostUsd: Double = 0) {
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
    }

    enum CodingKeys: String, CodingKey {
        case inputTokens, outputTokens, cacheReadTokens, cacheWriteTokens, totalTokens, turns, costUsd, costEstimated, unpricedTurns, agentCostUsd
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        _inputTokens = try c.decode(Lenient<Int>.self, forKey: .inputTokens)
        _outputTokens = try c.decode(Lenient<Int>.self, forKey: .outputTokens)
        _cacheReadTokens = try c.decode(Lenient<Int>.self, forKey: .cacheReadTokens)
        _cacheWriteTokens = try c.decode(Lenient<Int>.self, forKey: .cacheWriteTokens)
        _totalTokens = try c.decode(Lenient<Int>.self, forKey: .totalTokens)
        _turns = try c.decode(Lenient<Int>.self, forKey: .turns)
        _costUsd = try c.decode(Lenient<Double>.self, forKey: .costUsd)
        _costEstimated = try c.decode(Lenient<Bool>.self, forKey: .costEstimated)
        _unpricedTurns = try c.decode(Lenient<Int>.self, forKey: .unpricedTurns)
        _agentCostUsd = try c.decode(Lenient<Double>.self, forKey: .agentCostUsd)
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
        id = (try? c.decodeIfPresent(String.self, forKey: .id)) ?? ""
        name = (try? c.decodeIfPresent(String.self, forKey: .name)) ?? ""
        kind = try? c.decodeIfPresent(UsageKind.self, forKey: .kind)
        provider = try? c.decodeIfPresent(String.self, forKey: .provider)
        totals = try UsageTotals(from: decoder)
    }
}

public struct UsageReport: Decodable, Hashable, Sendable {
    public var range: String
    public var from: Date?
    public var to: Date?
    /// IANA name of the user's time zone, which the days follow.
    public var timeZone: String
    public var totals: UsageTotals
    public var days: [UsageDay]
    public var byBot: [UsageGroup]
    public var byModel: [UsageGroup]
    public var byProvider: [UsageGroup]
    public var byRoutine: [UsageGroup]
    /// The day the price table was last checked ("YYYY-MM-DD").
    public var pricesAsOf: String?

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

    enum CodingKeys: String, CodingKey { case range, from, to, timeZone, totals, days, byBot, byModel, byProvider, byRoutine, pricesAsOf }
    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        range = (try? c.decodeIfPresent(String.self, forKey: .range)) ?? ""
        from = try? c.decodeIfPresent(Date.self, forKey: .from)
        to = try? c.decodeIfPresent(Date.self, forKey: .to)
        timeZone = (try? c.decodeIfPresent(String.self, forKey: .timeZone)) ?? TimeZone.current.identifier
        totals = (try? c.decodeIfPresent(UsageTotals.self, forKey: .totals)) ?? UsageTotals()
        func list<T: Decodable>(_ key: CodingKeys) -> [T] { (try? c.decodeIfPresent(LossyArray<T>.self, forKey: key))?.items ?? [] }
        days = list(.days)
        byBot = list(.byBot)
        byModel = list(.byModel)
        byProvider = list(.byProvider)
        byRoutine = list(.byRoutine)
        pricesAsOf = try? c.decodeIfPresent(String.self, forKey: .pricesAsOf)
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
    public var label: String
    public var kind: LimitWindowKind
    /// 0–100.
    public var usedPercent: Double
    public var resetsAt: Date?
    public var windowMinutes: Int?

    public init(id: String, label: String, kind: LimitWindowKind = .other, usedPercent: Double, resetsAt: Date? = nil, windowMinutes: Int? = nil) {
        self.id = id
        self.label = label
        self.kind = kind
        self.usedPercent = usedPercent
        self.resetsAt = resetsAt
        self.windowMinutes = windowMinutes
    }

    enum CodingKeys: String, CodingKey { case id, label, kind, usedPercent, resetsAt, windowMinutes }
    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = (try? c.decodeIfPresent(String.self, forKey: .id)) ?? UUID().uuidString
        label = (try? c.decodeIfPresent(String.self, forKey: .label)) ?? ""
        kind = (try? c.decodeIfPresent(LimitWindowKind.self, forKey: .kind)) ?? .other
        usedPercent = min(100, max(0, (try? c.decodeIfPresent(Double.self, forKey: .usedPercent)) ?? 0))
        resetsAt = try? c.decodeIfPresent(Date.self, forKey: .resetsAt)
        windowMinutes = try? c.decodeIfPresent(Int.self, forKey: .windowMinutes)
    }
}

/// Money or credits left on an account or key.
public struct LimitBalance: Decodable, Hashable, Sendable {
    /// "USD" or "credits".
    public var currency: String
    public var remaining: Double?
    public var limit: Double?
    public var used: Double?
    public var label: String

    public init(currency: String = "USD", remaining: Double? = nil, limit: Double? = nil, used: Double? = nil, label: String) {
        self.currency = currency
        self.remaining = remaining
        self.limit = limit
        self.used = used
        self.label = label
    }

    enum CodingKeys: String, CodingKey { case currency, remaining, limit, used, label }
    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        currency = (try? c.decodeIfPresent(String.self, forKey: .currency)) ?? "USD"
        remaining = try? c.decodeIfPresent(Double.self, forKey: .remaining)
        limit = try? c.decodeIfPresent(Double.self, forKey: .limit)
        used = try? c.decodeIfPresent(Double.self, forKey: .used)
        label = (try? c.decodeIfPresent(String.self, forKey: .label)) ?? ""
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
    public var kind: UsageKind
    public var status: LimitStatus
    public var plan: String?
    public var windows: [LimitWindow]
    public var balances: [LimitBalance]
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

    enum CodingKeys: String, CodingKey { case id, name, kind, status, plan, windows, balances, error, hint, checkedAt, monthSpendUsd }
    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = (try? c.decodeIfPresent(String.self, forKey: .name)) ?? id
        kind = (try? c.decodeIfPresent(UsageKind.self, forKey: .kind)) ?? .unknown
        status = (try? c.decodeIfPresent(LimitStatus.self, forKey: .status)) ?? .unknown
        plan = try? c.decodeIfPresent(String.self, forKey: .plan)
        windows = (try? c.decodeIfPresent(LossyArray<LimitWindow>.self, forKey: .windows))?.items ?? []
        balances = (try? c.decodeIfPresent(LossyArray<LimitBalance>.self, forKey: .balances))?.items ?? []
        error = try? c.decodeIfPresent(String.self, forKey: .error)
        hint = try? c.decodeIfPresent(String.self, forKey: .hint)
        checkedAt = try? c.decodeIfPresent(Date.self, forKey: .checkedAt)
        monthSpendUsd = try? c.decodeIfPresent(Double.self, forKey: .monthSpendUsd)
    }
}

/// `{providers: [ProviderLimits]}`, from `GET /api/usage/limits` and the `usage.limits` event.
public struct UsageLimitsPayload: Decodable, Hashable, Sendable {
    public var providers: [ProviderLimits]
    public init(providers: [ProviderLimits] = []) { self.providers = providers }
    enum CodingKeys: String, CodingKey { case providers }
    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        providers = (try? c.decodeIfPresent(LossyArray<ProviderLimits>.self, forKey: .providers))?.items ?? []
    }
}
