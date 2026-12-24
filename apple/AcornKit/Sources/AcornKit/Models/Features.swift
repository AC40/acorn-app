import Foundation

// MARK: - Memory

public enum MemoryKind: String, OpenEnum, CaseIterable {
    case core, fact, episode
    public static var unknownValue: Self { .fact }
}

public enum MemorySource: String, OpenEnum {
    /// `outside`: what a mail or a page says; `saidBy` names it.
    case bot, user, auto, outside
    public static var unknownValue: Self { .bot }
}

public struct Memory: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    /// nil = shared by all bots.
    public var botId: String?
    public var kind: MemoryKind
    public var content: String
    @Lenient public var pinned: Bool
    @Lenient public var source: MemorySource
    public var saidBy: String?
    /// What it said before, one line each, newest first.
    public var past: String?
    public var createdAt: Date
    public var updatedAt: Date
}

public struct MemoryInput: Codable, Hashable, Sendable {
    public var content: String
    public var kind: MemoryKind?
    public init(content: String, kind: MemoryKind? = nil) {
        self.content = content
        self.kind = kind
    }
}

public struct MemoryPatch: Codable, Hashable, Sendable {
    public var content: String?
    public var pinned: Bool?
    public var kind: MemoryKind?
    public init(content: String? = nil, pinned: Bool? = nil, kind: MemoryKind? = nil) {
        self.content = content
        self.pinned = pinned
        self.kind = kind
    }
}

// MARK: - Routines

public enum ScheduleType: String, OpenEnum {
    case cron, interval, once
    public static var unknownValue: Self { .cron }
}

/// `{type:"cron", cron, timezone} | {type:"interval", everySeconds} | {type:"once", at}`.
public struct Schedule: Codable, Hashable, Sendable {
    public var type: ScheduleType
    public var cron: String?
    public var timezone: String?
    public var everySeconds: Int?
    public var at: Date?

    public init(type: ScheduleType, cron: String? = nil, timezone: String? = nil, everySeconds: Int? = nil, at: Date? = nil) {
        self.type = type
        self.cron = cron
        self.timezone = timezone
        self.everySeconds = everySeconds
        self.at = at
    }

    public static func cron(_ expr: String, timezone: String = TimeZone.current.identifier) -> Schedule {
        Schedule(type: .cron, cron: expr, timezone: timezone)
    }

    public static func every(seconds: Int) -> Schedule { Schedule(type: .interval, everySeconds: seconds) }
    public static func once(at date: Date) -> Schedule { Schedule(type: .once, at: date) }
}

public enum RoutineNotify: String, OpenEnum, CaseIterable {
    case always
    case onFindings = "on_findings"
    case never
    public static var unknownValue: Self { .onFindings }
}

public struct RoutineInput: Codable, Hashable, Sendable {
    @Lenient public var botId: String
    public var name: String
    public var prompt: String
    /// Older form (bot templates): one schedule. New routines send `triggers`.
    public var schedule: Schedule?
    public var triggers: [RoutineTrigger]?
    @Lenient public var enabled: Bool
    @Lenient public var notify: RoutineNotify
    // Options (see `RoutineOptions`); nil = the default.
    public var brain: Brain?
    public var beside: Bool?
    public var missed: MissedPolicy?
    public var endsAt: Date?
    public var maxRuns: Int?
    public var remember: Bool?

    public init(botId: String, name: String, prompt: String, triggers: [RoutineTrigger], enabled: Bool = true, notify: RoutineNotify = .onFindings) {
        self.botId = botId
        self.name = name
        self.prompt = prompt
        self.triggers = triggers
        self.enabled = enabled
        self.notify = notify
    }

    public init(botId: String, name: String, prompt: String, schedule: Schedule, enabled: Bool = true, notify: RoutineNotify = .onFindings) {
        self.init(botId: botId, name: name, prompt: prompt, triggers: [RoutineTrigger(schedule: schedule)], enabled: enabled, notify: notify)
    }
}

/// `{enabled}` only: turning a routine on or off must not send its trigger
/// list back (a watch may have paused itself meanwhile).
public struct RoutineEnabledPatch: Codable, Hashable, Sendable {
    public var enabled: Bool
    public init(enabled: Bool) { self.enabled = enabled }
}

public enum RunStatus: String, OpenEnum {
    case ok, error, running, skipped
    public static var unknownValue: Self { .ok }
}

