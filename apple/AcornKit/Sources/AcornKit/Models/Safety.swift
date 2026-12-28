import Foundation

public enum ReviewMode: String, OpenEnum, CaseIterable {
    case decide, suggest, off
    public static var unknownValue: Self { .off }
}

public struct SafetySettings: Codable, Hashable, Sendable {
    public var review: ReviewMode
    @Lenient public var strict: Bool
    public var brain: Brain?

    public init(review: ReviewMode, strict: Bool, brain: Brain? = nil) {
        self.review = review
        self.strict = strict
        self.brain = brain
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(review, forKey: .review)
        try c.encode(strict, forKey: .strict)
        try c.encode(brain, forKey: .brain)
    }

    private enum CodingKeys: String, CodingKey { case review, strict, brain }
}

public enum ReviewDecision: String, OpenEnum {
    case allow, ask, deny
    public static var unknownValue: Self { .ask }
}

public struct ApprovalReview: Codable, Hashable, Sendable {
    public var decision: ReviewDecision
    @Lenient public var reason: String
    public var model: String?
    @Lenient public var failed: Bool
}

public enum AutoDecider: String, OpenEnum {
    case rule, preset, review
    public static var unknownValue: Self { .preset }
}

public struct AutoDecision: Codable, Hashable, Identifiable, Sendable, BotAction {
    public var id: String
    public var at: Date
    public var botId: String
    @Lenient public var threadId: String
    @Lenient public var kind: ApprovalKind
    public var server: String?
    public var tool: String?
    @Lenient public var title: String
    public var summary: String?
    public var preview: String?
    @Lenient public var risk: Risk
    public var decision: ReviewDecision
    public var by: AutoDecider
    public var ruleId: String?
    @Lenient public var reason: String
    @Lenient public var outside: [String]
    public var requestId: String?
    public var itemId: String?
    @Lenient public var overruled: Bool
    public var madeRule: String?
    @Lenient public var ruleChoices: [RuleChoice]
    @Lenient public var endChoices: [RuleEndChoice]

    public var isBlocked: Bool { decision == .deny }
    public var canOverrule: Bool { isBlocked && by == .review && !overruled && requestId != nil }

    public var what: String {
        wish.prefix(1).uppercased() + wish.dropFirst()
    }
}

public struct AutoDecisionPage: Codable, Hashable, Sendable {
    @Lenient public var decisions: [AutoDecision]
    public var next: String?
}

public struct AutoDecisionFilter: Hashable, Sendable {
    public var botId: String?
    public var by: AutoDecider?
    public var decision: ReviewDecision?
    public var query = ""
    public init(botId: String? = nil, by: AutoDecider? = nil, decision: ReviewDecision? = nil, query: String = "") {
        self.botId = botId
        self.by = by
        self.decision = decision
        self.query = query
    }

    public var isOpen: Bool { by == nil && decision == nil && text.isEmpty }
    var text: String { query.trimmingCharacters(in: .whitespacesAndNewlines) }

    func items(before: String?) -> [URLQueryItem] {
        [("botId", botId), ("by", by?.rawValue), ("decision", decision?.rawValue), ("q", text.isEmpty ? nil : text), ("before", before)]
            .compactMap { k, v in v.map { URLQueryItem(name: k, value: $0) } }
    }
}

extension ApprovalRequest {
    public var isBlockedByCheck: Bool { state == .denied && review?.decision == .deny && decidedBy == Self.safetyCheck }
    public static let safetyCheck = "Safety check"
}

public enum OutsideText {
    public static func list(_ names: [String], max: Int = 2) -> String {
        let more = names.count - max
        guard more > 0 else { return names.allOf }
        return String(localized: "\(names.prefix(max).joined(separator: ", ")) and \(more) more")
    }
}
