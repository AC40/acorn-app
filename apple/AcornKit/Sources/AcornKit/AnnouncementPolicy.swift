import Foundation

/// Something VoiceOver says at once, without the reader looking for it.
public struct Announcement: Hashable, Sendable {
    public var text: String
    /// Interrupts what is being read: the bot waits, or something failed.
    public var isUrgent: Bool

    public init(_ text: String, isUrgent: Bool = false) {
        self.text = text
        self.isUrgent = isUrgent
    }
}

/// Decides what VoiceOver announces. The same news as the notifications
/// (`NotificationPolicy`), for the case they leave out: the chat on screen.
/// The rest is a system notification, which VoiceOver reads by itself; if
/// those are off, requests and errors of other chats are announced here
/// while the app is in front.
///
/// An answer is announced once, when it is complete: never the streamed words.
public struct AnnouncementPolicy: Sendable {
    private var news = NotificationPolicy()

    public init() {}

    public mutating func handle(_ event: ServerEvent, _ ctx: NotificationPolicy.Context, appIsActive: Bool) -> [Announcement] {
        var all = ctx
        all.focusedBotId = nil
        all.prefs = NotificationPrefs()
        all.isMuted = { _ in false }
        all.isSnoozed = { _ in false }
        return news.handle(event, all).compactMap { action in
            guard case .post(let alert) = action else { return nil }
            if alert.botId != ctx.focusedBotId {
                guard appIsActive, alert.kind != .answer, alert.kind != .note, !ctx.prefs.allows(alert.kind),
                      !ctx.prefs.isMuted(alert.botId), !ctx.isMuted(alert.botId) else { return nil }
            }
            return Self.announcement(alert)
        }
    }

    static func announcement(_ a: LocalAlert) -> Announcement {
        let title = a.kind == .answer ? a.title + " answered" : [a.title, a.subtitle].compactMap { $0 }.joined(separator: ", ")
        return Announcement(a.body.isEmpty ? title : "\(title): \(a.body)", isUrgent: a.kind == .approval || a.kind == .question || a.kind == .error)
    }
}