public enum CreatedBy: String, OpenEnum {
    case user, bot, chief
    public static var unknownValue: Self { .user }
}

public struct Routine: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var botId: String
    public var name: String
    public var prompt: String
    /// The first schedule trigger's schedule (nil without one).
    public var schedule: Schedule?
    @Lenient public var triggers: [RoutineTrigger]
    @Lenient public var enabled: Bool
    @Lenient public var notify: RoutineNotify
    @Lenient public var createdBy: CreatedBy
    public var lastRunAt: Date?
    public var nextRunAt: Date?
    public var lastStatus: RunStatus?
    @Lenient public var humanSchedule: String
    /// A run is queued or running.
    @Lenient public var running: Bool
    // Options (see `RoutineOptions`); nil = the default.
    public var brain: Brain?
    public var beside: Bool?
    public var missed: MissedPolicy?
    public var endsAt: Date?
    public var maxRuns: Int?
    public var remember: Bool?
    /// Runs that its triggers started ("Run now" does not count).
    @Lenient public var runCount: Int
    /// Runs that did not happen, until the next one.
    public var missedRuns: MissedRuns?
    /// Set when it came to its end.
    public var endedAt: Date?
    public var endedReason: RoutineEnd?
    /// How many reports it remembers.
    @Lenient public var reportCount: Int

    public var input: RoutineInput {
        var i = RoutineInput(botId: botId, name: name, prompt: prompt, triggers: triggers, enabled: enabled, notify: notify)
        i.options = options
        return i
    }
}

// MARK: Triggers

public enum TriggerType: String, OpenEnum, CaseIterable {
    case schedule, webhook, watch, event, unknown
    public static var unknownValue: Self { .unknown }
}

/// What starts a routine: a schedule, a webhook call, a watched source that
/// changed, or something that happened in an app. `id` is empty for a trigger the server has not seen yet.
public struct RoutineTrigger: Codable, Hashable, Identifiable, Sendable {
    @Lenient public var id: String
    public var type: TriggerType
    @Lenient public var paused: Bool
    @Lenient public var humanText: String
    public var schedule: Schedule?
    public var webhook: WebhookInfo?
    public var watch: WatchConfig?
    public var event: EventConfig?
    public var state: TriggerState?

    public init(id: String = "", type: TriggerType, paused: Bool = false, schedule: Schedule? = nil, watch: WatchConfig? = nil, event: EventConfig? = nil) {
        self.id = id
        self.type = type
        self.paused = paused
        self.humanText = ""
        self.schedule = schedule
        self.watch = watch
        self.event = event
    }

    public init(schedule: Schedule) { self.init(type: .schedule, schedule: schedule) }
    public static var webhook: RoutineTrigger { RoutineTrigger(type: .webhook) }
    public init(watch: WatchConfig) { self.init(type: .watch, watch: watch) }
    public init(event: EventConfig) { self.init(type: .event, event: event) }

    /// A short line under the trigger: the next run, the last check, an error.
    public var pausedReason: String? { state?.pausedReason }
}

public struct WebhookInfo: Codable, Hashable, Sendable {
    /// Absolute, or a path on the server ("/hooks/routines/…") when the
    /// server does not know its public address.
    @Lenient public var url: String
    @Lenient public var keyHint: String
    @Lenient public var signed: Bool

    /// The URL to call, with the app's server address in front of a path.
    public func fullURL(server: URL?) -> String {
        ServerAddress.full(url, server: server)
    }
}

public enum WatchKind: String, OpenEnum, CaseIterable {
    case url, command, file, mcp
    public static var unknownValue: Self { .url }
}

public struct WatchSource: Codable, Hashable, Sendable {
    public var kind: WatchKind
    public var url: String?
    public var selector: String?
    public var contains: String?
    public var command: String?
    public var path: String?
    public var connectionId: String?
    public var tool: String?
    public var arguments: JSONValue?

    public init(kind: WatchKind, url: String? = nil, selector: String? = nil, contains: String? = nil, command: String? = nil,
                path: String? = nil, connectionId: String? = nil, tool: String? = nil, arguments: JSONValue? = nil) {
        self.kind = kind
        self.url = url
        self.selector = selector
        self.contains = contains
        self.command = command
        self.path = path
        self.connectionId = connectionId
        self.tool = tool
        self.arguments = arguments
    }
}

public struct WatchConfig: Codable, Hashable, Sendable {
    public var source: WatchSource
    @Lenient public var everySeconds: Int
    @Lenient public var postNoChanges: Bool

