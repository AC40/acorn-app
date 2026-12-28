import Foundation

public struct GroupStatus: Codable, Hashable, Sendable {
    public var state: BotState
    public var botId: String?
    public var detail: String?
    public var doing: BotDoing?
    @Lenient public var queueLength: Int
    public var currentTurnId: String?

    public init(state: BotState = .idle, botId: String? = nil, detail: String? = nil, queueLength: Int = 0, currentTurnId: String? = nil, doing: BotDoing? = nil) {
        self.state = state
        self.botId = botId
        self.detail = detail
        self.queueLength = queueLength
        self.currentTurnId = currentTurnId
        self.doing = doing
    }

    public var botStatus: BotStatus {
        BotStatus(state: state, detail: detail, queueLength: queueLength, currentTurnId: currentTurnId, doing: doing)
    }
}

public protocol ChatRow {
    var threadId: String { get }
    var updatedAt: Date { get }
    var unreadCount: Int { get set }
    var lastReadSeq: Int? { get set }
    var lastItemPreview: String? { get set }
    var lastActivityAt: Date? { get set }
}

extension ChatRow {
    public var sortDate: Date { lastActivityAt ?? updatedAt }
}

public struct BotGroup: Codable, Hashable, Identifiable, Sendable, ChatRow {
    public var id: String
    @Lenient public var name: String
    @Lenient public var memberIds: [String]
    @Lenient public var maxAnswers: Int
    public var threadId: String
    public var status: GroupStatus
    public var createdAt: Date
    public var updatedAt: Date
    @Lenient public var unreadCount: Int
    public var lastReadSeq: Int?
    public var lastItemPreview: String?
    public var lastActivityAt: Date?

    public init(id: String, name: String, memberIds: [String], maxAnswers: Int = 3, threadId: String, status: GroupStatus = GroupStatus(),
                createdAt: Date, updatedAt: Date, unreadCount: Int = 0, lastItemPreview: String? = nil, lastActivityAt: Date? = nil) {
        self.id = id
        self.name = name
        self.memberIds = memberIds
        self.maxAnswers = maxAnswers
        self.threadId = threadId
        self.status = status
        self.createdAt = createdAt
        self.updatedAt = updatedAt
        self.unreadCount = unreadCount
        self.lastItemPreview = lastItemPreview
        self.lastActivityAt = lastActivityAt
    }

    public static let maxNameLength = 80

    public static func defaultName(_ names: [String]) -> String {
        guard let first = names.first else { return "Group" }
        for shown in stride(from: min(names.count, 3), through: 1, by: -1) {
            let rest = names.count - shown
            let list = names.prefix(shown)
            let name = rest > 0 ? list.joined(separator: ", ") + " and \(rest) more"
                : shown == 1 ? first : list.dropLast().joined(separator: ", ") + " and " + list.last!
            if name.unicodeScalars.count <= maxNameLength { return name }
        }
        let more = names.count > 1 ? " and \(names.count - 1) more" : ""
        return String(String.UnicodeScalarView(first.unicodeScalars.prefix(maxNameLength - 1 - more.count))) + "…" + more
    }

    public static let minMembers = 2
    public static let maxMembers = 10
    public static let defaultMaxAnswers = 3
}

public struct GroupInput: Codable, Hashable, Sendable {
    public var name: String?
    public var memberIds: [String]?
    public var maxAnswers: Int?

    public init(name: String? = nil, memberIds: [String]? = nil, maxAnswers: Int? = nil) {
        self.name = name
        self.memberIds = memberIds
        self.maxAnswers = maxAnswers
    }
}

public struct GroupStatusEvent: Codable, Hashable, Sendable {
    public var groupId: String
    public var status: GroupStatus
}

public enum ChatEntry: Hashable, Identifiable, Sendable {
    case bot(Bot)
    case group(BotGroup)

    public var id: String {
        switch self {
        case .bot(let b): b.id
        case .group(let g): g.id
        }
    }

    public var sortDate: Date {
        switch self {
        case .bot(let b): b.sortDate
        case .group(let g): g.sortDate
        }
    }

    public var name: String {
        switch self {
        case .bot(let b): b.name
        case .group(let g): g.name
        }
    }
}

extension AcornStore {
    public func standIn(for group: BotGroup) -> Bot {
        let lead = bot(group.memberIds.first)
        let count = group.memberIds.count
        return Bot(id: group.id, handle: group.id, name: group.name, role: String(localized: "Group of \(count) bots"),
                   avatar: lead?.avatar ?? Avatar(colors: ["#C9A27E", "#8FA98B", "#7E9CC9"], seed: 7), instructions: "",
                   brain: lead?.brain ?? Brain(kind: .unknown), permissions: BotPermissions(), approvalPreset: .balanced,
                   connectionIds: [], secretIds: nil, status: group.status.botStatus, threadId: group.threadId,
                   createdAt: group.createdAt, updatedAt: group.updatedAt, unreadCount: group.unreadCount,
                   lastItemPreview: group.lastItemPreview, lastActivityAt: group.lastActivityAt)
    }
}
