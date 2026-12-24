import AcornKit
import Foundation

/// Why a request failed. The server turns the code into words for the bot;
/// a message replaces those words when only this device knows what is wrong.
public struct AppleDataError: Error, Equatable, LocalizedError {
    public enum Code: String, Sendable {
        case kindOff = "kind_off", permissionDenied = "permission_denied", notFound = "not_found", invalid, readOnly = "read_only", unknownAction = "unknown_action", failed
    }
    public var code: Code
    public var message: String
    public init(_ code: Code, _ message: String = "") {
        self.code = code
        self.message = message
    }
    public var errorDescription: String? { message.isEmpty ? code.rawValue : message }
}

/// The params of one request.
struct Params {
    let values: [String: JSONValue]
    init(_ values: [String: JSONValue]) { self.values = values }

    func has(_ key: String) -> Bool { if let v = values[key], v != .null { return true }; return false }
    func text(_ key: String) -> String { values[key]?.stringValue ?? "" }
    func textIfGiven(_ key: String) -> String? { values[key]?.stringValue }
    func int(_ key: String) -> Int? { if case .number(let n)? = values[key] { return Int(n) }; return nil }
    func bool(_ key: String) -> Bool? { if case .bool(let b)? = values[key] { return b }; return nil }
    func flag(_ key: String) -> Bool { bool(key) ?? false }
    func texts(_ key: String) -> [String]? {
        guard case .array(let a)? = values[key] else { return nil }
        return a.compactMap(\.stringValue)
    }

    func ints(_ key: String) -> [Int]? {
        guard case .array(let a)? = values[key] else { return nil }
        return a.compactMap { if case .number(let n) = $0 { return Int(n) }; return nil }
    }

    func object(_ key: String) -> Params? {
        guard case .object(let o)? = values[key] else { return nil }
        return Params(o)
    }

    func labeled(_ key: String) -> [Labeled]? {
        guard case .array(let a)? = values[key] else { return nil }
        return a.compactMap { v in v["value"]?.stringValue.map { Labeled(label: v["label"]?.stringValue ?? "", value: $0) } }
    }

    func date(_ key: String) throws -> Date? {
        guard has(key) else { return nil }
        guard let d = Self.parse(text(key)) else { throw AppleDataError(.invalid, "\(key) is not a time.") }
        return d
    }

    func required(_ key: String) throws -> Date {
        guard let d = try date(key) else { throw AppleDataError(.invalid, "\(key) is missing.") }
        return d
    }

    func id(_ key: String = "id") throws -> String {
        let id = text(key)
        guard !id.isEmpty else { throw AppleDataError(.invalid, "\(key) is missing.") }
        return id
    }

    func limit(_ standard: Int, max most: Int) -> Int { min(Swift.max(int("limit") ?? standard, 1), most) }
    var zone: TimeZone { TimeZone(identifier: text("timeZone")) ?? .current }

    static func parse(_ s: String) -> Date? {
        (try? Date(s, strategy: .iso8601)) ?? (try? Date(s, strategy: Date.ISO8601FormatStyle(includingFractionalSeconds: true)))
    }
}

/// A calendar day without a time zone, as "2026-03-04".
public struct Day: Hashable, Comparable, Sendable, CustomStringConvertible {
    public var year, month, day: Int

    public init(year: Int, month: Int, day: Int) {
        self.year = year
        self.month = month
        self.day = day
    }

    public init?(_ s: String) {
        let p = s.split(separator: "-").compactMap { Int($0) }
        guard p.count == 3, (1...12).contains(p[1]), (1...31).contains(p[2]) else { return nil }
        self.init(year: p[0], month: p[1], day: p[2])
    }

    public init(_ date: Date, in zone: TimeZone) {
        let c = Self.calendar(zone).dateComponents([.year, .month, .day], from: date)
        self.init(year: c.year ?? 0, month: c.month ?? 1, day: c.day ?? 1)
    }

    /// The first moment of the day. In some zones that is not 00:00.
    public func start(in zone: TimeZone) -> Date {
        let cal = Self.calendar(zone)
        // Noon exists in every zone; its start of day is right also where
        // the clock changes at midnight.
        let noon = cal.date(from: DateComponents(year: year, month: month, day: day, hour: 12)) ?? .distantPast
        return cal.startOfDay(for: noon)
    }