    public static let minimumSeconds = 300
    public static let defaultSeconds = 600

    public init(source: WatchSource, everySeconds: Int = WatchConfig.defaultSeconds, postNoChanges: Bool = false) {
        self.source = source
        self.everySeconds = everySeconds
        self.postNoChanges = postNoChanges
    }
}

/// Kept by the server; sent back unchanged or left out.
public struct TriggerState: Codable, Hashable, Sendable {
    public var nextRunAt: Date?
    public var lastFiredAt: Date?
    public var pausedReason: String?
    /// The card in the thread that says so.
    public var pausedItemId: String?
    public var lastCheckAt: Date?
    public var lastChangeAt: Date?
    public var lastError: String?
    @Lenient public var failures: Int
    @Lenient public var hasBaseline: Bool
    /// Events wait until then, so that many at once make one run.
    public var groupUntil: Date?
    /// How many events wait for a run.
    @Lenient public var waiting: Int
}

/// `{key, signingSecret}` of a webhook trigger.
public struct WebhookSecrets: Codable, Hashable, Sendable {
    @Lenient public var key: String
    public var signingSecret: String?
}

// MARK: Runs

public enum RunTrigger: String, OpenEnum {
    case schedule, webhook, watch, event, manual
    public static var unknownValue: Self { .schedule }
}

public struct RoutineRun: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var routineId: String
    public var startedAt: Date
    public var finishedAt: Date?
    @Lenient public var status: RunStatus
    public var itemId: String?
    /// The thread position of the item, to load older pages up to it.
    public var itemSeq: Int?
    public var scheduledFor: Date?
    @Lenient public var trigger: RunTrigger
    public var triggerId: String?
    /// More about the start: "pull_request · JSON, 2.1 KB", "3 lines added".
    public var detail: String?
    /// Why it failed or was skipped.
    public var reason: String?

    public var duration: TimeInterval? { finishedAt.map { $0.timeIntervalSince(startedAt) } }
}

// MARK: - Approvals

public enum Risk: String, OpenEnum {
    case low, medium, high
    public static var unknownValue: Self { .medium }
}

public enum ApprovalState: String, OpenEnum {
    case pending, allowed, denied, expired, cancelled, answered
    public static var unknownValue: Self { .pending }
}

/// The kind of an option an agent offers (ACP permission option kinds).
public enum ApprovalOptionKind: String, OpenEnum {
    case allowOnce = "allow_once"
    case allowAlways = "allow_always"
    case rejectOnce = "reject_once"
    case rejectAlways = "reject_always"
    case answer
    case other
    public static var unknownValue: Self { .other }
}

public struct ApprovalOption: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    @Lenient public var kind: ApprovalOptionKind
}

public struct ApprovalRequest: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var botId: String
    @Lenient public var threadId: String
    public var itemId: String?
    public var turnId: String?
    @Lenient public var title: String
    /// Tool kind (`execute`, `mcp`, ...) or `question` for `ask_user`.
    @Lenient public var kind: String
    public var server: String?
    public var tool: String?
    public var input: JSONValue?
    public var preview: String?
    @Lenient public var risk: Risk
    @Lenient public var options: [ApprovalOption]
    @Lenient public var state: ApprovalState
    public var decidedBy: String?
    public var ruleId: String?
    public var createdAt: Date
    public var decidedAt: Date?
    /// What the user wrote: the answer, or why not.
    public var answer: String?

    // Details (Models/Approvals.swift). Older servers do not send them.
    /// When the card ends; nil = open until it is answered.
    public var expiresAt: Date?
    public var summary: String?
    /// Why, in the bot's own words.
    public var reason: String?
    public var because: ApprovalBecause?
    @Lenient public var warnings: [ApprovalWarning]
    @Lenient public var changes: [ApprovalChange]
    @Lenient public var ruleChoices: [RuleChoice]
    public var noRule: String?
    @Lenient public var questions: [AskedQuestion]
    public var secretRequest: SecretAsk?
    public var editable: String?
    @Lenient public var edits: [ApprovalChange]
    @Lenient public var attachments: [AttachmentRef]
    public var askedAgainAt: Date?
    /// What the safety check said: advice on an open card, the reason of a blocked one.
    public var review: ApprovalReview?
    /// Whose text the bot had read when it asked.
    @Lenient public var outside: [String]
    /// Who allowed what the safety check had blocked.
    public var overruledBy: String?

    /// A question from `ask_user` rather than a permission request.
    public var isQuestion: Bool { kind == "question" }
}

