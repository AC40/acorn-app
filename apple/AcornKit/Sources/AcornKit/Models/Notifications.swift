import Foundation

public struct AcornNotification: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var botId: String?
    public var title: String
    @Lenient public var body: String
    public var itemId: String?
    public var createdAt: Date
    @Lenient public var read: Bool
    public var snoozedUntil: Date?
    public var returnedAt: Date?

    public var sortDate: Date { max(createdAt, returnedAt ?? createdAt) }
}
