import Foundation

// What the widgets, the share sheet, Siri and the Live Activity show of the
// server: small copies of a few fields, no messages.

/// A bot or a group, in short.
public struct GlanceChat: Codable, Hashable, Identifiable, Sendable {
    public enum State: String, OpenEnum {
        case idle, working, waiting, offline, error
        public static var unknownValue: Self { .idle }
    }

    public var id: String
    @Lenient public var isGroup: Bool
    public var name: String
    @Lenient public var handle: String
    @Lenient public var role: String
    /// A bot's own; a group has those of its first members.
    @Lenient public var avatars: [Avatar]
    public var threadId: String
    @Lenient public var state: State
    /// What it does now ("Reading 3 files"), when it says so.
    public var detail: String?
    @Lenient public var unread: Int
    public var preview: String?
    public var activeAt: Date?
    /// Hidden or snoozed in the list.
    @Lenient public var away: Bool

    public init(id: String, isGroup: Bool = false, name: String, handle: String = "", role: String = "", avatars: [Avatar], threadId: String = "",
                state: State = .idle, detail: String? = nil, unread: Int = 0, preview: String? = nil, activeAt: Date? = nil, away: Bool = false) {
        self.id = id
        self.isGroup = isGroup
        self.name = name
        self.handle = handle
        self.role = role
        self.avatars = avatars
        self.threadId = threadId
        self.state = state
        self.detail = detail
        self.unread = unread
        self.preview = preview
        self.activeAt = activeAt
        self.away = away
    }

    public var link: DeepLink { isGroup ? .group(id) : .bot(id) }
}

public struct GlanceApproval: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var chatId: String
    public var botName: String
    public var avatar: Avatar?
    /// Finishes "<Bot> wants to …", or the question itself.
    public var text: String
    @Lenient public var isQuestion: Bool
    @Lenient public var isSerious: Bool
    public var createdAt: Date
    public var expiresAt: Date?
    /// A line of its own, below the bot's name.
    public var line: String { isQuestion ? text : "Wants to " + text }

    public init(id: String, chatId: String, botName: String, avatar: Avatar?, text: String, isQuestion: Bool = false, isSerious: Bool = false,
                createdAt: Date, expiresAt: Date? = nil) {
        self.id = id
        self.chatId = chatId
        self.botName = botName
        self.avatar = avatar
        self.text = text
        self.isQuestion = isQuestion
        self.isSerious = isSerious
        self.createdAt = createdAt
        self.expiresAt = expiresAt
    }

    public var link: DeepLink { .approval(id) }
}

public struct GlanceRoutine: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    public var botId: String
    public var botName: String
    public var avatar: Avatar?
    public var nextRunAt: Date?
    @Lenient public var schedule: String
    @Lenient public var isRunning: Bool
    @Lenient public var isOn: Bool

    public init(id: String, name: String, botId: String, botName: String, avatar: Avatar?, nextRunAt: Date?, schedule: String = "",
                isRunning: Bool = false, isOn: Bool = true) {
        self.id = id
        self.name = name
        self.botId = botId
        self.botName = botName
        self.avatar = avatar
        self.nextRunAt = nextRunAt
        self.schedule = schedule
        self.isRunning = isRunning
        self.isOn = isOn
    }

    public var link: DeepLink { .routine(id) }
}

/// Everything the widgets show, at one moment.
public struct Glance: Codable, Hashable, Sendable {
    public var accountId: String
    public var date: Date
    /// Most recently active first, as in the list of bots.
    @Lenient public var chats: [GlanceChat]
    /// Oldest first: it has waited longest.
    @Lenient public var approvals: [GlanceApproval]
    /// By their next run; those without one come last.
    @Lenient public var routines: [GlanceRoutine]

    public init(accountId: String, date: Date = Date(), chats: [GlanceChat] = [], approvals: [GlanceApproval] = [], routines: [GlanceRoutine] = []) {
        self.accountId = accountId
        self.date = date
        self.chats = chats
        self.approvals = approvals
        self.routines = routines
    }