public enum ApprovalDecision: String, Codable, Hashable, Sendable {
    case allowOnce = "allow_once"
    case allowAlways = "allow_always"
    case deny
    case denyAlways = "deny_always"
    case answer
}

/// `POST /api/approvals/{id}` body. `decision` is `allow_once|allow_always|deny|deny_always`;
/// for questions it is the chosen option id (or `deny`), and free text goes in `note`.
public struct ApprovalDecisionRequest: Codable, Hashable, Sendable {
    public var decision: String
    public var note: String?
    /// The rule of an "always" (nil = the standard one).
    public var scope: RuleScope?
    /// The email as changed on the card (`allow_once` only).
    public var email: EmailEdit?
    public var answers: [QuestionAnswer]?
    public var attachments: [AttachmentRef]?

    public init(decision: String, note: String? = nil) {
        self.decision = decision
        self.note = note
    }

    /// Maps a UI decision to the wire body. A typed answer without an option is sent as
    /// `allow_once` + `note`, which the server records as the answer.
    public init(_ decision: ApprovalDecision, optionId: String? = nil, answer: String? = nil) {
        switch decision {
        case .answer: self.init(decision: optionId ?? ApprovalDecision.allowOnce.rawValue, note: answer)
        default: self.init(decision: decision.rawValue, note: answer)
        }
    }
}

public enum RuleAction: String, OpenEnum, CaseIterable {
    case allow, deny, ask
    public static var unknownValue: Self { .ask }
}

public struct RuleMatch: Codable, Hashable, Sendable {
    public var kind: String?
    public var server: String?
    public var tool: String?
    public var pattern: String?
    /// Compared letter by letter: "*" and "?" are then ordinary characters.
    public var exact: Bool?
    public init(kind: String? = nil, server: String? = nil, tool: String? = nil, pattern: String? = nil, exact: Bool? = nil) {
        self.exact = exact
        self.kind = kind
        self.server = server
        self.tool = tool
        self.pattern = pattern
    }
}

public struct ApprovalRule: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var botId: String?
    public var match: RuleMatch
    public var action: RuleAction
    @Lenient public var description: String
    public var createdAt: Date
    @Lenient public var hits: Int
}

public struct ApprovalRuleInput: Codable, Hashable, Sendable {
    public var botId: String?
    public var match: RuleMatch
    public var action: RuleAction
    public var description: String
    public init(botId: String?, match: RuleMatch, action: RuleAction, description: String) {
        self.botId = botId
        self.match = match
        self.action = action
        self.description = description
    }
}

// MARK: - Secrets

public struct Secret: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    @Lenient public var label: String
    @Lenient public var description: String
    public var botIds: [String]?
    @Lenient public var valueHint: String
    public var createdAt: Date
    public var updatedAt: Date
    public var lastUsedAt: Date?
    @Lenient public var useCount: Int
}

/// `POST /api/secrets` and `PATCH /api/secrets/{id}` (value optional on patch).
public struct SecretInput: Encodable, Sendable {
    public var name: String
    public var label: String
    public var value: String?
    public var description: String?
    public var botIds: [String]?

    public init(name: String, label: String, value: String?, description: String? = nil, botIds: [String]?) {
        self.name = name
        self.label = label
        self.value = value
        self.description = description
        self.botIds = botIds
    }

    enum CodingKeys: String, CodingKey { case name, label, value, description, botIds }

    public func encode(to encoder: any Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(name, forKey: .name)
        try c.encode(label, forKey: .label)
        try c.encodeIfPresent(value, forKey: .value)
        try c.encodeIfPresent(description, forKey: .description)
        try c.encode(botIds, forKey: .botIds) // null = all bots
    }
}

// MARK: - Connections

public enum ConnectionTransport: String, OpenEnum {
    case http, stdio
    public static var unknownValue: Self { .http }
}

public enum ConnectionStatus: String, OpenEnum {
    case ok
    case needsAuth = "needs_auth"
    case error, unknown
    public static var unknownValue: Self { .unknown }
}

public enum ConnectionAuth: String, OpenEnum {
    case none, oauth, header, env
    public static var unknownValue: Self { .none }
}

