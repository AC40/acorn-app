import Foundation

public struct HelloEvent: Codable, Hashable, Sendable {
    public var deviceId: String
    @Lenient public var eventSeq: Int
    public var bootId: String?
    public var restoreId: String?
    public var rights: DeviceRights?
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
    public var forUser: Bool?
    public var status: String?
}

public struct IDPayload: Codable, Hashable, Sendable {
    public var id: String
}

public struct RequestIDPayload: Codable, Hashable, Sendable {
    public var requestId: String
}

public struct SkillsChangedEvent: Codable, Hashable, Sendable {
    public var name: String?
    public var action: String?
    public init(name: String? = nil, action: String? = nil) {
        self.name = name
        self.action = action
    }
}

public struct BotCommandsEvent: Codable, Hashable, Sendable {
    public var botId: String
    @Lenient public var commands: [AgentCommand]

    public init(botId: String, commands: [AgentCommand]) {
        self.botId = botId
        self.commands = commands
    }
}

public struct ComputerRequest: Codable, Hashable, Identifiable, Sendable {
    public var requestId: String
    public var botId: String
    @Lenient public var botName: String
    public var action: String
    @Lenient public var params: [String: JSONValue]
    public var threadId: String?
    public var id: String { requestId }

    public init(requestId: String, botId: String, botName: String, action: String, params: [String: JSONValue], threadId: String? = nil) {
        self.requestId = requestId
        self.botId = botId
        self.botName = botName
        self.action = action
        self.params = params
        self.threadId = threadId
    }
}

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
    case approvalReminder(ApprovalReminder)
    case routineUpdated(Routine)
    case routineDeleted(id: String)
    case routineRun(RoutineRun)
    case taskUpdated(BotTask)
    case taskDeleted(id: String)
    case notification(AcornNotification)
    case notificationUpdated(AcornNotification)
    case notificationDeleted(id: String)
    case chatListUpdated(ChatList)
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
    case pageAction(PageActionRun)
    case meetingUpdated(Meeting)
    case meetingSegments(MeetingSegments)
    case meetingDeleted(id: String)
    case meetingSetup(MeetingSetup)
    case meetingsUpcoming
    case computerRequest(ComputerRequest)
    case computerCancel(requestId: String)
    case appleUpdated(AppleOverview)
    case mailUpdated(MailOverview)
    case calendarsUpdated(CalendarOverview)
    case memoryChanged(botId: String?)
    case features(FeatureStates)
    case backupsChanged
    case serverDisk(ServerDisk)
    case resync
    case unknown(type: String)
}

public struct EventEnvelope: Decodable, Sendable {
    public var type: String
    public var seq: Int?
    public var event: ServerEvent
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
        case "approval.reminder": event = .approvalReminder(try d(ApprovalReminder.self))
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
        case "skills.changed": event = .skillsChanged(try d(SkillsChangedEvent.self))
        case "bot.commands": event = .botCommands(try d(BotCommandsEvent.self))
        case "bot.context": event = .botContext(try d(BotContextEvent.self))
        case "side.updated": event = .sideUpdated(try d(SideEvent.self))
        case "usage.limits": event = .usageLimits(try d(UsageLimitsPayload.self))
        case "page.updated": event = .pageUpdated(try d(Page.self))
        case "page.deleted": event = .pageDeleted(try d(PageDeletedEvent.self))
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
        case "calendars.updated": event = .calendarsUpdated(try d(CalendarOverview.self))
        case "memory.changed":
            struct Body: Decodable { var botId: String? }
            event = .memoryChanged(botId: try d(Body.self).botId)
        case "features.updated": event = .features(try d(FeatureStates.self))
        case "backups.changed": event = .backupsChanged
        case "server.disk": event = .serverDisk(try d(ServerDisk.self))
        case "resync": event = .resync
        default: event = .unknown(type: type)
        }
    }
}

public enum ClientMessage: Sendable {
    case computerResponse(ComputerResponse)
    case computerStatus(ComputerCapabilities)
    case appleStatus(AppleReport)

    public func encoded() throws -> Data {
        struct Envelope<D: Encodable>: Encodable { var type: String; var data: D }
        switch self {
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
