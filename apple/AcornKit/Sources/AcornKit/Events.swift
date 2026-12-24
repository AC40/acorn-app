import Foundation

public struct HelloEvent: Codable, Hashable, Sendable {
    public var deviceId: String
    public var serverTime: Date?
    @Lenient public var eventSeq: Int
    /// Changes when the server restarts.
    public var bootId: String?
    /// Changes when a backup was put back: the data went back in time.
    public var restoreId: String?
}

public struct BotStatusEvent: Codable, Hashable, Sendable {
    public var botId: String
    public var status: BotStatus
}

public struct ItemDelta: Codable, Hashable, Sendable {
    public var itemId: String
    public var threadId: String
    @Lenient public var seq: Int
    public var textDelta: String
}

public struct TurnEvent: Codable, Hashable, Sendable {
    public var threadId: String
    public var botId: String
    public var turnId: String
    public var trigger: String?
    /// False on a turn that reads the results of background tasks when a
    /// routine or another bot waits for them, not the user.
    public var forUser: Bool?
    public var status: String?
}

public struct IDPayload: Codable, Hashable, Sendable {
    public var id: String
}

public struct RequestIDPayload: Codable, Hashable, Sendable {
    public var requestId: String
}

/// `skills.changed`: a skill was created, updated or deleted; reload the list.
public struct SkillsChangedEvent: Codable, Hashable, Sendable {
    public var name: String?
    public var action: String?
    public init(name: String? = nil, action: String? = nil) {
        self.name = name
        self.action = action
    }
}

/// `bot.commands`: the bot's agent changed its slash commands. `commands` is
/// the whole new list; nil when the server sent only the bot id (then reload).
public struct BotCommandsEvent: Codable, Hashable, Sendable {
    public var botId: String
    public var commands: [AgentCommand]?

    public init(botId: String, commands: [AgentCommand]?) {
        self.botId = botId
        self.commands = commands
    }

    enum CodingKeys: String, CodingKey { case botId, commands }
    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        botId = try c.decode(String.self, forKey: .botId)
        commands = try? c.decodeIfPresent(LossyArray<AgentCommand>.self, forKey: .commands)?.items
    }
}

public struct ResyncEvent: Codable, Hashable, Sendable {
    public var eventSeq: Int?
    public init(eventSeq: Int? = nil) { self.eventSeq = eventSeq }
}

/// `computer.request`: the server asks this device to act on its computer.
public struct ComputerRequest: Codable, Hashable, Identifiable, Sendable {
    public var requestId: String
    public var botId: String
    @Lenient public var botName: String
    public var action: String
    @Lenient public var params: [String: JSONValue]
    public var id: String { requestId }

    public init(requestId: String, botId: String, botName: String, action: String, params: [String: JSONValue]) {
        self.requestId = requestId
        self.botId = botId
        self.botName = botName
        self.action = action
        self.params = params
    }
}

