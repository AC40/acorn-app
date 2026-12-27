import Foundation

/// The avatar: a tangram of seven tiles in shades of three `colors` (hex strings:
/// middle, dark, light).
public struct Avatar: Codable, Hashable, Sendable {
    public var emoji: String?
    @Lenient public var colors: [String]
    @Lenient public var seed: Int
    /// Which figure the tiles form. Nil for bots from before there were shapes: `seed` picks one.
    public var shape: String?
    /// A shape of the user's own. It goes before `shape`.
    @Lenient public var ownShape: AvatarFigure?
    /// A small square JPEG. It goes before both while the bot rests.
    @Lenient public var picture: Data?

    private enum CodingKeys: String, CodingKey {
        case emoji, colors, seed, shape, picture
        case ownShape = "figure"
    }

    public init(emoji: String? = nil, colors: [String], seed: Int, shape: String? = nil, ownShape: AvatarFigure? = nil, picture: Data? = nil) {
        self.emoji = emoji
        self.colors = colors
        self.seed = seed
        self.shape = shape
        self.ownShape = ownShape
        self.picture = picture
    }

    /// The user made it: no shape from the list.
    public var isOwn: Bool { ownShape != nil || picture != nil }
}

/// A shape made of the seven tiles, drawn by a brain.
public struct AvatarFigure: Codable, Hashable, Sendable {
    public struct Tile: Codable, Hashable, Sendable {
        public var x, y, angle: Double
        public var flip: Bool?
    }

    public struct Eye: Codable, Hashable, Sendable {
        public var tile: String
        public var x, y: Double
    }

    public struct Move: Codable, Hashable, Sendable {
        public var tile: String
        public var x, y, turn: Double
        public var speed: Double?
    }

    @Lenient public var name: String
    /// a, b, c, d, e, square, slant.
    public var tiles: [Tile]
    /// Back to front.
    public var order: [String]
    public var eyes: [Eye]
    public var eyeSize: Double
    /// What moves while the bot speaks, and at rest.
    public var talk, life: [Move]?
}

extension APIClient {
    /// Who draws a shape: the brain of a bot, or one for a bot that is not made yet.
    public enum ShapeMaker: Hashable, Sendable {
        case bot(String)
        case brain(Brain)
    }

    /// One to three shapes for an idea; with `from`, that shape with a change.
    /// Saves nothing.
    public func drawShapes(_ idea: String, by maker: ShapeMaker, from: AvatarFigure? = nil, change: String? = nil) async throws -> [AvatarFigure] {
        struct Body: Encodable { var idea: String; var botId: String?; var brain: Brain?; var from: AvatarFigure?; var change: String? }
        struct Answer: Decodable { @Lenient var shapes: [AvatarFigure] }
        var body = Body(idea: idea, from: from, change: change)
        switch maker {
        case .bot(let id): body.botId = id
        case .brain(let brain): body.brain = brain
        }
        let answer: Answer = try await request(.post, "/api/avatar-shapes", body: body, timeout: 270)
        return answer.shapes
    }
}

public enum BrainKind: String, OpenEnum {
    case acp, api, unknown
    public static var unknownValue: Self { .unknown }
}

/// What thinks for a bot: an ACP agent or an API-key provider, plus a model
/// and options such as effort.
public struct Brain: Codable, Hashable, Sendable {
    public var kind: BrainKind
    public var agentId: String?
    public var provider: String?
    public var model: String?
    public var options: [String: String]?

    public init(kind: BrainKind, agentId: String? = nil, provider: String? = nil, model: String? = nil, options: [String: String]? = nil) {
        self.kind = kind
        self.agentId = agentId
        self.provider = provider
        self.model = model
        self.options = options
    }

    public static func acp(_ agentId: String, model: String? = nil, options: [String: String]? = nil) -> Brain {
        Brain(kind: .acp, agentId: agentId, model: model, options: options)
    }

    public static func api(_ provider: String, model: String? = nil, options: [String: String]? = nil) -> Brain {
        Brain(kind: .api, provider: provider, model: model, options: options)
    }

    /// The agent id or provider id.
    public var sourceId: String? { kind == .acp ? agentId : provider }

    /// True when both name the same agent or provider (a model change only).
    public func sameSource(as other: Brain) -> Bool { kind == other.kind && sourceId == other.sourceId }
}

