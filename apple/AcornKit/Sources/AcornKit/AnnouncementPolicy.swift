import Foundation

public struct Announcement: Hashable, Sendable {
    public var text: String
    public var isUrgent: Bool

    public init(_ text: String, isUrgent: Bool = false) {
        self.text = text
        self.isUrgent = isUrgent
    }
}

public struct AnnouncementPolicy: Sendable {
    private var news = NotificationPolicy()

    public init() {}

    public mutating func handle(_ event: ServerEvent, _ ctx: NotificationPolicy.Context, appIsActive: Bool) -> [Announcement] {
        var all = ctx
        all.focusedBotId = nil
        all.prefs = NotificationPrefs()
        all.isMuted = { _ in false }
        return news.handle(event, all).compactMap { action in
            guard case .post(let alert) = action else { return nil }
            if alert.botId != ctx.focusedBotId {
                guard appIsActive, alert.kind != .answer, alert.kind != .note, !ctx.prefs.allows(alert.kind),
                      !ctx.isMuted(alert.botId) else { return nil }
            }
            return Self.announcement(alert)
        }
    }

    static func announcement(_ a: LocalAlert) -> Announcement {
        let title = a.kind == .answer ? String(localized: "\(a.title) answered") : [a.title, a.subtitle].compactMap { $0 }.joined(separator: ", ")
        return Announcement(a.body.isEmpty ? title : "\(title): \(a.body)", isUrgent: a.kind == .approval || a.kind == .question || a.kind == .error)
    }
}
