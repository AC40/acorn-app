import Foundation

// MARK: - Skills

public enum SkillSource: String, OpenEnum {
    case user, bot, unknown
    public static var unknownValue: Self { .unknown }
}

/// An installed skill (`GET /api/skills`). `content` (the whole SKILL.md) is
/// only in `GET /api/skills/{name}`.
public struct Skill: Codable, Hashable, Identifiable, Sendable {
    public var name: String
    @Lenient public var description: String
    @Lenient public var path: String
    @Lenient public var source: SkillSource
    public var createdAt: Date?
    public var updatedAt: Date?
    public var content: String?
    /// Where it was imported from; nil when it was written, or came as a file.
    public var origin: SkillOrigin?
    /// Its files, only in `GET /api/skills/{name}`. Nil from an older server.
    public var files: [SkillFile]?
    public var id: String { name }

    public init(name: String, description: String = "", path: String = "", source: SkillSource = .user,
                createdAt: Date? = nil, updatedAt: Date? = nil, content: String? = nil, origin: SkillOrigin? = nil, files: [SkillFile]? = nil) {
        self.name = name
        self.description = description
        self.path = path
        self.source = source
        self.createdAt = createdAt
        self.updatedAt = updatedAt
        self.content = content
        self.origin = origin
        self.files = files
    }
}

/// `POST /api/skills`: the whole SKILL.md, or an address to fetch it from.
public struct SkillInput: Encodable, Hashable, Sendable {
    public var content: String
    public init(content: String) { self.content = content }
}

// MARK: - Agent commands

/// One of an agent's own slash commands (`GET /api/bots/{id}/commands`,
/// from ACP `available_commands_update`). Sent to the agent as `/name args`.
public struct AgentCommand: Codable, Hashable, Identifiable, Sendable {
    /// Without the leading slash.
    public var name: String
    @Lenient public var description: String
    /// What to type after the name ("[file]"), when it takes input.
    public var hint: String?
    public var id: String { name }

    public init(name: String, description: String = "", hint: String? = nil) {
        self.name = name
        self.description = description
        self.hint = hint
    }
}

// MARK: - Mentions

public enum MentionKind: String, OpenEnum, CaseIterable {
    case bot, file, routine, skill, connection, unknown
    public static var unknownValue: Self { .unknown }
}

/// Something tagged with `@` in a message. File ids are `shared:/path` or
/// `bot:<botId>:/path`.
public struct Mention: Codable, Hashable, Sendable {
    public var kind: MentionKind
    public var id: String
    public var label: String

    public init(kind: MentionKind, id: String, label: String) {
        self.kind = kind
        self.id = id
        self.label = label
    }

    /// The text that stands for it in the message.
    public var token: String { "@" + label }

    enum CodingKeys: String, CodingKey { case kind, id, label }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        kind = try c.decodeIfPresent(MentionKind.self, forKey: .kind) ?? .unknown
        id = try c.decodeIfPresent(String.self, forKey: .id) ?? ""
        label = try c.decodeIfPresent(String.self, forKey: .label) ?? id
    }

    /// The id of a file mention.
    public static func fileId(root: FileRoot, path: String) -> String {
        switch root {
        case .shared: return "shared:" + path
        case .bot(let id): return "bot:\(id):" + path
        }
    }
}