/// A server → client WebSocket event.
public enum ServerEvent: Hashable, Sendable {
    case hello(HelloEvent)
    case botUpdated(Bot)
    case botDeleted(id: String)
    case botStatus(BotStatusEvent)
    case groupUpdated(BotGroup)
    case groupDeleted(id: String)
    case groupStatus(GroupStatusEvent)
    case itemCreated(Item)
    case itemUpdated(Item)
    case itemDelta(ItemDelta)
    case turnStarted(TurnEvent)
    case turnCompleted(TurnEvent)
    case approvalRequested(ApprovalRequest)
    case approvalResolved(ApprovalRequest)
    case routineUpdated(Routine)
    case routineDeleted(id: String)
    case routineRun(RoutineRun)
    case taskUpdated(BotTask)
    case taskDeleted(id: String)
    case notification(AcornNotification)
    /// A note changed: snoozed, back from a snooze, marked unread, restored.
    case notificationUpdated(AcornNotification)
    case notificationDeleted(id: String)
    case chatListUpdated(ChatList)
    /// Something was deleted, restored or removed for good.
    case deletedChanged
    case agentUpdated(AgentInfo)
    case favoriteModelsUpdated([FavoriteModel])
    case loginUpdated(LoginFlow)
    case connectionUpdated(Connection)
    case channelUpdated(Channel)
    case channelDeleted(id: String)
    case skillsChanged(SkillsChangedEvent)
    case botCommands(BotCommandsEvent)
    case botContext(BotContextEvent)
    case sideUpdated(SideEvent)
    case usageLimits(UsageLimitsPayload)
    case pageUpdated(Page)
    case pageDeleted(PageDeletedEvent)
    case pageData(PageDataEvent)
    case pageAction(PageActionRun)
    case meetingUpdated(Meeting)
    case meetingSegments(MeetingSegments)
    case meetingDeleted(id: String)
    case meetingSetup(MeetingSetup)
    /// The calendar changed: read what comes up again.
    case meetingsUpcoming
    case computerRequest(ComputerRequest)
    case computerCancel(requestId: String)
    case appleUpdated(AppleOverview)
    case mailUpdated(MailOverview)
    case chiefUpdated(botId: String)
    /// A backup was made, deleted, or its progress changed: read again.
    case features(FeatureStates)
    case backupsChanged
    case serverDisk(ServerDisk)
    case resync(ResyncEvent)
    case pong
    case unknown(type: String)
}

/// `{"type": "...", "data": {...}, "seq": n}`.
public struct EventEnvelope: Decodable, Sendable {
    public var type: String
    public var seq: Int?
    public var event: ServerEvent
    /// Set by `EventStream`: the event happened before this connection
    /// opened and is replayed after a reconnect (`since`). It is applied to
    /// the state, but it is no news to tell the user about now.
    public var replayed = false

    enum CodingKeys: String, CodingKey { case type, data, seq }