    /// Chats with news, without the hidden and snoozed ones.
    public var unread: [GlanceChat] { chats.filter { $0.unread > 0 && !$0.away } }
    public var unreadCount: Int { unread.reduce(0) { $0 + $1.unread } }
    public func chat(_ id: String) -> GlanceChat? { chats.first { $0.id == id } }

    /// Routines that will run by themselves, the next one first.
    public func upcoming(at now: Date = Date()) -> [GlanceRoutine] {
        routines.filter { $0.isOn && ($0.isRunning || ($0.nextRunAt.map { $0 > now } ?? false)) }
    }

    /// The same things are shown, also when it was made at another time.
    public func looksLike(_ other: Glance?) -> Bool {
        guard var o = other else { return false }
        o.date = date
        return o == self
    }
}

extension Glance {
    public init(accountId: String, date: Date = Date(), bots: [Bot], groups: [BotGroup] = [], approvals: [ApprovalRequest] = [],
                routines: [Routine] = [], chatList: ChatList = ChatList()) {
        let byId = Dictionary(bots.map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a })
        let waiting = approvals.filter { $0.state == .pending }
        let waitingThreads = Set(waiting.map(\.threadId))
        func away(_ id: String) -> Bool {
            let p = chatList.place(id)
            return p.hidden || p.isSnoozed(at: date)
        }
        func state(_ s: BotState, _ thread: String) -> GlanceChat.State {
            if waitingThreads.contains(thread) { return .waiting }
            return switch s {
            case .idle: .idle
            case .thinking, .working: .working
            case .waitingApproval: .waiting
            case .offline: .offline
            case .error: .error
            }
        }
        var list: [(chat: GlanceChat, date: Date)] = bots.map { b in
            (GlanceChat(id: b.id, name: b.name, handle: b.handle, role: b.role, avatars: [b.avatar], threadId: b.threadId,
                        state: state(b.status.state, b.threadId), detail: b.status.detail, unread: b.unreadCount,
                        preview: Self.line(b.lastItemPreview), activeAt: b.lastActivityAt, away: away(b.id)), b.sortDate)
        }
        list += groups.map { g in
            (GlanceChat(id: g.id, isGroup: true, name: g.name, role: "Group of \(g.memberIds.count) bots",
                        avatars: g.memberIds.prefix(3).compactMap { byId[$0]?.avatar }, threadId: g.threadId,
                        state: state(g.status.state, g.threadId), detail: g.status.detail, unread: g.unreadCount,
                        preview: Self.line(g.lastItemPreview), activeAt: g.lastActivityAt, away: away(g.id)), g.sortDate)
        }
        let chatOfThread = Dictionary(list.map { ($0.chat.threadId, $0.chat) }, uniquingKeysWith: { a, _ in a })
        self.init(accountId: accountId, date: date,
                  chats: list.sorted { $0.date > $1.date }.map(\.chat),
                  approvals: waiting.sorted { $0.createdAt < $1.createdAt }.map { a in
                      GlanceApproval(id: a.id, chatId: chatOfThread[a.threadId]?.id ?? a.botId, botName: byId[a.botId]?.name ?? "A bot",
                                     avatar: byId[a.botId]?.avatar, text: Self.line(a.isPermission ? a.wish : a.title) ?? "",
                                     isQuestion: !a.isPermission, isSerious: a.isSerious, createdAt: a.createdAt, expiresAt: a.expiresAt)
                  },
                  routines: routines.map { r in
                      GlanceRoutine(id: r.id, name: r.name, botId: r.botId, botName: byId[r.botId]?.name ?? "", avatar: byId[r.botId]?.avatar,
                                    nextRunAt: r.enabled ? r.nextRunAt : nil, schedule: r.humanSchedule, isRunning: r.running, isOn: r.enabled)
                  }.sorted { ($0.nextRunAt ?? .distantFuture, $0.name) < ($1.nextRunAt ?? .distantFuture, $1.name) })
    }

    /// One short line: the files stay small, and a widget shows no more.
    static func line(_ text: String?) -> String? {
        guard let text else { return nil }
        let flat = text.split(whereSeparator: \.isNewline).joined(separator: " ").trimmingCharacters(in: .whitespaces)
        return flat.isEmpty ? nil : String(flat.prefix(180))
    }
}

