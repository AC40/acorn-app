import Foundation

// What a routine can do beyond its prompt and triggers: its own model, runs
// beside the chat, missed runs, an end, and what it remembers. All fields
// are optional on the wire; a missing one means the default.

/// What happens with runs that were due while the server was off.
public enum MissedPolicy: String, OpenEnum, CaseIterable {
    case runOnce = "run_once"
    case skip, tell
    public static var unknownValue: Self { .runOnce }
}

/// The options as the editor holds them, with the defaults filled in.
public struct RoutineOptions: Hashable, Sendable {
    /// Model and effort of the runs; nil = the bot's.
    public var brain: Brain?
    public var beside = false
    public var missed = MissedPolicy.runOnce
    public var endsAt: Date?
    /// 0 = no limit.
    public var maxRuns = 0
    public var remember = true

    public init(brain: Brain? = nil, beside: Bool = false, missed: MissedPolicy = .runOnce, endsAt: Date? = nil, maxRuns: Int = 0, remember: Bool = true) {
        self.brain = brain
        self.beside = beside
        self.missed = missed
        self.endsAt = endsAt
        self.maxRuns = maxRuns
        self.remember = remember
    }
}

public protocol HasRoutineOptions {
    var brain: Brain? { get set }
    var beside: Bool? { get set }
    var missed: MissedPolicy? { get set }
    var endsAt: Date? { get set }
    var maxRuns: Int? { get set }
    var remember: Bool? { get set }
}

extension HasRoutineOptions {
    public var options: RoutineOptions {
        get {
            RoutineOptions(brain: brain, beside: beside ?? false, missed: missed ?? .runOnce, endsAt: endsAt, maxRuns: maxRuns ?? 0, remember: remember ?? true)
        }
        set {
            brain = newValue.brain
            beside = newValue.beside
            missed = newValue.missed
            endsAt = newValue.endsAt
            maxRuns = newValue.maxRuns > 0 ? newValue.maxRuns : nil
            remember = newValue.remember
        }
    }
}

extension RoutineInput: HasRoutineOptions {}
extension Routine: HasRoutineOptions {}

/// A changed routine for `PATCH`. An option that is taken away is sent as
/// `null`: a field that is left out keeps its value on the server.
struct RoutinePatch: Encodable {
    var input: RoutineInput
    private enum Keys: String, CodingKey { case brain, endsAt, maxRuns }

    func encode(to encoder: Encoder) throws {
        try input.encode(to: encoder)
        var c = encoder.container(keyedBy: Keys.self)
        if input.brain == nil { try c.encodeNil(forKey: .brain) }
        if input.endsAt == nil { try c.encodeNil(forKey: .endsAt) }
        if input.maxRuns == nil { try c.encodeNil(forKey: .maxRuns) }
    }
}

/// Runs that did not happen because the server was off.
public struct MissedRuns: Codable, Hashable, Sendable {
    public var count: Int
    public var first: Date
    public var last: Date
    /// The newest card that told of them; older cards are history.
    public var itemId: String?
}

public enum RoutineEnd: String, OpenEnum {
    case date, runs
    public static var unknownValue: Self { .date }
}

/// A result a routine told the user; later runs do not repeat it.
public struct RoutineReport: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var routineId: String
    @Lenient public var runId: String
    @Lenient public var text: String
    public var createdAt: Date
}

/// A routine run that works next to the chat (`BotStatus.beside`).
public struct BesideRun: Codable, Hashable, Identifiable, Sendable {
    @Lenient public var routineId: String
    @Lenient public var routineName: String
    public var runId: String
    @Lenient public var turnId: String
    /// The run waits for an approval.
    @Lenient public var waiting: Bool
    public var id: String { runId }

    public init(routineId: String, routineName: String, runId: String, turnId: String = "", waiting: Bool = false) {
        self.routineId = routineId
        self.routineName = routineName
        self.runId = runId
        self.turnId = turnId
        self.waiting = waiting
    }
}

