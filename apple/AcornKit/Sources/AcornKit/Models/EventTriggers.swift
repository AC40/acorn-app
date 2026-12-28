import Foundation

public enum EventApp: String, Sendable {
    case email, github, linear, calendar
}

public struct EventConfig: Codable, Hashable, Sendable {
    public var source: String
    public var accountId: String?
    @Lenient public var events: [String]
    public var filters: [EventFilter]?
    public var repos: [String]?
    public var folder: String?
    public var leadMinutes: Int?
    public var url: String?
    public var signed: Bool?

    public init(source: String, accountId: String? = nil, events: [String] = [], filters: [EventFilter]? = nil, repos: [String]? = nil,
                folder: String? = nil, leadMinutes: Int? = nil) {
        self.source = source
        self.accountId = accountId
        self.events = events
        self.filters = filters
        self.repos = repos
        self.folder = folder
        self.leadMinutes = leadMinutes
    }

    public var app: EventApp? { EventApp(rawValue: source) }

    public var sent: EventConfig {
        var c = self
        c.url = nil
        c.signed = nil
        return c
    }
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
    public var secretId: String?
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
    @Lenient public var instant: Bool
}

public struct EventCatalog: Codable, Hashable, Sendable {
    @Lenient public var sources: [EventSourceDef]
    @Lenient public var accounts: [EventAccount]

    public func source(_ id: String) -> EventSourceDef? { sources.first { $0.id == id } }
    public func accounts(of source: String) -> [EventAccount] { accounts.filter { $0.source == source } }
}

public struct EventAccountInput: Codable, Hashable, Sendable {
    public var source: String
    public var secret: String?
    public var secretId: String?

    public init(source: String, secret: String? = nil, secretId: String? = nil) {
        self.source = source
        self.secret = secret
        self.secretId = secretId
    }
}

public struct EventOptions: Codable, Hashable, Sendable {
    public var repos: [String]?
    public var folders: [String]?
    public var teams: [String]?
    public var states: [String]?
    public var me: String?

    public func values(for field: String) -> [String] {
        switch field {
        case "team": return teams ?? []
        case "state": return states ?? []
        case "author", "actor", "assignee", "reviewer": return me.map { [$0] } ?? []
        default: return []
        }
    }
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
