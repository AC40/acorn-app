import Foundation

public enum RecoveryCause: String, OpenEnum {
    case signedOut = "signed_out"
    case key, limit, spending, model
    case notInstalled = "not_installed"
    case down, interrupted, unknown
    public static var unknownValue: Self { .unknown }
}

public enum RecoveryState: String, OpenEnum {
    case open
    case waiting
    case queued
    case resumed
    public static var unknownValue: Self { .open }
}

public struct BrainSource: Codable, Hashable, Sendable {
    public var kind: String
    public var id: String
    public var name: String
    public var isAgent: Bool { kind == "agent" }

    public init(kind: String, id: String, name: String) {
        self.kind = kind
        self.id = id
        self.name = name
    }
}

public struct Recovery: Codable, Hashable, Sendable {
    public struct RoutineRef: Codable, Hashable, Sendable {
        public var id: String
        public var name: String
    }

    public var cause: RecoveryCause
    public var state: RecoveryState
    @Lenient public var canRetry: Bool
    public var botId: String?
    public var brain: Brain
    public var source: BrainSource
    @Lenient public var ran: Int
    @Lenient public var actions: [String]
    @Lenient public var unclear: [String]
    public var resetsAt: Date?
    public var resumeAt: Date?
    public var note: String?
    public var routine: RoutineRef?
    public var spending: SpendingStop?
}

public enum FallbackMode: String, OpenEnum {
    case `default`
    case off
    case own
    public static var unknownValue: Self { .default }
}

public struct BrainFallback: Codable, Hashable, Sendable {
    public var mode: FallbackMode
    public var brain: Brain?

    public init(mode: FallbackMode, brain: Brain? = nil) {
        self.mode = mode
        self.brain = brain
    }

    public static func own(_ brain: Brain) -> Self { .init(mode: .own, brain: brain) }
}

public struct FallbackNow: Codable, Hashable, Sendable {
    public var brain: Brain
    public var cause: RecoveryCause
    public var until: Date?
}

public struct BotContext: Codable, Hashable, Sendable {
    public var usedTokens: Int
    public var windowTokens: Int?
    public var at: Date?

    public init(usedTokens: Int, windowTokens: Int? = nil, at: Date? = nil) {
        self.usedTokens = usedTokens
        self.windowTokens = windowTokens
        self.at = at
    }

    public var share: Double? {
        guard let windowTokens, windowTokens > 0 else { return nil }
        return min(max(Double(usedTokens) / Double(windowTokens), 0), 1)
    }
}

public struct TurnSettings: Codable, Hashable, Sendable {
    public var fallback: Brain?
    @Lenient public var autoResume: Bool

    public init(fallback: Brain? = nil, autoResume: Bool = false) {
        self.fallback = fallback
        self.autoResume = autoResume
    }
}

public struct SwitchPreview: Codable, Hashable, Sendable {
    @Lenient public var losesContext: Bool
    @Lenient public var messages: Int
    @Lenient public var carried: Int
    public var contextTokens: Int?
    @Lenient public var liveSummary: Bool

    public init(losesContext: Bool, messages: Int = 0, carried: Int = 0, contextTokens: Int? = nil, liveSummary: Bool = false) {
        self.losesContext = losesContext
        self.messages = messages
        self.carried = carried
        self.contextTokens = contextTokens
        self.liveSummary = liveSummary
    }
}

public struct SideChat: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var botId: String
    public var threadId: String
    public var createdAt: Date
    public var status: BotStatus

    public init(id: String, botId: String, threadId: String, createdAt: Date = Date(), status: BotStatus = BotStatus(state: .idle)) {
        self.id = id
        self.botId = botId
        self.threadId = threadId
        self.createdAt = createdAt
        self.status = status
    }

    public var isDraft: Bool { threadId.hasPrefix(Self.draftPrefix) }
    static let draftPrefix = "side-draft-"
    init?(draftThread id: String) {
        guard id.hasPrefix(Self.draftPrefix) else { return nil }
        self = .draft(botId: String(id.dropFirst(Self.draftPrefix.count)))
    }
    static func draft(botId: String) -> SideChat {
        SideChat(id: draftPrefix + botId, botId: botId, threadId: draftPrefix + botId, createdAt: .distantPast)
    }
}

public struct BotContextEvent: Codable, Hashable, Sendable {
    public var botId: String
    public var context: BotContext?
}

public struct SideEvent: Codable, Hashable, Sendable {
    public var botId: String
    public var side: SideChat?
}

struct QueuedAnswer: Codable, Sendable { @Lenient var queued: Bool }
struct SideEnvelope: Codable, Sendable { var side: SideChat? }
public struct SideAnswer: Codable, Sendable {
    public var side: SideChat
    public var item: Item
}
public struct SideMoved: Codable, Hashable, Sendable {
    public var itemId: String
    @Lenient public var seq: Int
}