// MARK: - Copies

extension Routine {
    /// The form for a copy: nothing the server keeps goes along, so a
    /// webhook gets its own key and a watch its own first look.
    public func copy(now: Date = Date()) -> RoutineInput {
        var c = input
        c.name = Self.copyName(name)
        c.enabled = true
        c.triggers = triggers.map { t in
            var n = RoutineTrigger(type: t.type, schedule: t.schedule, watch: t.watch, event: t.event?.sent)
            // A single run in the past would never come.
            if n.schedule?.type == .once, (n.schedule?.at ?? now) <= now { n.schedule?.at = now.addingTimeInterval(3600) }
            return n
        }
        if let end = c.endsAt, end <= now { c.endsAt = nil }
        return c
    }

    /// "Morning news" → "Morning news copy" → "Morning news copy 2".
    static func copyName(_ name: String) -> String {
        let words = name.split(separator: " ").map(String.init)
        if words.last == "copy" { return name + " 2" }
        if words.count > 1, words[words.count - 2] == "copy", let n = Int(words.last!) { return words.dropLast().joined(separator: " ") + " \(n + 1)" }
        return name + " copy"
    }

    /// The schedule that paused itself after failed runs, or a watch that
    /// did after failed checks.
    public var pausedByServer: [RoutineTrigger] { triggers.filter { $0.paused && $0.pausedReason != nil } }
}

// MARK: - Cards in the thread

public enum SignInState: String, OpenEnum {
    case waiting, done, dismissed
    public static var unknownValue: Self { .done }
}

/// `sign_in`: a connection's sign-in expired while a bot used it.
public struct SignInCardData: Codable, Hashable, Sendable {
    public var connectionId: String
    @Lenient public var connectionName: String
    @Lenient public var state: SignInState
    /// The bot stopped waiting; the work starts again after the sign-in.
    @Lenient public var paused: Bool
    public var routineId: String?
    public var routineName: String?
    @Lenient public var resumed: Bool
}

public enum SuggestionState: String, OpenEnum {
    case open, added, dismissed
    public static var unknownValue: Self { .dismissed }
}

/// `routine_suggestion`: a routine a bot proposes.
public struct RoutineSuggestionData: Codable, Hashable, Sendable {
    public var routine: RoutineInput
    @Lenient public var whenText: String
    public var reason: String?
    @Lenient public var state: SuggestionState
    public var routineId: String?
}

public enum RoutineNoticeEvent: String, OpenEnum {
    case missed, paused, ended, unknown
    public static var unknownValue: Self { .unknown }
}

/// `routine_notice`: a routine missed runs, was paused or came to its end.
public struct RoutineNoticeData: Codable, Hashable, Sendable {
    public var routineId: String
    @Lenient public var routineName: String
    @Lenient public var event: RoutineNoticeEvent
    public var triggerId: String?
    public var reason: String?
    @Lenient public var quiet: Bool
}


extension Item {
    /// The routine whose run beside the chat wrote this answer.
    public var besideRoutineName: String? {
        guard kind == .assistantMessage, let r = data?["routine"] else { return nil }
        return r["name"]?.stringValue
    }

    /// The marker of a run beside the chat, or of the turn in which such a
    /// run reads the results of its background tasks.
    public var isBesideRun: Bool { besideRunId != nil }

    public var besideRunId: String? {
        switch payload {
        case .routineRun(let r) where r.beside: r.runId ?? ""
        case .taskResults(let r) where r.routine?.beside == true: r.routine?.runId ?? ""
        default: nil
        }
    }
}

/// `POST /api/items/{id}/routine-suggestion`.
struct SuggestionAnswer: Encodable {
    var action: String
    var routine: RoutineInput?
}

public struct SuggestionResult: Decodable, Sendable {
    public var item: Item
    public var routine: Routine?
}
