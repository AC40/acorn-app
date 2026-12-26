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
