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
    public var id: String { name }

    public init(name: String, description: String = "", path: String = "", source: SkillSource = .user,
                createdAt: Date? = nil, updatedAt: Date? = nil, content: String? = nil) {
        self.name = name
        self.description = description
        self.path = path
        self.source = source
        self.createdAt = createdAt
        self.updatedAt = updatedAt
        self.content = content
    }

    enum CodingKeys: String, CodingKey { case name, description, path, source, createdAt, updatedAt, content }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        name = try c.decode(String.self, forKey: .name)
        _description = try c.decode(Lenient<String>.self, forKey: .description)
        _path = try c.decode(Lenient<String>.self, forKey: .path)
        _source = try c.decode(Lenient<SkillSource>.self, forKey: .source)
        // A date the client cannot read leaves the skill usable.
        createdAt = try? c.decodeIfPresent(Date.self, forKey: .createdAt)
        updatedAt = try? c.decodeIfPresent(Date.self, forKey: .updatedAt)
        content = try? c.decodeIfPresent(String.self, forKey: .content)
    }
}

/// `POST /api/skills`: the whole SKILL.md, or an address to fetch it from.
public struct SkillInput: Encodable, Hashable, Sendable {
    public var content: String?
    public var url: String?
    public init(content: String? = nil, url: String? = nil) {
        self.content = content
        self.url = url
    }
}

// MARK: - Agent commands

/// One of an agent's own slash commands (`GET /api/bots/{id}/commands`,
/// from ACP `available_commands_update`). Sent to the agent as `/name args`.
public struct AgentCommand: Codable, Hashable, Identifiable, Sendable {
    /// Without the leading slash.
    public var name: String
    public var description: String
    /// What to type after the name ("[file]"), when it takes input.
    public var hint: String?
    public var id: String { name }

    public init(name: String, description: String = "", hint: String? = nil) {
        self.name = name
        self.description = description
        self.hint = hint
    }

    enum CodingKeys: String, CodingKey { case name, description, hint, input }
    struct Input: Decodable { var hint: String? }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        let raw = try c.decode(String.self, forKey: .name)
        name = raw.hasPrefix("/") ? String(raw.dropFirst()) : raw
        description = (try? c.decodeIfPresent(String.self, forKey: .description)) ?? ""
        // ACP puts the hint in `input.hint`; Acorn's own shape has it at the top.
        let top = try? c.decodeIfPresent(String.self, forKey: .hint)
        let nested = (try? c.decodeIfPresent(Input.self, forKey: .input))?.hint
        let hint = top ?? nested
        self.hint = (hint?.isEmpty ?? true) ? nil : hint
    }

    public func encode(to encoder: any Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(name, forKey: .name)
        try c.encode(description, forKey: .description)
        try c.encode(hint, forKey: .hint)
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
        kind = (try? c.decode(MentionKind.self, forKey: .kind)) ?? .unknown
        id = (try? c.decode(String.self, forKey: .id)) ?? ""
        label = (try? c.decode(String.self, forKey: .label)) ?? id
    }

    /// The id of a file mention.
    public static func fileId(root: FileRoot, path: String) -> String {
        switch root {
        case .shared: return "shared:" + path
        case .bot(let id): return "bot:\(id):" + path
        }
    }
}

// MARK: - Tolerant lists

/// A list that the server may send bare (`[…]`) or wrapped (`{"skills": […]}`).
struct FlexibleList<Element: Decodable>: Decodable {
    var items: [Element]

    struct AnyKey: CodingKey {
        var stringValue: String
        var intValue: Int? { nil }
        init?(stringValue: String) { self.stringValue = stringValue }
        init?(intValue: Int) { nil }
    }

    init(from decoder: any Decoder) throws {
        if let list = try? decoder.singleValueContainer().decode(LossyArray<Element>.self) {
            items = list.items
            return
        }
        let c = try decoder.container(keyedBy: AnyKey.self)
        for key in c.allKeys {
            if let list = try? c.decode(LossyArray<Element>.self, forKey: key) {
                items = list.items
                return
            }
        }
        items = []
    }
}

/// An array that drops the elements it cannot decode instead of failing.
struct LossyArray<Element: Decodable>: Decodable {
    var items: [Element]
    private struct Skip: Decodable {}

    init(from decoder: any Decoder) throws {
        var c = try decoder.unkeyedContainer()
        var out: [Element] = []
        while !c.isAtEnd {
            if let e = try? c.decode(Element.self) { out.append(e) } else { _ = try? c.decode(Skip.self) }
        }
        items = out
    }
}
