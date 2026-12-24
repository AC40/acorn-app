import Foundation

// A bot as the user's chief of staff: `/api/chief` and the event
// `chief.updated`. One switch; the server keeps the list of open work, the
// routines behind it and the limits on interruptions.

public enum ToldFeedback: String, OpenEnum, CaseIterable {
    case notUseful = "not_useful", sooner, always, note
    public static let unknownValue = ToldFeedback.note
}

public struct ChiefLesson: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    @Lenient public var kind: ToldFeedback
    @Lenient public var text: String

    public var title: String {
        switch kind {
        case .notUseful: "Not useful"
        case .sooner: "Tell me sooner"
        case .always: "Always tell me"
        case .note: "Good to know"
        }
    }
}

public struct ChiefOfStaff: Codable, Hashable, Sendable {
    @Lenient public var botId: String
    @Lenient public var on: Bool
    /// Whether the open work list is active (nil from older servers → true).
    public var workList: Bool?
    /// "07:00", in the user's time zone.
    @Lenient public var briefAt: String
    /// Interruptions a day.
    @Lenient public var budget: Int
    @Lenient public var quietFrom: String
    @Lenient public var quietTo: String
    /// How many mail accounts it can read. Without one it sees little.
    @Lenient public var mail: Int
    @Lenient public var calendar: Bool
    @Lenient public var open: Int
    @Lenient public var lessons: [ChiefLesson]

    public var hasWorkList: Bool { workList ?? true }

    /// "07:00" → 7 and 0.
    public static func clock(_ text: String) -> (hour: Int, minute: Int) {
        let p = text.split(separator: ":").compactMap { Int($0) }
        guard p.count == 2, (0..<24).contains(p[0]), (0..<60).contains(p[1]) else { return (7, 0) }
        return (p[0], p[1])
    }

    public static func clock(hour: Int, minute: Int) -> String { String(format: "%02d:%02d", hour, minute) }
}

public struct ChiefPatch: Codable, Hashable, Sendable {
    public var on: Bool?
    public var workList: Bool?
    public var briefAt: String?
    public var budget: Int?
    public var quietFrom: String?
    public var quietTo: String?
    public init(on: Bool? = nil, workList: Bool? = nil, briefAt: String? = nil, budget: Int? = nil, quietFrom: String? = nil, quietTo: String? = nil) {
        self.on = on
        self.workList = workList
        self.briefAt = briefAt
        self.budget = budget
        self.quietFrom = quietFrom
        self.quietTo = quietTo
    }
}

public enum OpenWorkOwner: String, OpenEnum, CaseIterable {
    case user, other, bot
    public static let unknownValue = OpenWorkOwner.user
}

public enum OpenWorkState: String, OpenEnum {
    case open, done, dropped
    public static let unknownValue = OpenWorkState.open
}

/// One open thing: a promise, a deadline, something somebody waits for.
public struct WorkItem: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    @Lenient public var what: String
    public var who: String?
    @Lenient public var owner: OpenWorkOwner
    public var due: Date?
    /// Only the day of `due` is known.
    @Lenient public var dayOnly: Bool
    public var note: String?
    /// "chat", "user" (typed into the list), or what the bot had read.
    @Lenient public var source: String
    @Lenient public var state: OpenWorkState
    public var closed: String?
    public var closedAt: Date?

    /// It is past its time; a day counts until it is over.
    public func isLate(now: Date = Date(), calendar: Calendar = .current) -> Bool {
        guard state == .open, let due else { return false }
        return dayOnly ? calendar.startOfDay(for: due) < calendar.startOfDay(for: now) : due < now
    }

    /// "Today 17:00", "Tomorrow", "Fri 19 Mar".
    public func dueText(now: Date = Date(), calendar: Calendar = .current, locale: Locale = .current) -> String? {
        guard let due else { return nil }
        let days = calendar.dateComponents([.day], from: calendar.startOfDay(for: now), to: calendar.startOfDay(for: due)).day ?? 0
        var style = Date.FormatStyle(locale: locale, calendar: calendar, timeZone: calendar.timeZone)
        let time = dayOnly ? "" : " " + due.formatted(style.hour().minute())
        switch days {
        case 0: return "Today" + time
        case 1: return "Tomorrow" + time
        case -1: return "Yesterday" + time
        default:
            style = style.weekday(.abbreviated).day().month(.abbreviated)
            return due.formatted(style) + time
        }
    }

    /// "Anna Berg · Tomorrow 17:00"
    public func detail(now: Date = Date()) -> String {
        [who.flatMap { $0.isEmpty ? nil : $0 }.map { owner == .other ? "\($0) has to do it" : $0 }, dueText(now: now)].compactMap(\.self).joined(separator: " · ")
    }
}

public struct WorkLists: Codable, Hashable, Sendable {
    @Lenient public var open: [WorkItem]
    @Lenient public var closed: [WorkItem]
}

/// New work, or a change of some of its fields.
public struct WorkInput: Codable, Hashable, Sendable {
    public var what: String?
    public var who: String?
    public var owner: OpenWorkOwner?
    public var note: String?
    public var due: String?
    public var state: OpenWorkState?
    public init(what: String? = nil, who: String? = nil, owner: OpenWorkOwner? = nil, note: String? = nil, due: String? = nil, state: OpenWorkState? = nil) {
        self.what = what
        self.who = who
        self.owner = owner
        self.note = note
        self.due = due
        self.state = state
    }

