import Foundation

public enum EventApp: String, Sendable {
    case email, calendar
}

public struct EventConfig: Codable, Hashable, Sendable {
    public var source: String
    public var accountId: String?
    @Lenient public var events: [String]
    public var filters: [EventFilter]?
    public var folder: String?
    public var leadMinutes: Int?

    public init(source: String, accountId: String? = nil, events: [String] = [], filters: [EventFilter]? = nil,
                folder: String? = nil, leadMinutes: Int? = nil) {
        self.source = source
        self.accountId = accountId
        self.events = events
        self.filters = filters
        self.folder = folder
        self.leadMinutes = leadMinutes
    }

    public var app: EventApp? { EventApp(rawValue: source) }
}

public enum EventFilterOp: String, OpenEnum, CaseIterable {
    case contains, `is`, not
    public static var unknownValue: Self { .is }

    public var label: String {
        switch self {
        case .contains: return String(localized: "contains")
        case .is: return String(localized: "is")
        case .not: return String(localized: "is not")
        }
    }
}

public struct EventFilter: Codable, Hashable, Sendable {
    public var field: String
    @Lenient public var op: EventFilterOp
    @Lenient public var values: [String]

    public init(field: String, op: EventFilterOp = .is, values: [String]) {
        self.field = field
        self.op = op
        self.values = values
    }
}

public struct EventAccount: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var source: String
    @Lenient public var name: String
    public var address: String?
    public var host: String?
    public var hint: String?
    public var createdAt: Date?
}

public struct EventDef: Codable, Hashable, Sendable {
    public var name: String
    @Lenient public var label: String
}

public struct EventField: Codable, Hashable, Sendable {
    public var name: String
    @Lenient public var label: String
    @Lenient public var example: String
    @Lenient public var text: Bool
}

public struct EventSourceDef: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    @Lenient public var label: String
    @Lenient public var events: [EventDef]
    @Lenient public var fields: [EventField]
    @Lenient public var account: String
}

public struct EventCatalog: Codable, Hashable, Sendable {
    @Lenient public var sources: [EventSourceDef]
    @Lenient public var accounts: [EventAccount]

    public func source(_ id: String) -> EventSourceDef? { sources.first { $0.id == id } }
    public func accounts(of source: String) -> [EventAccount] { accounts.filter { $0.source == source } }
}

public struct EventOptions: Codable, Hashable, Sendable {
    public var folders: [String]?
}

public struct AppEvent: Codable, Hashable, Sendable {
    public var source: String
    @Lenient public var name: String
    @Lenient public var key: String
    public var at: Date?
    @Lenient public var title: String
    public var url: String?
    public var actor: String?
}

public struct EventSample: Codable, Hashable, Sendable {
    @Lenient public var events: [AppEvent]
    @Lenient public var seen: Int
    @Lenient public var span: String
}
