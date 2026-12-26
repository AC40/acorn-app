#if os(iOS)
import ActivityKit
import Foundation

/// The Live Activity while bots work.
///
/// Acorn has no push service, so iOS lets it update the activity only while
/// the app runs. Every state therefore says when it was true (`seenAt`), and
/// the activity becomes stale soon after (`WorkState.life`).
public struct WorkActivityAttributes: ActivityAttributes {
    public typealias ContentState = WorkState
    public var accountId: String
    public init(accountId: String) { self.accountId = accountId }
}
#endif

import Foundation

public struct WorkState: Codable, Hashable, Sendable {
    public enum Phase: String, Codable, Sendable { case working, waiting, done }
    public var phase: Phase
    /// Nil when the app lock hides content.
    public var chatId: String?
    @Lenient public var isGroup: Bool
    public var name: String?
    public var avatar: Avatar?
    /// What it does now, or how it ended.
    public var detail: String?
    public var approvalId: String?
    public var startedAt: Date
    public var seenAt: Date
    /// Other bots that work too.
    public var others: Int

    public init(phase: Phase, chatId: String?, isGroup: Bool = false, name: String?, avatar: Avatar?, detail: String?, approvalId: String? = nil, startedAt: Date, seenAt: Date = Date(), others: Int = 0) {
        self.phase = phase
        self.chatId = chatId
        self.isGroup = isGroup
        self.name = name
        self.avatar = avatar
        self.detail = detail
        self.approvalId = approvalId
        self.startedAt = startedAt
        self.seenAt = seenAt
        self.others = others
    }

    /// So long after the last word from the server the activity stops saying "working".
    public static let life: TimeInterval = 120

    public var link: DeepLink {
        if let approvalId { return .approval(approvalId) }
        if let chatId { return isGroup ? .group(chatId) : .bot(chatId) }
        return .inbox
    }

    /// The state to show for these chats, or nil when nobody works.
    /// - previous: keeps the start time and the chosen bot while it still works.
    public static func make(chats: [GlanceChat], approvals: [GlanceApproval], startedAt: (GlanceChat) -> Date?, previous: WorkState? = nil,
                            hides: Bool, now: Date = Date()) -> WorkState? {
        let busy = chats.filter { $0.state == .working || $0.state == .waiting }
        // One that needs the user comes first, then the one already shown.
        guard let c = busy.first(where: { $0.state == .waiting }) ?? busy.first(where: { $0.id == previous?.chatId }) ?? busy.first else { return nil }
        let approval = approvals.first { $0.chatId == c.id }
        let same = previous?.chatId == c.id || hides
        let start = (same ? previous?.startedAt : nil) ?? startedAt(c) ?? now
        return WorkState(phase: c.state == .waiting ? .waiting : .working, chatId: hides ? nil : c.id, isGroup: !hides && c.isGroup, name: hides ? nil : c.name,
                         avatar: hides ? nil : c.avatars.first, detail: hides ? nil : (approval?.line ?? c.detail), approvalId: approval?.id,
                         startedAt: start, seenAt: now, others: busy.count - 1)
    }
}