extension AcornStore {
    /// What the widgets show of this store.
    public var glance: Glance {
        Glance(accountId: account.id, bots: bots, groups: groups, approvals: pendingApprovals, routines: routines, chatList: chatList)
    }
}

// MARK: - Loading

/// What a widget has to show.
public enum GlanceResult: Hashable, Sendable {
    /// `isLive` is false when the server could not be reached: the glance is
    /// then the last one the app or a widget saved.
    case ready(Glance, isLive: Bool)
    /// No server is paired.
    case signedOut
    /// The server refused this device.
    case refused
    /// The app lock hides everything.
    case hidden
    /// No server, and nothing saved.
    case unreachable

    public var glance: Glance? {
        if case .ready(let g, _) = self { return g }
        return nil
    }
}

public struct GlanceLoader: Sendable {
    let space: SharedSpace
    let credentials: (any CredentialStore)?
    let transport: any HTTPTransport

    public init(space: SharedSpace = .current, credentials: (any CredentialStore)? = SharedCredentialStore.current,
                transport: any HTTPTransport = URLSessionTransport.brief) {
        self.space = space
        self.credentials = credentials
        self.transport = transport
    }

    public func load(now: Date = Date()) async -> GlanceResult {
        guard !space.settings.lock.hidesOutside else { return .hidden }
        guard let account = SharedAccount.active(in: space, credentials: credentials) else {
            // The keychain is closed until the first unlock after a restart.
            return saved(space.settings.activeAccount) ?? .signedOut
        }
        do {
            let glance = try await Self.fetch(account, transport: transport, now: now)
            // The user may have turned the lock on meanwhile.
            guard !space.settings.lock.hidesOutside else { return .hidden }
            space.write(glance, to: .glance)
            return .ready(glance, isLive: true)
        } catch {
            if AcornError.from(error).isUnauthorized { return .refused }
            return saved(account.id) ?? .unreachable
        }
    }

    private func saved(_ account: String?) -> GlanceResult? {
        guard let account, let g: Glance = space.read(.glance), g.accountId == account else { return nil }
        return .ready(g, isLive: false)
    }

    /// Reads the lists. The bots must arrive; an older server may not have the rest.
    public static func fetch(_ account: ServerAccount, transport: any HTTPTransport, now: Date = Date()) async throws -> Glance {
        let api = APIClient(baseURL: account.serverURL, token: account.token, transport: transport)
        async let groups = try? api.groups()
        async let approvals = api.approvals(state: "pending")
        async let routines = try? api.routines()
        async let arranged = try? api.chatList()
        let bots = try await api.bots()
        return Glance(accountId: account.id, date: now, bots: bots, groups: await groups ?? [], approvals: try await approvals,
                      routines: await routines ?? [], chatList: await arranged ?? ChatList())
    }
}

extension URLSessionTransport {
    /// For extensions and intents: they have only seconds to answer.
    public static let brief: URLSessionTransport = {
        let c = URLSessionConfiguration.ephemeral
        c.timeoutIntervalForRequest = 10
        c.timeoutIntervalForResource = 15
        c.waitsForConnectivity = false
        return URLSessionTransport(session: URLSession(configuration: c))
    }()
}

/// The names for the picker of the share sheet, when the server is away.
public struct ShareChats: Codable, Hashable, Sendable {
    public var accountId: String
    @Lenient public var chats: [GlanceChat]
    public init(accountId: String, chats: [GlanceChat]) {
        self.accountId = accountId
        self.chats = chats
    }
}
