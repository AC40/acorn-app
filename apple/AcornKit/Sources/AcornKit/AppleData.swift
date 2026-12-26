import Foundation

/// A kind of the user's own data that bots can use through this device
/// (PROTOCOL.md, "Apple data").
public enum AppleKind: String, Codable, CaseIterable, Hashable, Identifiable, Sendable {
    case calendar, reminders, contacts, notes, mail, messages, location, health
    public var id: String { rawValue }

    /// The kinds a Mac can answer, and those an iPhone can answer.
    public static let onMac: [AppleKind] = [.calendar, .reminders, .contacts, .notes, .mail, .messages]
    public static let onPhone: [AppleKind] = [.calendar, .reminders, .contacts, .location, .health]
}

/// What the system says about Acorn's access to a kind.
public enum ApplePermission: String, OpenEnum {
    case granted
    /// Only the contacts the user chose.
    case limited
    /// Health: the system never says what the user chose.
    case asked
    case notAsked = "not_asked"
    case denied

    public static var unknownValue: Self { .notAsked }

    public var canRead: Bool { self == .granted || self == .limited || self == .asked }
}

public struct AppleKindState: Codable, Hashable, Sendable {
    /// The user turned it on in Acorn on that device.
    public var on: Bool
    public var permission: ApplePermission
    public init(on: Bool, permission: ApplePermission) {
        self.on = on
        self.permission = permission
    }

    public var works: Bool { on && permission.canRead }
}

/// `apple.status`: what this device offers now.
public struct AppleReport: Codable, Hashable, Sendable {
    /// False when the iPhone app is about to be paused by the system.
    public var awake: Bool
    /// True when nobody is at this Mac. It still answers bots. Left out otherwise.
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

/// One device in `GET /api/apple`.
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

/// `GET /api/apple`: which device offers what, and which bot may use what.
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

    /// The devices where a kind is turned on and allowed.
    public func devices(with kind: AppleKind) -> [AppleDevice] { devices.filter { $0[kind].works } }
}

/// One request a bot made, for the list on the device. It names the action
/// and never holds content.
public struct AppleUse: Hashable, Identifiable, Sendable {
    public var id: UUID
    public var date: Date
    public var botName: String
    public var kind: AppleKind
    /// "Read events", "Sent a mail".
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

/// The part of the app that holds the user's Apple data (AcornApple). The
/// store hands it the `apple_…` requests; the settings screens show it.
@MainActor
public protocol AppleDataHost: AnyObject {
    /// The kinds this device can offer.
    var kinds: [AppleKind] { get }
    var report: AppleReport { get }
    /// The last requests, newest first.
    var recent: [AppleUse] { get }
    /// A second permission that a kind needs only to write or send (on a Mac:
    /// Automation for Mail, Messages and Notes). Nil: none, or not known yet.
    func sendPermission(_ kind: AppleKind) -> ApplePermission?
    /// Turns a kind on and asks the system for permission when it has not
    /// been asked yet. Returns the permission after the user answered.
    func turnOn(_ kind: AppleKind) async -> ApplePermission
    func turnOff(_ kind: AppleKind)
    /// Opens the system settings where the user can repair a permission.
    func openSystemSettings(_ kind: AppleKind)
    /// Reads the permissions again (the user may have changed them).
    func refresh()
    /// Called whenever `report` changes.
    var onChange: (() -> Void)? { get set }

    func perform(_ request: ComputerRequest) async throws -> JSONValue
}

extension APIClient {
    public func apple() async throws -> AppleOverview { try await request(.get, "/api/apple") }

    /// The kinds a bot may use. Only a paired app can set them.
    public func setAppleKinds(bot botId: String, _ kinds: [String]) async throws -> AppleOverview {
        struct Body: Encodable { var kinds: [String] }
        return try await request(.put, "/api/apple/bots/\(Self.esc(botId))", body: Body(kinds: kinds))
    }
}

extension ToolTitle {
    /// The tools for Apple data, in the words people use.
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
