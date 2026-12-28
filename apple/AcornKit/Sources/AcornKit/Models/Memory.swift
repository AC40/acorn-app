import Foundation

public enum MemoryKind: String, OpenEnum, CaseIterable {
    case core, fact, episode
    public static var unknownValue: Self { .fact }
}

public enum MemorySource: String, OpenEnum {
    case bot, user, auto, outside, imported
    public static var unknownValue: Self { .bot }
}

public struct Memory: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var botId: String?
    public var kind: MemoryKind
    public var content: String
    @Lenient public var pinned: Bool
    @Lenient public var source: MemorySource
    public var saidBy: String?
    public var past: String?
    public var createdAt: Date
    public var updatedAt: Date
}

public struct MemoryInput: Codable, Hashable, Sendable {
    public var content: String
    public var kind: MemoryKind?
    public init(content: String, kind: MemoryKind? = nil) {
        self.content = content
        self.kind = kind
    }
}

public struct MemoryPatch: Codable, Hashable, Sendable {
    public var content: String?
    public var pinned: Bool?
    public var kind: MemoryKind?
    public init(content: String? = nil, pinned: Bool? = nil, kind: MemoryKind? = nil) {
        self.content = content
        self.pinned = pinned
        self.kind = kind
    }
}

public struct MemoryReach: Decodable, Hashable, Sendable {
    public struct LeftOut: Decodable, Hashable, Identifiable, Sendable {
        public var memory: Memory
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
    public var budget: Int
    public var used: Int
    public var always: [String]
    public var leftOut: [LeftOut]
    public var searchOnly: Int

    public init(budget: Int, used: Int, always: [String], leftOut: [LeftOut], searchOnly: Int) {
        self.budget = budget
        self.used = used
        self.always = always
        self.leftOut = leftOut
        self.searchOnly = searchOnly
    }
}