    /// The `due` the server takes: a time, a day, or "" for none.
    public static func due(_ date: Date?, dayOnly: Bool, calendar: Calendar = .current) -> String {
        guard let date else { return "" }
        if dayOnly {
            let c = calendar.dateComponents([.year, .month, .day], from: date)
            return String(format: "%04d-%02d-%02d", c.year ?? 0, c.month ?? 0, c.day ?? 0)
        }
        return date.formatted(.iso8601)
    }
}

public enum ToldState: String, OpenEnum {
    /// `held` waits for the next brief; `brief`: it was in one.
    case sent, held, brief
    public static let unknownValue = ToldState.sent
}

/// Something the bot told the user, or wanted to.
public struct Told: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    @Lenient public var title: String
    @Lenient public var text: String
    @Lenient public var whyNow: String
    @Lenient public var state: ToldState
    /// Why it did not interrupt.
    public var reason: String?
    public var feedback: ToldFeedback?
    public var itemId: String?
    public var at: Date
}

extension Item {
    /// The interruption of a chief of staff that this message is.
    public var toldId: String? {
        guard kind == .assistantMessage else { return nil }
        return data?["told"]?["id"]?.stringValue
    }
}

extension APIClient {
    public func chief(_ bot: String) async throws -> ChiefOfStaff { try await request(.get, "/api/chief/\(Self.esc(bot))") }
    public func setChief(_ bot: String, _ patch: ChiefPatch) async throws -> ChiefOfStaff { try await request(.put, "/api/chief/\(Self.esc(bot))", body: patch) }
    public func work(_ bot: String) async throws -> WorkLists { try await request(.get, "/api/chief/\(Self.esc(bot))/work") }
    public func addWork(_ bot: String, _ input: WorkInput) async throws -> WorkItem { try await request(.post, "/api/chief/\(Self.esc(bot))/work", body: input) }
    public func updateWork(_ bot: String, _ id: String, _ input: WorkInput) async throws -> WorkItem {
        try await request(.patch, "/api/chief/\(Self.esc(bot))/work/\(Self.esc(id))", body: input)
    }
    public func deleteWork(_ bot: String, _ id: String) async throws { try await send(.delete, "/api/chief/\(Self.esc(bot))/work/\(Self.esc(id))") }
    public func told(_ bot: String) async throws -> [Told] {
        struct Body: Decodable { @Lenient var told: [Told] }
        return try await request(.get, "/api/chief/\(Self.esc(bot))/told", as: Body.self).told
    }
    /// nil takes the feedback back.
    public func toldFeedback(_ id: String, _ kind: ToldFeedback?) async throws -> Told {
        try await request(.post, "/api/chief/told/\(Self.esc(id))/feedback", body: ["kind": kind?.rawValue ?? ""])
    }
    public func deleteLesson(_ bot: String, _ id: String) async throws -> ChiefOfStaff {
        try await request(.delete, "/api/chief/\(Self.esc(bot))/lessons/\(Self.esc(id))")
    }
}

/// What the app holds about one bot as chief of staff.
public struct ChiefPage: Hashable, Sendable {
    public var settings: ChiefOfStaff
    public var work: WorkLists
    public var told: [Told]
    public init(settings: ChiefOfStaff, work: WorkLists, told: [Told]) {
        self.settings = settings
        self.work = work
        self.told = told
    }
}

extension AcornStore {
    /// Reads all about a bot as chief of staff. An older server has none.
    public func refreshChief(_ bot: String) async throws {
        do {
            async let settings = api.chief(bot)
            async let work = api.work(bot)
            async let told = api.told(bot)
            chiefs[bot] = try await ChiefPage(settings: settings, work: work, told: told)
        } catch let e as AcornError where e.status == 404 {
            throw AcornError(code: "old_server", message: "This server does not know the chief of staff yet.", hint: "Update the server to use it.", status: 404)
        }
    }

    func chiefChanged(_ bot: String) {
        guard chiefs[bot] != nil else { return }
        Task { try? await refreshChief(bot) }
    }

    public func setChief(_ bot: String, _ patch: ChiefPatch) async throws {
        let s = try await api.setChief(bot, patch)
        chiefs[bot]?.settings = s
        if patch.on != nil || patch.workList != nil { try? await refreshChief(bot) }
    }

    public func saveWork(_ bot: String, id: String?, _ input: WorkInput) async throws {
        if let id { _ = try await api.updateWork(bot, id, input) } else { _ = try await api.addWork(bot, input) }
        try await refreshChief(bot)
    }

    public func deleteWork(_ bot: String, _ id: String) async throws {
        try await api.deleteWork(bot, id)
        chiefs[bot]?.work.open.removeAll { $0.id == id }
        chiefs[bot]?.work.closed.removeAll { $0.id == id }
    }

    public func toldFeedback(_ bot: String, _ id: String, _ kind: ToldFeedback?) async throws {
        let t = try await api.toldFeedback(id, kind)
        if let i = chiefs[bot]?.told.firstIndex(where: { $0.id == id }) { chiefs[bot]?.told[i] = t }
    }

    public func deleteLesson(_ bot: String, _ id: String) async throws {
        chiefs[bot]?.settings = try await api.deleteLesson(bot, id)
    }
}
