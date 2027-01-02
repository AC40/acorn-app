#if os(iOS)
import ActivityKit
import Foundation

public struct WorkActivityAttributes: ActivityAttributes {
    public typealias ContentState = WorkState
    public var accountId: String
    public init(accountId: String) { self.accountId = accountId }
}
#endif

import Foundation

public struct WorkBot: Codable, Hashable, Sendable {
    public var phase: WorkState.Phase
    public var chatId: String?
    @Lenient public var isGroup: Bool
    public var name: String?
    public var avatar: Avatar?
    public var approvalId: String?
    public var startedAt: Date

    public init(phase: WorkState.Phase, chatId: String?, isGroup: Bool = false, name: String?, avatar: Avatar?, approvalId: String? = nil, startedAt: Date) {
        self.phase = phase
        self.chatId = chatId
        self.isGroup = isGroup
        self.name = name
        self.avatar = avatar
        self.approvalId = approvalId
        self.startedAt = startedAt
    }

    public var link: DeepLink {
        if let chatId { return isGroup ? .group(chatId) : .bot(chatId) }
        return approvalId.map { .approval($0) } ?? .inbox
    }

    var nameless: WorkBot { WorkBot(phase: phase, chatId: nil, name: nil, avatar: nil, approvalId: approvalId, startedAt: startedAt) }

    var light: WorkBot {
        var b = self
        b.name = name.map { $0.clipped(toBytes: 80) }
        b.avatar = avatar.map { Avatar(colors: Array($0.colors.prefix(3)), seed: $0.seed, shape: $0.shape) }
        return b
    }
}

public struct WorkState: Codable, Hashable, Sendable {
    public enum Phase: String, Codable, Sendable {
        case waiting, working, done
        var rank: Int { switch self { case .waiting: 0; case .working: 1; case .done: 2 } }
    }

    public var bots: [WorkBot]
    public var count: Int
    public var detail: String?
    public var seenAt: Date

    public static let life: TimeInterval = 120
    public static let columns = 4
    public static let maxBytes = 4096

    public init(bots: [WorkBot], count: Int? = nil, detail: String? = nil, seenAt: Date = Date()) {
        self.bots = bots
        self.count = count ?? bots.count
        self.detail = detail
        self.seenAt = seenAt
    }

    private enum CodingKeys: String, CodingKey { case bots, count, detail, seenAt }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        let oneBotOfAnOlderApp = { [try WorkBot(from: decoder)] }
        bots = try c.decodeIfPresent([WorkBot].self, forKey: .bots) ?? oneBotOfAnOlderApp()
        count = try c.decodeIfPresent(Int.self, forKey: .count) ?? bots.count
        detail = try c.decodeIfPresent(String.self, forKey: .detail)
        seenAt = try c.decode(Date.self, forKey: .seenAt)
    }

    public var isDone: Bool { bots.allSatisfy { $0.phase == .done } }
    public var needsUser: Bool { bots.contains { $0.phase == .waiting } }
    public var rest: Int { max(0, count - bots.count) }

    public var link: DeepLink {
        guard let first = bots.first else { return .inbox }
        if bots.count == 1, let id = first.approvalId { return .approval(id) }
        return first.link
    }

    public static func make(chats: [GlanceChat], approvals: [GlanceApproval], startedAt: (GlanceChat) -> Date?, previous: WorkState? = nil, now: Date = Date()) -> WorkState? {
        let busy = chats.filter { $0.state == .working || $0.state == .waiting }
        let old = previous?.bots ?? [], known = Set(old.compactMap(\.chatId))
        func bot(_ c: GlanceChat, since: Date?) -> WorkBot {
            WorkBot(phase: c.state == .waiting ? .waiting : .working, chatId: c.id, isGroup: c.isGroup, name: c.name, avatar: c.avatars.first,
                    approvalId: approvals.first { $0.chatId == c.id }?.id, startedAt: since ?? startedAt(c) ?? now)
        }
        func finished(_ b: WorkBot) -> WorkBot {
            var b = b
            b.phase = .done
            b.approvalId = nil
            return b
        }
        var bots: [WorkBot] = old.compactMap { b in
            guard let id = b.chatId else { return busy.isEmpty ? finished(b) : nil }
            if let c = busy.first(where: { $0.id == id }) { return bot(c, since: b.phase == .done ? nil : b.startedAt) }
            return chats.contains { $0.id == id } ? finished(b) : nil
        }
        bots += busy.filter { !known.contains($0.id) }.map { bot($0, since: nil) }
        guard !bots.isEmpty else { return nil }
        bots = bots.enumerated().sorted { ($0.element.phase.rank, $0.offset) < ($1.element.phase.rank, $1.offset) }.map(\.element)
        var detail: String?
        if bots.count == 1, let c = busy.first { detail = approvals.first { $0.chatId == c.id }?.line ?? c.detail }
        return WorkState(bots: bots, detail: detail, seenAt: now)
    }

    public func forActivity(hides: Bool) -> WorkState {
        let shown = bots.prefix(count > Self.columns ? Self.columns - 1 : Self.columns)
        return WorkState(bots: shown.map { hides ? $0.nameless : $0.light }, count: count, detail: hides ? nil : detail?.clipped(toBytes: 600), seenAt: seenAt)
    }

    public func withAvatars(from glance: Glance?) -> WorkState {
        guard let glance else { return self }
        var s = self
        for i in s.bots.indices {
            if let id = s.bots[i].chatId, let own = glance.chat(id)?.avatars.first { s.bots[i].avatar = own }
        }
        return s
    }

    public func differs(from other: WorkState?) -> Bool {
        guard var other else { return true }
        other.seenAt = seenAt
        return other != self
    }
}

extension String {
    func clipped(toBytes most: Int) -> String {
        guard utf8.count > most else { return self }
        var text = "", size = 0
        for c in self {
            size += c.utf8.count
            guard size <= most - 3 else { break }
            text.append(c)
        }
        return text + "…"
    }
}