/// A header or env entry: a literal value or a reference to a secret.
public struct NameValue: Codable, Hashable, Sendable {
    public var name: String
    public var value: String?
    public var secretRef: String?
    public init(name: String, value: String? = nil, secretRef: String? = nil) {
        self.name = name
        self.value = value
        self.secretRef = secretRef
    }
}

public struct ConnectionTool: Codable, Hashable, Sendable {
    public var name: String
    @Lenient public var description: String
    public var readOnly: Bool?
    public var destructive: Bool?
}

public struct ConnectionInput: Codable, Hashable, Sendable {
    public var name: String
    public var transport: ConnectionTransport
    public var url: String?
    public var headers: [NameValue]?
    public var command: String?
    public var args: [String]?
    public var env: [NameValue]?
    public var botIds: [String]?

    public init(name: String, transport: ConnectionTransport, url: String? = nil, headers: [NameValue]? = nil, command: String? = nil, args: [String]? = nil,
                env: [NameValue]? = nil, botIds: [String]? = nil) {
        self.name = name
        self.transport = transport
        self.url = url
        self.headers = headers
        self.command = command
        self.args = args
        self.env = env
        self.botIds = botIds
    }
}

public struct Connection: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    public var transport: ConnectionTransport
    public var url: String?
    public var headers: [NameValue]?
    public var command: String?
    public var args: [String]?
    public var env: [NameValue]?
    public var botIds: [String]?
    @Lenient public var status: ConnectionStatus
    @Lenient public var auth: ConnectionAuth
    @Lenient public var tools: [ConnectionTool]
    public var lastError: String?
    public var updatedAt: Date?

    public var input: ConnectionInput {
        ConnectionInput(name: name, transport: transport, url: url, headers: headers, command: command, args: args, env: env, botIds: botIds)
    }
}

/// A field the user fills in when adding a connection from the catalog.
/// Something a template needs from the user (optional, newer servers).
public struct TemplateNeed: Codable, Hashable, Sendable {
    /// "signin", "secret" or "input".
    @Lenient public var kind: String
    public var id: String?
    @Lenient public var label: String
    @Lenient public var description: String
    public var url: String?

    public init(kind: String, id: String?, label: String, description: String, url: String? = nil) {
        self.kind = kind; self.id = id; self.label = label; self.description = description; self.url = url
    }
}

