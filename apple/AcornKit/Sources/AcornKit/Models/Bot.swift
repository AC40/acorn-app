import Foundation

public struct Avatar: Codable, Hashable, Sendable {
    public var emoji: String?
    @Lenient public var colors: [String]
    @Lenient public var seed: Int
    public var shape: String?
    @Lenient public var ownShape: AvatarFigure?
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

    public var isOwn: Bool { ownShape != nil || picture != nil }
}

public struct AvatarFigure: Codable, Hashable, Sendable {
    public struct Tile: Codable, Hashable, Sendable {
        public var x, y, angle: Double
        public var flip: Bool?
        public var size, tone: Double?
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
    public var tiles: [Tile]
    public var order: [String]
    public var eyes: [Eye]
    public var eyeSize: Double
    public var talk, life: [Move]?
}

extension APIClient {
    public enum ShapeMaker: Hashable, Sendable {
        case bot(String)
        case brain(Brain)
    }

    public func drawShapes(_ idea: String, by maker: ShapeMaker, again: Bool = false, from: AvatarFigure? = nil, change: String? = nil) async throws -> [AvatarFigure] {
        struct Body: Encodable { var idea: String; var botId: String?; var brain: Brain?; var again: Bool?; var from: AvatarFigure?; var change: String? }
        struct Answer: Decodable { @Lenient var shapes: [AvatarFigure] }
        var body = Body(idea: idea, again: again ? true : nil, from: from, change: change)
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

    public var sourceId: String? { kind == .acp ? agentId : provider }

    public func sameSource(as other: Brain) -> Bool { kind == other.kind && sourceId == other.sourceId }
}

public struct BotPermissions: Codable, Hashable, Sendable {
    @Lenient public var manageBots: Bool
    @Lenient public var useComputer: Bool
    @Lenient public var shell: Bool
    @Lenient public var network: Bool
    @Lenient public var messageBots: Bool
    public var internet: InternetAccess?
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

    public var isBusy: Bool { self == .thinking || self == .working || self == .waitingApproval }
}

public enum BotDoing: String, OpenEnum {
    case reading, writing, computer, unknown
    public static var unknownValue: Self { .unknown }
}

public struct BotStatus: Codable, Hashable, Sendable {
    public static let asksDetail = "Waiting for your answer"
    public var state: BotState
    public var detail: String?
    public var doing: BotDoing?
    @Lenient public var queueLength: Int
    public var currentTurnId: String?
    @Lenient public var queue: [String]
    @Lenient public var canSteer: Bool
    @Lenient public var beside: [BesideRun]
    @Lenient public var answers: [AnswerNow]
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
    public var secretIds: [String]?
    public var status: BotStatus
    public var threadId: String
    public var createdAt: Date
    public var updatedAt: Date
    @Lenient public var unreadCount: Int
    public var lastReadSeq: Int?
    public var lastItemPreview: String?
    public var lastActivityAt: Date?
    public var fallback: BrainFallback?
    public var fallbackNow: FallbackNow?
    public var context: BotContext?
    public var voice: BotVoice?
    public var limits: BotLimits?
}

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
    public var voice: BotVoice??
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
