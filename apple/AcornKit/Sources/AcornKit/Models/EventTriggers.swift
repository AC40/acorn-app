import Foundation

/// The apps whose events can start a routine.
public enum EventApp: String, Sendable {
    case email, github, linear, calendar
}

/// `event` of a trigger: starts a run for things that happen in an app.
public struct EventConfig: Codable, Hashable, Sendable {
    /// An `EventApp`, or an app a newer server knows.
    public var source: String
    /// The sign-in to use; nil: public GitHub repositories, and the calendar.
    public var accountId: String?
    @Lenient public var events: [String]
    public var filters: [EventFilter]?
    /// GitHub repositories, "owner/name".
    public var repos: [String]?
    /// Folder of the mailbox; nil is the inbox.
    public var folder: String?
    /// How long before its start a date counts as soon.
    public var leadMinutes: Int?
    /// Set by the server: the address for the app's webhooks, and whether
    /// its signing secret is stored, so that events come at once.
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

    /// Without what the server adds.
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
        case .contains: return "contains"
        case .is: return "is"
        case .not: return "is not"
        }
    }
}

public struct EventFilter: Codable, Hashable, Sendable {
    public var field: String
    @Lenient public var op: EventFilterOp
    /// One of them is enough.
    @Lenient public var values: [String]

    public init(field: String, op: EventFilterOp = .is, values: [String]) {
        self.field = field
        self.op = op
        self.values = values
    }
}

/// A sign-in to an app. Its password or token never comes back.
public struct EventAccount: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var source: String
    /// A mail address, a GitHub login, "Anna · Acme".
    @Lenient public var name: String
    public var address: String?
    public var host: String?
    public var secretId: String?
    /// The end of the token, or the name of the saved secret.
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
    /// "contains" makes sense.
    @Lenient public var text: Bool
}

public struct EventSourceDef: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    @Lenient public var label: String
    @Lenient public var events: [EventDef]
    @Lenient public var fields: [EventField]
    /// "required", "optional" or "none".
    @Lenient public var account: String
    /// The app can send its events to a webhook.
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
    /// The password, token or key; empty with `secretId`.
    public var secret: String?
    public var secretId: String?
    public var address: String?
    public var user: String?
    public var host: String?
    public var port: Int?

    public init(source: String, secret: String? = nil, secretId: String? = nil, address: String? = nil, user: String? = nil, host: String? = nil, port: Int? = nil) {
        self.source = source
        self.secret = secret
        self.secretId = secretId
        self.address = address
        self.user = user
        self.host = host
        self.port = port
    }
}

/// What an account can choose from.
public struct EventOptions: Codable, Hashable, Sendable {
    public var repos: [String]?
    public var folders: [String]?
    public var teams: [String]?
    public var states: [String]?
    public var me: String?

    /// Ready values for a filter.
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

/// Recent events a trigger would have met.
public struct EventSample: Codable, Hashable, Sendable {
    @Lenient public var events: [AppEvent]
    @Lenient public var seen: Int
    @Lenient public var span: String
}
