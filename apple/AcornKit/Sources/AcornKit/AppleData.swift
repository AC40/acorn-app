import Foundation

public enum AppleKind: String, Codable, CaseIterable, Hashable, Identifiable, Sendable {
    case calendar, reminders, contacts, notes, mail, messages, location, health
    public var id: String { rawValue }

    public static let onMac: [AppleKind] = [.calendar, .reminders, .contacts, .notes, .mail, .messages]
    public static let onPhone: [AppleKind] = [.calendar, .reminders, .contacts, .location, .health]
}

public enum ApplePermission: String, OpenEnum {
    case granted
    case limited
    case asked
    case notAsked = "not_asked"
    case denied

    public static var unknownValue: Self { .notAsked }

    public var canRead: Bool { self == .granted || self == .limited || self == .asked }
}

public struct AppleKindState: Codable, Hashable, Sendable {
    public var on: Bool
    public var permission: ApplePermission
    public init(on: Bool, permission: ApplePermission) {
        self.on = on
        self.permission = permission
    }

    public var works: Bool { on && permission.canRead }
}

public struct AppleReport: Codable, Hashable, Sendable {
    public var awake: Bool
    public var away: Bool?
    public var kinds: [String: AppleKindState]

    public init(awake: Bool = true, away: Bool = false, kinds: [AppleKind: AppleKindState]) {
        self.awake = awake
        self.away = away ? true : nil
        self.kinds = Dictionary(uniqueKeysWithValues: kinds.map { ($0.key.rawValue, $0.value) })
    }

    public subscript(kind: AppleKind) -> AppleKindState {
        kinds[kind.rawValue] ?? AppleKindState(on: false, permission: .notAsked)
    }
}

public struct AppleDevice: Codable, Hashable, Identifiable, Sendable {
    public var deviceId: String
    public var name: String
    public var platform: String
    public var online: Bool
    public var awake: Bool
    public var lastSeenAt: Date?
    public var kinds: [String: AppleKindState]
    public var id: String { deviceId }

    public init(deviceId: String, name: String, platform: String, online: Bool, awake: Bool, lastSeenAt: Date?, kinds: [String: AppleKindState]) {
        self.deviceId = deviceId
        self.name = name
        self.platform = platform
        self.online = online
        self.awake = awake
        self.lastSeenAt = lastSeenAt
        self.kinds = kinds
    }

    public subscript(kind: AppleKind) -> AppleKindState {
        kinds[kind.rawValue] ?? AppleKindState(on: false, permission: .notAsked)
    }
}

public struct AppleOverview: Codable, Hashable, Sendable {
    public var devices: [AppleDevice]
    public var bots: [String: [String]]

    public init(devices: [AppleDevice] = [], bots: [String: [String]] = [:]) {
        self.devices = devices
        self.bots = bots
    }

    public func kinds(of botId: String) -> Set<AppleKind> {
        Set((bots[botId] ?? []).compactMap(AppleKind.init(rawValue:)))
    }

    public func devices(with kind: AppleKind) -> [AppleDevice] { devices.filter { $0[kind].works } }
}

public struct AppleUse: Hashable, Identifiable, Sendable {
    public var id: UUID
    public var date: Date
    public var botName: String
    public var kind: AppleKind
    public var action: String
    public var failed: Bool

    public init(id: UUID = UUID(), date: Date, botName: String, kind: AppleKind, action: String, failed: Bool) {
        self.id = id
        self.date = date
        self.botName = botName
        self.kind = kind
        self.action = action
        self.failed = failed
    }
}

@MainActor
public protocol AppleDataHost: AnyObject {
    var kinds: [AppleKind] { get }
    var report: AppleReport { get }
    var recent: [AppleUse] { get }
    func sendPermission(_ kind: AppleKind) -> ApplePermission?
    func turnOn(_ kind: AppleKind) async -> ApplePermission
    func turnOff(_ kind: AppleKind)
    func openSystemSettings(_ kind: AppleKind)
    func refresh()
    var onChange: (() -> Void)? { get set }

    func perform(_ request: ComputerRequest) async throws -> JSONValue
}

extension APIClient {
    public func apple() async throws -> AppleOverview { try await request(.get, "/api/apple") }

    public func setAppleKinds(bot botId: String, _ kinds: [String]) async throws -> AppleOverview {
        struct Body: Encodable { var kinds: [String] }
        return try await request(.put, "/api/apple/bots/\(Self.esc(botId))", body: Body(kinds: kinds))
    }
}

extension ToolTitle {
    static let appleTools: [String: String] = [
        "apple_data_status": String(localized: "Check your Apple data"),
        "calendar_list": String(localized: "List your calendars"), "calendar_events": String(localized: "Look at your calendar"), "calendar_event_read": String(localized: "Open an event"), "calendar_free": String(localized: "Find free time"),
        "calendar_event_create": String(localized: "Add an event"), "calendar_event_update": String(localized: "Change an event"), "calendar_event_delete": String(localized: "Delete an event"),
        "reminders_list": String(localized: "Look at your reminders"), "reminder_create": String(localized: "Add a reminder"), "reminder_update": String(localized: "Change a reminder"), "reminder_delete": String(localized: "Delete a reminder"),
        "contact_find": String(localized: "Look in your contacts"), "contact_read": String(localized: "Open a contact"), "contact_create": String(localized: "Add a contact"), "contact_update": String(localized: "Change a contact"),
        "note_search": String(localized: "Search your notes"), "note_read": String(localized: "Read a note"), "note_create": String(localized: "Add a note"),
        "mail_mailboxes": String(localized: "List your mailboxes"), "mail_search": String(localized: "Search your mail"), "mail_read": String(localized: "Read a mail"), "mail_send": String(localized: "Send a mail"),
        "message_chats": String(localized: "List your chats"), "message_read": String(localized: "Read a chat"), "message_search": String(localized: "Search your messages"), "message_send": String(localized: "Send a message"),
        "location_current": String(localized: "Look up where you are"), "health_read": String(localized: "Look at your Health data"),
    ]
}