    public var description: String { String(format: "%04d-%02d-%02d", year, month, day) }
    public static func < (a: Day, b: Day) -> Bool { (a.year, a.month, a.day) < (b.year, b.month, b.day) }

    static func calendar(_ zone: TimeZone) -> Calendar {
        var c = Calendar(identifier: .gregorian)
        c.timeZone = zone
        c.locale = Locale(identifier: "en_US_POSIX")
        return c
    }
}

/// Words that must all be in a text, without regard to case and accents.
struct Words: Sendable {
    let words: [String]
    init(_ query: String) { words = query.split(whereSeparator: \.isWhitespace).map { Self.fold(String($0)) } }
    var isEmpty: Bool { words.isEmpty }

    func match(_ texts: [String]) -> Bool {
        if words.isEmpty { return true }
        let hay = Self.fold(texts.joined(separator: "\n"))
        return words.allSatisfy { hay.contains($0) }
    }

    static func fold(_ s: String) -> String {
        s.folding(options: [.caseInsensitive, .diacriticInsensitive, .widthInsensitive], locale: nil)
    }
}

/// One page of a list that is read whole each time. The cursor names the last
/// item of the page before, so items that come or go in between shift nothing.
func page<T>(_ all: [T], limit: Int, cursor: String, id: (T) -> String) -> (items: [T], next: String) {
    var start = 0
    if let cut = cursor.firstIndex(of: "~"), let n = Int(cursor[..<cut]) {
        let last = cursor[cursor.index(after: cut)...]
        start = min(all.firstIndex { id($0) == last }.map { $0 + 1 } ?? n, all.count)
    }
    let end = min(start + limit, all.count)
    let items = Array(all[start..<end])
    return (items, end < all.count && end > start ? "\(end)~\(id(items[items.count - 1]))" : "")
}

// MARK: - What goes over the wire

public struct Labeled: Codable, Hashable, Sendable {
    public var label: String
    public var value: String
    public init(label: String, value: String) {
        self.label = label
        self.value = value
    }
}

public struct Person: Codable, Hashable, Sendable {
    public var name: String
    public var address: String
    public init(name: String = "", address: String) {
        self.name = name
        self.address = address
    }
}

public struct CalendarInfo: Codable, Hashable, Sendable {
    public var name: String
    public var account = ""
    public var readOnly = false
    public var `default` = false
    public init(name: String, account: String = "", readOnly: Bool = false, isDefault: Bool = false) {
        self.name = name
        self.account = account
        self.readOnly = readOnly
        self.default = isDefault
    }
}

public struct EventRecord: Codable, Hashable, Sendable {
    public struct Attendee: Codable, Hashable, Sendable {
        public var name = ""
        public var email = ""
        public var answer = ""
        public init(name: String = "", email: String = "", answer: String = "") {
            self.name = name
            self.email = email
            self.answer = answer
        }
    }

    public var id: String
    public var title: String
    public var start: Date
    public var end: Date
    public var allDay = false
    /// For an all-day event: its first and last day.
    public var firstDay = ""
    public var lastDay = ""
    public var calendar = ""
    public var location = ""
    public var notes = ""
    public var url = ""
    public var organizer = ""
    public var attendees: [Attendee] = []
    public var myAnswer = ""
    public var repeats = ""
    public var status = ""
    public var free = false
    public var readOnly = false
    /// Somebody else wrote the text: an invitation or a subscription.
    public var fromOthers = false
    public var alarmMinutes: [Int] = []

    public init(id: String, title: String, start: Date, end: Date) {
        self.id = id
        self.title = title
        self.start = start
        self.end = end
    }
}

/// How something repeats.
public struct RepeatRule: Hashable, Sendable {
    public enum Unit: String, Sendable { case day, week, month, year }
    public var every: Unit
    public var interval = 1
    /// 1 = Sunday … 7 = Saturday, as in EventKit.
    public var weekdays: [Int] = []
    public var until: Day?
    public var count: Int?

    public init(every: Unit, interval: Int = 1, weekdays: [Int] = [], until: Day? = nil, count: Int? = nil) {
        self.every = every
        self.interval = interval
        self.weekdays = weekdays
        self.until = until
        self.count = count
    }

    static let dayNames = ["sun", "mon", "tue", "wed", "thu", "fri", "sat"]

