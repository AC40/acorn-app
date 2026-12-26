import Foundation

public struct AcornNotification: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var botId: String?
    public var title: String
    @Lenient public var body: String
    public var itemId: String?
    public var createdAt: Date
    @Lenient public var read: Bool
    /// Out of the way until then; nil when it is not snoozed.
    public var snoozedUntil: Date?
    /// When its last snooze ended: it is listed as if it came in then.
    public var returnedAt: Date?

    public var sortDate: Date { max(createdAt, returnedAt ?? createdAt) }
}
