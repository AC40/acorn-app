import Foundation

public struct Secret: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    @Lenient public var label: String
    @Lenient public var description: String
    public var botIds: [String]?
    @Lenient public var valueHint: String
    public var createdAt: Date
    public var updatedAt: Date
    public var lastUsedAt: Date?
    @Lenient public var useCount: Int
}

public struct SecretInput: Encodable, Sendable {
    public var name: String
    public var label: String
    public var value: String?
    public var description: String
    public var botIds: [String]?

    public init(name: String, label: String, value: String?, description: String, botIds: [String]?) {
        self.name = name
        self.label = label
        self.value = value
        self.description = description
        self.botIds = botIds
    }

    enum CodingKeys: String, CodingKey { case name, label, value, description, botIds }

    public func encode(to encoder: any Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(name, forKey: .name)
        try c.encode(label, forKey: .label)
        try c.encodeIfPresent(value, forKey: .value)
        try c.encode(description, forKey: .description)
        try c.encode(botIds, forKey: .botIds)
    }
}