    init(_ p: Params) throws {
        guard let unit = Unit(rawValue: p.text("every")) else { throw AppleDataError(.invalid, "repeat.every is not known.") }
        every = unit
        interval = max(p.int("interval") ?? 1, 1)
        weekdays = (p.texts("days") ?? []).compactMap { Self.dayNames.firstIndex(of: $0).map { $0 + 1 } }
        until = Day(p.text("until"))
        count = p.int("count").flatMap { $0 > 0 ? $0 : nil }
    }

    /// "every 2 weeks on mon, thu until 2026-12-31".
    public var text: String {
        var s = interval == 1 ? "every \(every.rawValue)" : "every \(interval) \(every.rawValue)s"
        if !weekdays.isEmpty { s += " on " + weekdays.sorted { ($0 + 5) % 7 < ($1 + 5) % 7 }.map { Self.dayNames[$0 - 1] }.joined(separator: ", ") }
        if let until { s += " until \(until)" }
        if let count { s += ", \(count) times" }
        return s
    }
}

/// New or changed fields of an event; nil leaves a field as it is.
public struct EventDraft: Hashable, Sendable {
    public enum Time: Hashable, Sendable { case days(Day, Day), span(Date, Date) }
    public var title: String?
    public var time: Time?
    public var zone: TimeZone?
    public var calendar: String?
    public var location: String?
    public var notes: String?
    public var url: String?
    public var alarmMinutes: [Int]?
    public var repeats: RepeatRule?

    init(_ p: Params) throws {
        title = p.textIfGiven("title")
        if p.has("firstDay") {
            guard let first = Day(p.text("firstDay")), let last = Day(p.text("lastDay")), first <= last else { throw AppleDataError(.invalid, "The days are not valid.") }
            time = .days(first, last)
        } else if p.has("start") {
            let start = try p.required("start"), end = try p.required("end")
            guard start <= end else { throw AppleDataError(.invalid, "The end is before the start.") }
            time = .span(start, end)
        }
        zone = TimeZone(identifier: p.text("timeZone"))
        calendar = p.textIfGiven("calendar").flatMap { $0.isEmpty ? nil : $0 }
        location = p.textIfGiven("location")
        notes = p.textIfGiven("notes")
        url = p.textIfGiven("url")
        alarmMinutes = p.ints("alarmMinutes")
        repeats = try p.object("repeat").map { try RepeatRule($0) }
    }
}

public struct ReminderRecord: Codable, Hashable, Sendable {
    public var id: String
    public var title: String
    public var list = ""
    public var notes = ""
    public var url = ""
    public var due: Date?
    public var dueDay = ""
    public var done = false
    public var doneAt: Date?
    public var priority = ""
    public var repeats = ""
    public var readOnly = false
    public init(id: String, title: String) {
        self.id = id
        self.title = title
    }
}

public struct ReminderDraft: Hashable, Sendable {
    public enum Due: Hashable, Sendable { case none, day(Day), at(Date, TimeZone) }
    public var title: String?
    public var due: Due?
    public var list: String?
    public var notes: String?
    public var url: String?
    public var priority: String?
    public var done: Bool?
    public var repeats: RepeatRule?

    init(_ p: Params) throws {
        title = p.textIfGiven("title")
        if p.flag("noDue") { due = Due.none } else if p.has("dueDay") {
            guard let d = Day(p.text("dueDay")) else { throw AppleDataError(.invalid, "dueDay is not a day.") }
            due = .day(d)
        } else if let at = try p.date("due") { due = .at(at, p.zone) }
        list = p.textIfGiven("list").flatMap { $0.isEmpty ? nil : $0 }
        notes = p.textIfGiven("notes")
        url = p.textIfGiven("url")
        priority = p.textIfGiven("priority").flatMap { $0.isEmpty ? nil : $0 }
        done = p.bool("done")
        repeats = try p.object("repeat").map { try RepeatRule($0) }
    }
}

public struct ContactRecord: Codable, Hashable, Sendable {
    public var id: String
    public var name: String
    public var nickname = ""
    public var organization = ""
    public var jobTitle = ""
    public var phones: [Labeled] = []
    public var emails: [Labeled] = []
    public var addresses: [Labeled] = []
    public var urls: [Labeled] = []
    public var related: [Labeled] = []
    public var birthday = ""
    public var isTheUser = false
    public init(id: String, name: String) {
        self.id = id
        self.name = name
    }
}

