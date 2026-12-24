import Foundation

// The safety check ("The safety check" in docs/PROTOCOL.md): a second, small
// model that looks at risky actions while nobody watches, and the list of
// what was decided without a person.

/// How much the safety check may do.
public enum ReviewMode: String, OpenEnum, CaseIterable {
    case decide, suggest, off
    public static var unknownValue: Self { .off }
}

/// `GET/PATCH /api/safety`.
public struct SafetySettings: Codable, Hashable, Sendable {
    public var review: ReviewMode
    /// Checks risky actions again once a bot has read other people's text.
    @Lenient public var strict: Bool
    /// The model of the check; nil = a small one of the bot's own source.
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
        // null is a value here: back to the bot's own.
        try c.encode(brain, forKey: .brain)
    }

    private enum CodingKeys: String, CodingKey { case review, strict, brain }
}

public enum ReviewDecision: String, OpenEnum {
    case allow, ask, deny
    public static var unknownValue: Self { .ask }
}

/// What the safety check said about a request.
public struct ApprovalReview: Codable, Hashable, Sendable {
    public var decision: ReviewDecision
    @Lenient public var reason: String
    public var model: String?
    /// It gave no usable answer; `reason` says why.
    @Lenient public var failed: Bool
}

/// Who decided without a person.
public enum AutoDecider: String, OpenEnum {
    case rule, preset, review
    public static var unknownValue: Self { .preset }
}

/// One action that ran, or was stopped, without a person.
public struct AutoDecision: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var at: Date
    public var botId: String
    @Lenient public var threadId: String
    @Lenient public var kind: String
    public var server: String?
    public var tool: String?
    @Lenient public var title: String
    public var summary: String?
    public var preview: String?
    @Lenient public var risk: Risk
    public var decision: ReviewDecision
    public var by: AutoDecider
    public var ruleId: String?
    /// The check's sentence, or the name of the rule or preset.
    @Lenient public var reason: String
    /// Whose text the bot had read by then.
    @Lenient public var outside: [String]
    /// The card in the thread, when there is one, and its item.
    public var requestId: String?
    public var itemId: String?
    @Lenient public var overruled: Bool
    public var madeRule: String?
    /// Only in the answer for one decision.
    @Lenient public var ruleChoices: [RuleChoice]
    public var noRule: String?

    public var isBlocked: Bool { decision == .deny }
    /// The safety check stopped it, and the user has not allowed it since.
    public var canOverrule: Bool { isBlocked && by == .review && !overruled && requestId != nil }
    public var isCommand: Bool { kind == "execute" || tool == "computer_shell" || tool == "computer_applescript" }

    /// "Run a command on the server".
    public var what: String {
        let s = summary.flatMap { $0.isEmpty ? nil : $0 } ?? ToolTitle.approvalTitle(title, server: server, tool: tool)
        return s.prefix(1).uppercased() + s.dropFirst()
    }

    /// The preview, when it says more than `what`.
    public var extraPreview: String? {
        guard let p = preview?.trimmingCharacters(in: .whitespacesAndNewlines), !p.isEmpty, isCommand || !(what.contains(p) || what.contains(ToolTitle.shortPath(p))) else { return nil }
        return p
    }
}

public struct AutoDecisionPage: Codable, Hashable, Sendable {
    @Lenient public var decisions: [AutoDecision]
    /// Goes into `before` for the next page.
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

    /// Nothing is left out (a list of one bot is still "all" of that bot).
    public var isOpen: Bool { by == nil && decision == nil && text.isEmpty }
    var text: String { query.trimmingCharacters(in: .whitespacesAndNewlines) }

    func items(before: String?) -> [URLQueryItem] {
        [("botId", botId), ("by", by?.rawValue), ("decision", decision?.rawValue), ("q", text.isEmpty ? nil : text), ("before", before)]
            .compactMap { k, v in v.map { URLQueryItem(name: k, value: $0) } }
    }
}

extension ApprovalRequest {
    /// The safety check stopped this, and the user has not allowed it since.
    public var isBlockedByCheck: Bool { state == .denied && review?.decision == .deny && decidedBy == Self.safetyCheck }
    /// `decidedBy` of what no person saw.
    public static let safetyCheck = "Safety check"
}

/// Names of sources as one phrase: "example.com, a mail from Mira and 2 more".
public enum OutsideText {
    public static func list(_ names: [String], max: Int = 2) -> String {
        let more = names.count - max
        guard more > 0 else { return names.formatted(.list(type: .and).locale(Locale(identifier: "en_US"))) }
        return names.prefix(max).joined(separator: ", ") + " and \(more) more"
    }
}
