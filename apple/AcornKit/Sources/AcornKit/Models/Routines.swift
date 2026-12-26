import Foundation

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
    /// How a bot template of a server up to 0.3.0 says when it starts. It goes back to that server as it came; everything else uses `triggers`.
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
    public var pausedReason: String?
    /// The card in the thread that says so.
    public var pausedItemId: String?
    public var lastCheckAt: Date?
    public var lastChangeAt: Date?
    public var lastError: String?
    @Lenient public var failures: Int
    @Lenient public var hasBaseline: Bool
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
