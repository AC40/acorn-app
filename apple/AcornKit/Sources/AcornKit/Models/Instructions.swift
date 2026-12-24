import Foundation

/// One version of a bot's instructions, with who wrote it.
public struct InstructionVersion: Codable, Hashable, Identifiable, Sendable {
    public struct Writer: Codable, Hashable, Sendable {
        public enum Kind: String, OpenEnum {
            case user, bot, unknown
            public static var unknownValue: Self { .unknown }
        }
        public var kind: Kind
        public var id: String?
        /// The bot's name when it wrote this.
        public var name: String?
        public init(kind: Kind, id: String? = nil, name: String? = nil) {
            self.kind = kind
            self.id = id
            self.name = name
        }
    }
    public var version: Int
    @Lenient public var text: String
    public var author: Writer
    /// The version it brought back.
    public var restoredFrom: Int?
    public var createdAt: Date
    public var id: Int { version }

    public init(version: Int, text: String, author: Writer, restoredFrom: Int? = nil, createdAt: Date) {
        self.version = version
        self.text = text
        self.author = author
        self.restoredFrom = restoredFrom
        self.createdAt = createdAt
    }
}

/// Which memories a bot has in front of it all the time, and which not.
public struct MemoryReach: Decodable, Hashable, Sendable {
    /// A memory that should always be there but does not fit.
    public struct LeftOut: Decodable, Hashable, Identifiable, Sendable {
        public var memory: Memory
        /// What it needs of the budget.
        public var size: Int
        public var id: String { memory.id }

        enum CodingKeys: String, CodingKey { case size }
        public init(from decoder: any Decoder) throws {
            memory = try Memory(from: decoder)
            size = try decoder.container(keyedBy: CodingKeys.self).decode(Int.self, forKey: .size)
        }
        public init(memory: Memory, size: Int) {
            self.memory = memory
            self.size = size
        }
    }
    /// How much text fits, and how much of it is taken.
    public var budget: Int
    public var used: Int
    /// The ids of the memories that are always there.
    public var always: [String]
    public var leftOut: [LeftOut]
    /// How many more the bot finds only when it searches.
    public var searchOnly: Int

    public init(budget: Int, used: Int, always: [String], leftOut: [LeftOut], searchOnly: Int) {
        self.budget = budget
        self.used = used
        self.always = always
        self.leftOut = leftOut
        self.searchOnly = searchOnly
    }
}

/// A file that search found; `line` and `snippet` when the words are in it.
public struct FileHit: Decodable, Hashable, Identifiable, Sendable {
    public var entry: FileEntry
    public var line: Int?
    public var snippet: String?
    public var id: String { entry.path }

    enum CodingKeys: String, CodingKey { case line, snippet }
    public init(from decoder: any Decoder) throws {
        entry = try FileEntry(from: decoder)
        let c = try decoder.container(keyedBy: CodingKeys.self)
        line = try c.decodeIfPresent(Int.self, forKey: .line)
        snippet = try c.decodeIfPresent(String.self, forKey: .snippet)
    }
    public init(entry: FileEntry, line: Int? = nil, snippet: String? = nil) {
        self.entry = entry
        self.line = line
        self.snippet = snippet
    }
}

public struct FileSearchPage: Decodable, Hashable, Sendable {
    public var hits: [FileHit]
    /// There are more than these.
    @Lenient public var truncated: Bool
}