/// `GET /api/connection-catalog` entry: a well-known MCP server.
/// `input` prefills the connection; `secrets` names the vault secrets it needs
/// (referenced from `input` with `secretRef`). Also accepts the server's richer
/// flat shape (`transport`, `url`, `args`… plus `needs`), where values can hold
/// `{{secret:NAME}}` and args can hold `{{input:ID}}`.
public struct ConnectionTemplate: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    public var description: String
    public var icon: String?
    public var input: ConnectionInput
    public var auth: ConnectionAuth
    public var secrets: [String]
    public var needs: [TemplateNeed]?
    public var docsUrl: String?

    public init(id: String, name: String, description: String, icon: String? = nil, input: ConnectionInput, auth: ConnectionAuth,
                secrets: [String], needs: [TemplateNeed]? = nil, docsUrl: String? = nil) {
        self.id = id; self.name = name; self.description = description; self.icon = icon
        self.input = input; self.auth = auth; self.secrets = secrets; self.needs = needs; self.docsUrl = docsUrl
    }

    enum CodingKeys: String, CodingKey { case id, name, description, icon, input, auth, secrets, needs, docsUrl, transport, url, headers, command, args, env }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = try c.decode(String.self, forKey: .name)
        description = (try? c.decodeIfPresent(String.self, forKey: .description)) ?? ""
        icon = try? c.decodeIfPresent(String.self, forKey: .icon)
        auth = (try? c.decodeIfPresent(ConnectionAuth.self, forKey: .auth)) ?? .none
        needs = try? c.decodeIfPresent([TemplateNeed].self, forKey: .needs)
        docsUrl = (try? c.decodeIfPresent(String.self, forKey: .docsUrl)).flatMap { $0?.isEmpty == false ? $0 : nil }
        if let i = try? c.decodeIfPresent(ConnectionInput.self, forKey: .input) {
            input = i
        } else {
            input = ConnectionInput(name: name,
                                    transport: (try? c.decodeIfPresent(ConnectionTransport.self, forKey: .transport)) ?? .http,
                                    url: try? c.decodeIfPresent(String.self, forKey: .url),
                                    headers: try? c.decodeIfPresent([NameValue].self, forKey: .headers),
                                    command: try? c.decodeIfPresent(String.self, forKey: .command),
                                    args: try? c.decodeIfPresent([String].self, forKey: .args),
                                    env: try? c.decodeIfPresent([NameValue].self, forKey: .env))
        }
        secrets = (try? c.decodeIfPresent([String].self, forKey: .secrets))
            ?? (needs ?? []).filter { $0.kind == "secret" }.compactMap(\.id)
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(id, forKey: .id); try c.encode(name, forKey: .name); try c.encode(description, forKey: .description)
        try c.encode(icon, forKey: .icon); try c.encode(input, forKey: .input); try c.encode(auth, forKey: .auth)
        try c.encode(secrets, forKey: .secrets); try c.encodeIfPresent(needs, forKey: .needs); try c.encodeIfPresent(docsUrl, forKey: .docsUrl)
    }

    public var transport: ConnectionTransport { input.transport }

    /// Plain-text values the user types, e.g. a folder: `needs` of kind "input", plus any
    /// `{{input:ID}}` placeholder in `input` that `needs` does not describe (the server may omit `needs`).
    public var inputNeeds: [TemplateNeed] {
        var out = (needs ?? []).filter { $0.kind == "input" && $0.id != nil }
        let text = ((input.args ?? []) + [input.url ?? ""]).joined(separator: "\n")
        var rest = text[...]
        while let open = rest.range(of: "{{input:"), let close = rest[open.upperBound...].range(of: "}}") {
            let id = String(rest[open.upperBound..<close.lowerBound])
            if !id.isEmpty, !out.contains(where: { $0.id == id }) {
                out.append(TemplateNeed(kind: "input", id: id, label: id.prefix(1).uppercased() + id.dropFirst(), description: ""))
            }
            rest = rest[close.upperBound...]
        }
        return out
    }

    /// `input` with `{{input:ID}}` placeholders replaced by the user's values.
    public func filledInput(_ values: [String: String]) -> ConnectionInput {
        var i = input
        func fill(_ s: String) -> String {
            values.reduce(s) { $0.replacingOccurrences(of: "{{input:\($1.key)}}", with: $1.value) }
        }
        i.args = i.args?.map(fill)
        i.url = i.url.map(fill)
        return i
    }

    /// Whether an existing connection was made from this template.
    public func matches(_ c: Connection) -> Bool {
        if let u = input.url, let cu = c.url { return u == cu }
        if let cmd = input.command, c.command == cmd {
            let a = input.args ?? [], ca = c.args ?? []
            return a.count == ca.count && zip(a, ca).allSatisfy { $0.contains("{{input:") || $0 == $1 }
        }
        return c.name.caseInsensitiveCompare(input.name) == .orderedSame
    }
}

/// `POST /api/connections/{id}/oauth/start` response.
public struct OAuthStart: Codable, Hashable, Sendable {
    public var url: String
    /// "server" or "loopback" (this app receives the answer); nil from older servers.
    public var callback: String?
}

// MARK: - Files

public struct FileEntry: Codable, Hashable, Identifiable, Sendable {
    public var name: String
    public var path: String
    @Lenient public var isDir: Bool
    @Lenient public var size: Int
    public var modifiedAt: Date?
    public var mimeType: String?
    public var id: String { path }

    /// A file known by its place only.
    public init(name: String, path: String) {
        self.name = name
        self.path = path
        _isDir = Lenient(wrappedValue: false)
        _size = Lenient(wrappedValue: 0)
    }
}

public enum FileRoot: Hashable, Sendable {
    case bot(String)
    case shared

    public var queryValue: String {
        switch self {
        case .bot(let id): return "bot:\(id)"
        case .shared: return "shared"
        }
    }
}

// MARK: - Notifications

public struct AcornNotification: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var botId: String?
    public var title: String
    @Lenient public var body: String
    public var itemId: String?
    public var createdAt: Date
    @Lenient public var read: Bool
    /// Out of the way until then; nil when it is not snoozed.
    public var snoozedUntil: Date?
    /// When its last snooze ended: it is listed as if it came in then.
    public var returnedAt: Date?

    public var sortDate: Date { max(createdAt, returnedAt ?? createdAt) }
}

// MARK: - Errors

public struct ErrorEnvelope: Codable, Hashable, Sendable {
    public struct Body: Codable, Hashable, Sendable {
        public var code: String
        public var message: String
        public var hint: String?
    }
    public var error: Body
}
