import Foundation

// What happens to a turn that fails, the brain that stands in, and the
// session behind a chat. Every field is optional on the wire of an older server.

/// Why a turn ended before it was finished.
public enum RecoveryCause: String, OpenEnum {
    case signedOut = "signed_out"
    case key, limit, model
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

// MARK: - API

extension APIClient {
    public func retryItem(_ id: String) async throws -> Item { try await request(.post, "/api/items/\(Self.esc(id))/retry", body: Empty()) }
    public func setRecovery(_ id: String, auto: Bool) async throws -> Item {
        struct Body: Encodable { var auto: Bool }
        return try await request(.post, "/api/items/\(Self.esc(id))/recovery", body: Body(auto: auto))
    }
    public func turnSettings() async throws -> TurnSettings { try await request(.get, "/api/turn-settings") }
    public func saveTurnSettings(_ s: TurnSettings) async throws -> TurnSettings { try await request(.put, "/api/turn-settings", body: s) }

    /// True when it waits for the running turn.
    public func compactSession(bot id: String) async throws -> Bool {
        try await request(.post, "/api/bots/\(Self.esc(id))/session/compact", body: Empty(), as: QueuedAnswer.self).queued
    }
    public func freshSession(bot id: String) async throws -> Bool {
        try await request(.post, "/api/bots/\(Self.esc(id))/session/fresh", body: Empty(), as: QueuedAnswer.self).queued
    }
    public func undoFreshSession(bot id: String) async throws { try await send(.post, "/api/bots/\(Self.esc(id))/session/fresh/undo", body: Empty()) }
    public func previewSwitch(bot id: String, to brain: Brain) async throws -> SwitchPreview {
        struct Body: Encodable { var brain: Brain }
        return try await request(.post, "/api/bots/\(Self.esc(id))/brain/preview", body: Body(brain: brain))
    }

    public func side(bot id: String) async throws -> SideChat? { try await request(.get, "/api/bots/\(Self.esc(id))/side", as: SideEnvelope.self).side }
    public func askSide(bot id: String, _ body: SendMessageRequest) async throws -> SideAnswer { try await request(.post, "/api/bots/\(Self.esc(id))/side", body: body) }
    public func moveSide(_ id: String) async throws -> SideMoved { try await request(.post, "/api/side/\(Self.esc(id))/move", body: Empty()) }
    public func closeSide(_ id: String) async throws { try await send(.delete, "/api/side/\(Self.esc(id))") }
}

// MARK: - Store

extension AcornStore {
    /// False on a server older than these functions.
    public var turnsSupported: Bool { turnSettings != nil }

    // MARK: Turns that failed

    /// The bot goes on with the work of a failed turn.
    public func retry(_ item: Item) async throws { apply(.itemUpdated(try await api.retryItem(item.id))) }

    /// Goes on by itself when the limit starts again, or not.
    public func setAutoResume(_ item: Item, _ on: Bool) async throws { apply(.itemUpdated(try await api.setRecovery(item.id, auto: on))) }

    /// Reads the settings for turns that fail. They stay nil on an older server.
    public func loadTurnSettings() async {
        if let s = try? await api.turnSettings() { turnSettings = s }
    }

    public func saveTurnSettings(_ s: TurnSettings) async throws {
        let before = turnSettings
        turnSettings = s
        do { turnSettings = try await api.saveTurnSettings(s) } catch {
            turnSettings = before
            throw AcornError.from(error)
        }
    }

    /// Whether an agent or provider can be used now (it is in the catalog of ready brains).
    public func isReady(_ brain: Brain) -> Bool {
        brain.kind == .acp ? brains.agents.contains { $0.id == brain.agentId } : brains.providers.contains { $0.id == brain.provider }
    }

    /// The brain that would stand in for a bot: its own choice, or the server's.
    public func fallbackBrain(for bot: Bot) -> Brain? {
        let brain: Brain? = switch bot.fallback?.mode ?? .default {
        case .off: nil
        case .own: bot.fallback?.brain
        case .default: turnSettings?.fallback
        }
        return brain.flatMap { $0.sameSource(as: bot.brain) && $0.model == bot.brain.model ? nil : $0 }
    }

    // MARK: The session

    /// True when it waits for the running turn.
    @discardableResult
    public func compactSession(botId: String) async throws -> Bool { try await api.compactSession(bot: botId) }
    @discardableResult
    public func freshSession(botId: String) async throws -> Bool { try await api.freshSession(bot: botId) }
    public func undoFreshSession(botId: String) async throws { try await api.undoFreshSession(bot: botId) }

    /// What a switch loses, or nil when the server is too old to say.
    public func previewSwitch(botId: String, to brain: Brain) async throws -> SwitchPreview? {
        do { return try await api.previewSwitch(bot: botId, to: brain) } catch {
            let e = AcornError.from(error)
            if e.status == 404 { return nil }
            throw e
        }
    }

    // MARK: Side questions

    /// The side chat of a bot; a draft while nothing was asked.
    public func side(of botId: String) -> SideChat { sides[botId] ?? .draft(botId: botId) }

    func side(ownerId: String) -> SideChat? { sides.values.first { $0.id == ownerId } }

    public func loadSide(botId: String) async {
        do { setSide(try await api.side(bot: botId), botId: botId) } catch {
            if AcornError.from(error).status != 404 { report(error) }
        }
    }

    func setSide(_ side: SideChat?, botId: String) { sides[botId] = side }

    /// The server opened the side chat for its first question: what else was
    /// written on the side goes there too.
    func sideOpened(_ answer: SideAnswer) {
        let draft = SideChat.draft(botId: answer.side.botId), next = thread(for: answer.side)
        next.upsert(answer.item)
        outbox.move(from: draft.threadId, to: next)
        if !openDrafts[draft.threadId].isEmpty {
            openDrafts[answer.side.threadId] = openDrafts[draft.threadId]
            openDrafts[draft.threadId] = MessageDraft()
        }
        setSide(answer.side, botId: answer.side.botId)
    }

    /// Puts the side chat's messages into the bot's chat.
    public func moveSide(_ side: SideChat) async throws -> SideMoved {
        let moved = try await api.moveSide(side.id)
        // What could not be sent on the side stays with the user.
        if let bot = bot(side.botId) { outbox.move(from: side.threadId, to: thread(for: bot)) }
        setSide(nil, botId: side.botId)
        return moved
    }

    public func closeSide(_ side: SideChat) async throws {
        if !side.isDraft { try await api.closeSide(side.id) }
        for m in outbox.messages(thread: side.threadId) { outbox.delete(m.id) }
        setSide(nil, botId: side.botId)
    }

    /// A bot-shaped stand-in for a side chat, for the views made for a bot's
    /// thread. Never sent to the server.
    public func standIn(for side: SideChat) -> Bot {
        let bot = bot(side.botId)
        return Bot(id: side.id, handle: side.id, name: bot?.name ?? "Bot", role: "",
                   avatar: bot?.avatar ?? Avatar(colors: ["#C9A27E", "#8FA98B", "#7E9CC9"], seed: 7), instructions: "",
                   brain: bot?.brain ?? Brain(kind: .unknown), permissions: bot?.permissions ?? BotPermissions(),
                   approvalPreset: bot?.approvalPreset ?? .balanced, connectionIds: [], secretIds: nil, status: side.status,
                   threadId: side.threadId, createdAt: side.createdAt, updatedAt: side.createdAt, unreadCount: 0, lastItemPreview: nil, lastActivityAt: nil)
    }
}