    public init(type: String, seq: Int?, event: ServerEvent) {
        self.type = type
        self.seq = seq
        self.event = event
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        type = try c.decode(String.self, forKey: .type)
        seq = try c.decodeIfPresent(Int.self, forKey: .seq)
        func d<T: Decodable>(_ t: T.Type) throws -> T { try c.decode(T.self, forKey: .data) }
        switch type {
        case "hello": event = .hello(try d(HelloEvent.self))
        case "bot.updated": event = .botUpdated(try d(Bot.self))
        case "bot.deleted": event = .botDeleted(id: try d(IDPayload.self).id)
        case "bot.status": event = .botStatus(try d(BotStatusEvent.self))
        case "group.updated": event = .groupUpdated(try d(BotGroup.self))
        case "group.deleted": event = .groupDeleted(id: try d(IDPayload.self).id)
        case "group.status": event = .groupStatus(try d(GroupStatusEvent.self))
        case "item.created": event = .itemCreated(try d(Item.self))
        case "item.updated": event = .itemUpdated(try d(Item.self))
        case "item.delta": event = .itemDelta(try d(ItemDelta.self))
        case "turn.started": event = .turnStarted(try d(TurnEvent.self))
        case "turn.completed": event = .turnCompleted(try d(TurnEvent.self))
        case "approval.requested": event = .approvalRequested(try d(ApprovalRequest.self))
        case "approval.resolved": event = .approvalResolved(try d(ApprovalRequest.self))
        case "routine.updated": event = .routineUpdated(try d(Routine.self))
        case "routine.deleted": event = .routineDeleted(id: try d(IDPayload.self).id)
        case "routine.run": event = .routineRun(try d(RoutineRun.self))
        case "task.updated": event = .taskUpdated(try d(BotTask.self))
        case "task.deleted": event = .taskDeleted(id: try d(IDPayload.self).id)
        case "notification": event = .notification(try d(AcornNotification.self))
        case "notification.updated": event = .notificationUpdated(try d(AcornNotification.self))
        case "notification.deleted": event = .notificationDeleted(id: try d(IDPayload.self).id)
        case "chat_list.updated": event = .chatListUpdated(try d(ChatList.self))
        case "deleted.changed": event = .deletedChanged
        case "agent.updated": event = .agentUpdated(try d(AgentInfo.self))
        case "favorite_models.updated": event = .favoriteModelsUpdated(try d(FavoritesAnswer.self).favorites)
        case "login.updated": event = .loginUpdated(try d(LoginFlow.self))
        case "connection.updated": event = .connectionUpdated(try d(Connection.self))
        case "channel.updated": event = .channelUpdated(try d(Channel.self))
        case "channel.deleted": event = .channelDeleted(id: try d(IDPayload.self).id)
        case "skills.changed": event = .skillsChanged((try? d(SkillsChangedEvent.self)) ?? SkillsChangedEvent())
        case "bot.commands": event = .botCommands(try d(BotCommandsEvent.self))
        case "bot.context": event = .botContext(try d(BotContextEvent.self))
        case "side.updated": event = .sideUpdated(try d(SideEvent.self))
        case "usage.limits": event = .usageLimits(try d(UsageLimitsPayload.self))
        case "page.updated": event = .pageUpdated(try d(Page.self))
        case "page.deleted": event = .pageDeleted(try d(PageDeletedEvent.self))
        case "page.data": event = .pageData(try d(PageDataEvent.self))
        case "page.action": event = .pageAction(try d(PageActionRun.self))
        case "meeting.updated": event = .meetingUpdated(try d(Meeting.self))
        case "meeting.segments": event = .meetingSegments(try d(MeetingSegments.self))
        case "meeting.deleted": event = .meetingDeleted(id: try d(IDPayload.self).id)
        case "meetings.setup": event = .meetingSetup(try d(MeetingSetup.self))
        case "meetings.upcoming": event = .meetingsUpcoming
        case "computer.request": event = .computerRequest(try d(ComputerRequest.self))
        case "computer.cancel": event = .computerCancel(requestId: try d(RequestIDPayload.self).requestId)
        case "apple.updated": event = .appleUpdated(try d(AppleOverview.self))
        case "mail.updated": event = .mailUpdated(try d(MailOverview.self))
        case "chief.updated":
            struct Body: Decodable { var botId: String }
            event = .chiefUpdated(botId: try d(Body.self).botId)
        case "features.updated": event = .features(try d(FeatureStates.self))
        case "backups.changed": event = .backupsChanged
        case "server.disk": event = .serverDisk(try d(ServerDisk.self))
        case "resync": event = .resync((try? d(ResyncEvent.self)) ?? ResyncEvent())
        case "pong": event = .pong
        default: event = .unknown(type: type)
        }
    }
}

/// A client → server WebSocket message.
public enum ClientMessage: Sendable {
    case ping
    case computerResponse(ComputerResponse)
    case computerStatus(ComputerCapabilities)
    case appleStatus(AppleReport)

    public func encoded() throws -> Data {
        struct Envelope<D: Encodable>: Encodable { var type: String; var data: D }
        struct Empty: Encodable {}
        switch self {
        case .ping: return try AcornJSON.encoder.encode(Envelope(type: "ping", data: Empty()))
        case .computerResponse(let r): return try AcornJSON.encoder.encode(Envelope(type: "computer.response", data: r))
        case .computerStatus(let c): return try AcornJSON.encoder.encode(Envelope(type: "computer.status", data: c))
        case .appleStatus(let r): return try AcornJSON.encoder.encode(Envelope(type: "apple.status", data: r))
        }
    }
}

public struct ComputerResponse: Codable, Hashable, Sendable {
    public var requestId: String
    public var ok: Bool
    public var result: JSONValue?
    public var error: String?
    /// Why an Apple data request failed ("permission_denied", …).
    public var code: String?

    public init(requestId: String, ok: Bool, result: JSONValue?, error: String?, code: String? = nil) {
        self.requestId = requestId
        self.ok = ok
        self.result = result
        self.error = error
        self.code = code
    }

    public func encode(to encoder: any Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(requestId, forKey: .requestId)
        try c.encode(ok, forKey: .ok)
        try c.encode(result, forKey: .result)
        try c.encode(error, forKey: .error)
        try c.encodeIfPresent(code, forKey: .code)
    }
}