public struct BotPermissions: Codable, Hashable, Sendable {
    @Lenient public var manageBots: Bool
    @Lenient public var useComputer: Bool
    @Lenient public var shell: Bool
    @Lenient public var network: Bool
    @Lenient public var messageBots: Bool
    /// nil on an older server. `network` follows it.
    public var internet: InternetAccess?
    /// The websites for `.sites`, with their subdomains.
    public var sites: [String]?

    public init(manageBots: Bool = false, useComputer: Bool = false, shell: Bool = true, network: Bool = true, messageBots: Bool = true) {
        self.manageBots = manageBots
        self.useComputer = useComputer
        self.shell = shell
        self.network = network
        self.messageBots = messageBots
    }
}

public enum ApprovalPreset: String, OpenEnum, CaseIterable {
    case autonomous, balanced, careful
    public static var unknownValue: Self { .balanced }
}

public enum BotState: String, OpenEnum {
    case idle, thinking, working
    case waitingApproval = "waiting_approval"
    case offline, error
    public static var unknownValue: Self { .idle }

    /// The bot is busy with a turn.
    public var isBusy: Bool { self == .thinking || self == .working || self == .waitingApproval }
}

/// What a busy bot does right now, for its avatar.
public enum BotDoing: String, OpenEnum {
    case reading, writing, computer, unknown
    public static var unknownValue: Self { .unknown }
}

public struct BotStatus: Codable, Hashable, Sendable {
    /// `detail` while the bot waits for the answer to a question, not for an approval.
    /// The word of the server, in English.
    public static let asksDetail = "Waiting for your answer"
    public var state: BotState
    public var detail: String?
    /// Nil while it thinks, for other tools, and from an older server.
    public var doing: BotDoing?
    @Lenient public var queueLength: Int
    public var currentTurnId: String?
    /// Items of the waiting inputs, in the order they will run.
    @Lenient public var queue: [String]
    /// The running turn takes a queued message without stopping.
    @Lenient public var canSteer: Bool
    /// Routine runs that work next to the chat.
    @Lenient public var beside: [BesideRun]
    /// Turns in which it talks with the user while the one of
    /// `currentTurnId` goes on.
    @Lenient public var answers: [AnswerNow]
    /// A message sent now is answered at once, although the bot works.
    @Lenient public var free: Bool

    public init(state: BotState, detail: String? = nil, queueLength: Int = 0, currentTurnId: String? = nil,
                queue: [String] = [], canSteer: Bool = false, beside: [BesideRun] = [], doing: BotDoing? = nil,
                answers: [AnswerNow] = [], free: Bool = false) {
        self.state = state
        self.detail = detail
        self.queueLength = queueLength
        self.currentTurnId = currentTurnId
        self.queue = queue
        self.canSteer = canSteer
        self.beside = beside
        self.doing = doing
        self.answers = answers
        self.free = free
    }
}

/// An answer the bot gives beside its work (`BotStatus.answers`).
public struct AnswerNow: Codable, Hashable, Sendable {
    public var turnId: String
    public var state: BotState
    public var detail: String?
    public var doing: BotDoing?

    public init(turnId: String, state: BotState, detail: String? = nil, doing: BotDoing? = nil) {
        self.turnId = turnId
        self.state = state
        self.detail = detail
        self.doing = doing
    }

    /// The same as the status of a bot that does nothing else.
    public var status: BotStatus { BotStatus(state: state, detail: detail, currentTurnId: turnId, doing: doing) }
}

public struct Bot: Codable, Hashable, Identifiable, Sendable, ChatRow {
    public var id: String
    public var handle: String
    public var name: String
    @Lenient public var role: String
    public var avatar: Avatar
    @Lenient public var instructions: String
    public var brain: Brain
    public var permissions: BotPermissions
    @Lenient public var approvalPreset: ApprovalPreset
    @Lenient public var connectionIds: [String]
    /// nil = the bot may use all secrets.
    public var secretIds: [String]?
    public var status: BotStatus
    public var threadId: String
    public var createdAt: Date
    public var updatedAt: Date
    @Lenient public var unreadCount: Int
    /// How far the thread was read (an item's `seq`). Nil from an older server.
    public var lastReadSeq: Int?
    public var lastItemPreview: String?
    public var lastActivityAt: Date?
    /// Who takes over when the brain cannot work; nil = the server's default.
    public var fallback: BrainFallback?
    /// Set while another brain stands in.
    public var fallbackNow: FallbackNow?
    /// How full the session is; nil when the brain does not say.
    public var context: BotContext?
    /// Its own voice; nil = the one in Settings › Voice.
    public var voice: BotVoice?
    /// Its own limits; nil = the ones for all bots.
    public var limits: BotLimits?
}

