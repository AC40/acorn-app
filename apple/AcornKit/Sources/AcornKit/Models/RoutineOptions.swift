import Foundation

public enum MissedPolicy: String, OpenEnum, CaseIterable {
    case runOnce = "run_once"
    case skip, tell
    public static var unknownValue: Self { .runOnce }
}

public struct RoutineOptions: Hashable, Sendable {
    public var brain: Brain?
    public var beside = false
    public var missed = MissedPolicy.runOnce
    public var endsAt: Date?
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

public struct MissedRuns: Codable, Hashable, Sendable {
    public var count: Int
    public var first: Date
    public var last: Date
    public var itemId: String?
}

public enum RoutineEnd: String, OpenEnum {
    case date, runs
    public static var unknownValue: Self { .date }
}

public struct RoutineReport: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var routineId: String
    @Lenient public var runId: String
    @Lenient public var text: String
    public var createdAt: Date
}

public struct BesideRun: Codable, Hashable, Identifiable, Sendable {
    @Lenient public var routineId: String
    @Lenient public var routineName: String
    public var runId: String
    @Lenient public var turnId: String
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

extension Routine {
    public func copy(now: Date = Date()) -> RoutineInput {
        var c = input
        c.name = Self.copyName(name)
        c.enabled = true
        c.triggers = triggers.map { t in
            var n = RoutineTrigger(type: t.type, schedule: t.schedule, watch: t.watch, event: t.event?.sent)
            if n.schedule?.type == .once, (n.schedule?.at ?? now) <= now { n.schedule?.at = now.addingTimeInterval(3600) }
            return n
        }
        if let end = c.endsAt, end <= now { c.endsAt = nil }
        return c
    }

    static func copyName(_ name: String) -> String {
        let words = name.split(separator: " ").map(String.init)
        if words.last == "copy" { return name + " 2" }
        if words.count > 1, words[words.count - 2] == "copy", let n = Int(words.last!) { return words.dropLast().joined(separator: " ") + " \(n + 1)" }
        return name + " copy"
    }

    public var pausedByServer: [RoutineTrigger] { triggers.filter { $0.paused && $0.pausedReason != nil } }
}

public enum SignInState: String, OpenEnum {
    case waiting, done, dismissed
    public static var unknownValue: Self { .done }
}

public struct SignInCardData: Codable, Hashable, Sendable {
    public var connectionId: String
    @Lenient public var connectionName: String
    @Lenient public var state: SignInState
    @Lenient public var paused: Bool
    public var routineId: String?
    public var routineName: String?
    @Lenient public var resumed: Bool
}

public enum SuggestionState: String, OpenEnum {
    case open, added, dismissed
    public static var unknownValue: Self { .dismissed }
}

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

public struct RoutineNoticeData: Codable, Hashable, Sendable {
    public var routineId: String
    @Lenient public var routineName: String
    @Lenient public var event: RoutineNoticeEvent
    public var triggerId: String?
    public var reason: String?
    @Lenient public var quiet: Bool
}


extension Item {
    public var besideRoutineName: String? {
        guard kind == .assistantMessage, let r = data?["routine"] else { return nil }
        return r["name"]?.stringValue
    }

    public var isBesideRun: Bool { besideRunId != nil }

    public var besideRunId: String? {
        switch payload {
        case .routineRun(let r) where r.beside: r.runId ?? ""
        case .taskResults(let r) where r.routine?.beside == true: r.routine?.runId ?? ""
        default: nil
        }
    }
}

struct SuggestionAnswer: Encodable {
    var action: String
    var routine: RoutineInput?
}

public struct SuggestionResult: Decodable, Sendable {
    public var item: Item
    public var routine: Routine?
}