public struct ContactDraft: Hashable, Sendable {
    public var givenName: String?
    public var familyName: String?
    public var organization: String?
    public var jobTitle: String?
    public var phones: [Labeled]?
    public var emails: [Labeled]?
    public var birthday: String?

    init(_ p: Params) {
        givenName = p.textIfGiven("givenName")
        familyName = p.textIfGiven("familyName")
        organization = p.textIfGiven("organization")
        jobTitle = p.textIfGiven("jobTitle")
        phones = p.labeled("phones")
        emails = p.labeled("emails")
        birthday = p.textIfGiven("birthday")
    }
}

public struct NoteRecord: Codable, Hashable, Sendable {
    public var id: String
    public var title: String
    public var folder = ""
    public var account = ""
    public var changed: Date
    public var created: Date?
    public var snippet = ""
    public var locked = false
    public var pinned = false
    public var hasAttachments = false
    public var text: String?
    public var length: Int?
    public var offset: Int?
    public init(id: String, title: String, changed: Date) {
        self.id = id
        self.title = title
        self.changed = changed
    }
}

public struct MailboxInfo: Codable, Hashable, Sendable {
    public var name: String
    public var account: String
    public var total: Int
    public var unread: Int
}

public struct MailRecord: Codable, Hashable, Sendable {
    public var id: String
    public var subject = ""
    public var from = Person(address: "")
    public var to: [Person] = []
    public var cc: [Person] = []
    public var date: Date
    public var mailbox = ""
    public var account = ""
    public var unread = false
    public var flagged = false
    public var snippet = ""
    public var attachments: [String] = []
    public var text: String?
    public var offset: Int?
    public var length: Int?
    /// The whole mail is not on this Mac.
    public var partial = false
    public init(id: String, date: Date) {
        self.id = id
        self.date = date
    }
}

public struct MailQuery: Sendable {
    public var words = "", from = "", to = "", mailbox = "", account = ""
    public var unread = false, flagged = false
    public var since: Date?, before: Date?
    public var limit = 20
    public var cursor = ""
    public init() {}
}

public struct MailDraft: Hashable, Sendable {
    public var from: String
    public var to, cc, bcc: [String]
    public var subject, text: String
}

public struct ChatRecord: Codable, Hashable, Sendable {
    public var id: String
    public var name = ""
    public var people: [Person] = []
    public var group = false
    public var service = ""
    public var lastDate: Date?
    public var lastText = ""
    public var lastFromUser = false
    public var unread = 0
    public init(id: String) { self.id = id }
}

public struct MessageRecord: Codable, Hashable, Sendable {
    public var id: String
    public var chat = ""
    public var chatName = ""
    public var from = Person(address: "")
    public var fromUser = false
    public var date: Date
    public var text = ""
    public var attachments: [String] = []
}

public struct Place: Codable, Hashable, Sendable {
    public var latitude, longitude, accuracyMeters: Double
    public var at: Date
    public var place = ""
    /// The user shares only the rough position.
    public var rough = false
    public init(latitude: Double, longitude: Double, accuracyMeters: Double, at: Date, place: String = "", rough: Bool = false) {
        self.latitude = latitude
        self.longitude = longitude
        self.accuracyMeters = accuracyMeters
        self.at = at
        self.place = place
        self.rough = rough
    }
}

public struct HealthDays: Codable, Hashable, Sendable {
    public struct DayValues: Codable, Hashable, Sendable {
        public var day: String
        public var values: [String: Double]
        public init(day: String, values: [String: Double]) {
            self.day = day
            self.values = values
        }
    }

    public struct Workout: Codable, Hashable, Sendable {
        public var type: String
        public var start: Date
        public var minutes, kcal, distanceKm: Double
        public init(type: String, start: Date, minutes: Double, kcal: Double, distanceKm: Double) {
            self.type = type
            self.start = start
            self.minutes = minutes
            self.kcal = kcal
            self.distanceKm = distanceKm
        }
    }

    public var days: [DayValues]
    public var workouts: [Workout]
    public init(days: [DayValues], workouts: [Workout] = []) {
        self.days = days
        self.workouts = workouts
    }
}