/// `POST /api/bots` body, and the base of partial updates.
public struct BotInput: Codable, Hashable, Sendable {
    public var name: String
    public var handle: String?
    public var role: String
    public var avatar: Avatar
    public var instructions: String
    public var brain: Brain?
    public var permissions: BotPermissions?
    public var approvalPreset: ApprovalPreset?
    public var connectionIds: [String]?
    public var secretIds: [String]?
    public var fallback: BrainFallback?

    public init(name: String, handle: String? = nil, role: String = "", avatar: Avatar, instructions: String = "", brain: Brain? = nil,
                permissions: BotPermissions? = nil, approvalPreset: ApprovalPreset? = nil, connectionIds: [String]? = nil, secretIds: [String]? = nil) {
        self.name = name
        self.handle = handle
        self.role = role
        self.avatar = avatar
        self.instructions = instructions
        self.brain = brain
        self.permissions = permissions
        self.approvalPreset = approvalPreset
        self.connectionIds = connectionIds
        self.secretIds = secretIds
    }
}

/// `PATCH /api/bots/{id}`: only set fields are sent. `secretIds` uses
/// `.some(nil)` to send an explicit null (= all secrets).
public struct BotPatch: Encodable, Sendable {
    public var name: String?
    public var role: String?
    public var avatar: Avatar?
    public var instructions: String?
    public var permissions: BotPermissions?
    public var approvalPreset: ApprovalPreset?
    public var connectionIds: [String]?
    public var secretIds: [String]??
    public var fallback: BrainFallback?
    /// `.some(nil)`: back to the voice in Settings.
    public var voice: BotVoice??
    /// Replaces the own limits; an empty one goes back to the ones for all.
    public var limits: BotLimits?

    public init(name: String? = nil, role: String? = nil, avatar: Avatar? = nil, instructions: String? = nil, permissions: BotPermissions? = nil,
                approvalPreset: ApprovalPreset? = nil, connectionIds: [String]? = nil, secretIds: [String]?? = nil, fallback: BrainFallback? = nil,
                voice: BotVoice?? = nil, limits: BotLimits? = nil) {
        self.name = name
        self.role = role
        self.avatar = avatar
        self.instructions = instructions
        self.permissions = permissions
        self.approvalPreset = approvalPreset
        self.connectionIds = connectionIds
        self.secretIds = secretIds
        self.fallback = fallback
        self.voice = voice
        self.limits = limits
    }

    enum CodingKeys: String, CodingKey { case name, role, avatar, instructions, permissions, approvalPreset, connectionIds, secretIds, fallback, voice, limits }

    public func encode(to encoder: any Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encodeIfPresent(name, forKey: .name)
        try c.encodeIfPresent(role, forKey: .role)
        try c.encodeIfPresent(avatar, forKey: .avatar)
        try c.encodeIfPresent(instructions, forKey: .instructions)
        try c.encodeIfPresent(permissions, forKey: .permissions)
        try c.encodeIfPresent(approvalPreset, forKey: .approvalPreset)
        try c.encodeIfPresent(connectionIds, forKey: .connectionIds)
        try c.encodeIfPresent(fallback, forKey: .fallback)
        try c.encodeIfPresent(limits, forKey: .limits)
        if let secretIds {
            if let ids = secretIds { try c.encode(ids, forKey: .secretIds) } else { try c.encodeNil(forKey: .secretIds) }
        }
        if let voice {
            if let v = voice { try c.encode(v, forKey: .voice) } else { try c.encodeNil(forKey: .voice) }
        }
    }
}

public struct BotTemplate: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    @Lenient public var role: String
    @Lenient public var instructions: String
    public var avatar: Avatar
    public var permissions: BotPermissions?
    @Lenient public var suggestedRoutines: [RoutineInput]
}
