import Foundation

// What happens to a turn that fails, the brain that stands in, and the
// session behind a chat. Every field is optional on the wire of an older server.

/// Why a turn ended before it was finished.
public enum RecoveryCause: String, OpenEnum {
    case signedOut = "signed_out"
    case key, limit, spending, model
    case notInstalled = "not_installed"
    case down, interrupted, unknown
    public static var unknownValue: Self { .unknown }
}

public enum RecoveryState: String, OpenEnum {
    /// Nothing happens until the user does something.
    case open
    /// Goes on by itself at `resumeAt`.
    case waiting
    /// Goes on after the running work.
    case queued
    /// A later turn took it up.
    case resumed
    public static var unknownValue: Self { .open }
}

/// The agent or API provider behind a brain.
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

/// What can be done about a failed turn (`data.recovery` of an `error` item).
public struct Recovery: Codable, Hashable, Sendable {
    public struct RoutineRef: Codable, Hashable, Sendable {
        public var id: String
        public var name: String
    }

    public var cause: RecoveryCause
    public var state: RecoveryState
    @Lenient public var canRetry: Bool
    /// Whose brain failed; in a group's thread the member.
    public var botId: String?
    public var brain: Brain
    public var source: BrainSource
    /// How many actions with an effect had already run, and the last of them.
    @Lenient public var ran: Int
    @Lenient public var actions: [String]
    /// Actions that ran when the turn ended: nobody knows whether they took effect.
    @Lenient public var unclear: [String]
    public var resetsAt: Date?
    public var resumeAt: Date?
    /// Why no fallback brain took over, when one was wanted.
    public var note: String?
    public var routine: RoutineRef?
    /// With cause `spending`: the limit, and what could go on without cost.
    public var spending: SpendingStop?
}

/// Which brain takes over when a bot's own one cannot work.
public enum FallbackMode: String, OpenEnum {
    /// The server's fallback brain, if there is one.
    case `default`
    case off
    /// The bot's own choice (`BrainFallback.brain`).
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

/// The brain that stands in for a bot's own one right now.
public struct FallbackNow: Codable, Hashable, Sendable {
    public var brain: Brain
    public var cause: RecoveryCause
    /// When the bot's own brain is asked again, if known.
    public var until: Date?
}

/// How full the session of a bot's chat is, as its brain reported it.
public struct BotContext: Codable, Hashable, Sendable {
    public var usedTokens: Int
    /// Nil when nobody said how much the model holds: then there is no share to show.
    public var windowTokens: Int?
    public var at: Date?

    public init(usedTokens: Int, windowTokens: Int? = nil, at: Date? = nil) {
        self.usedTokens = usedTokens
        self.windowTokens = windowTokens
        self.at = at
    }

    /// 0…1, or nil when the size of the window is not known.
    public var share: Double? {
        guard let windowTokens, windowTokens > 0 else { return nil }
        return min(max(Double(usedTokens) / Double(windowTokens), 0), 1)
    }
}

/// `GET/PUT /api/turn-settings`.
public struct TurnSettings: Codable, Hashable, Sendable {
    /// The fallback brain of bots without their own choice.
    public var fallback: Brain?
    /// Work a limit stopped goes on by itself when the limit starts again.
    @Lenient public var autoResume: Bool

    public init(fallback: Brain? = nil, autoResume: Bool = false) {
        self.fallback = fallback
        self.autoResume = autoResume
    }
}

/// What a switch to another brain keeps (`POST /api/bots/{id}/brain/preview`).
public struct SwitchPreview: Codable, Hashable, Sendable {
    @Lenient public var losesContext: Bool
    /// How many messages the chat's session holds, and how many go along word for word.
    @Lenient public var messages: Int
    @Lenient public var carried: Int
    public var contextTokens: Int?
    /// The old brain writes the summary itself.
    @Lenient public var liveSummary: Bool

    public init(losesContext: Bool, messages: Int = 0, carried: Int = 0, contextTokens: Int? = nil, liveSummary: Bool = false) {
        self.losesContext = losesContext
        self.messages = messages
        self.carried = carried
        self.contextTokens = contextTokens
        self.liveSummary = liveSummary
    }
}

/// A question beside a bot's chat, with a thread and a session of its own.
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

    /// Not asked yet: there is nothing on the server.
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

/// `bot.context`: the session of a bot's chat got fuller, was compacted or is new.
public struct BotContextEvent: Codable, Hashable, Sendable {
    public var botId: String
    public var context: BotContext?
}

/// `side.updated`: a side chat was opened, works, or is closed (nil).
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
/// Where the messages of a side chat went in the bot's chat.
public struct SideMoved: Codable, Hashable, Sendable {
    public var itemId: String
    @Lenient public var seq: Int
}
