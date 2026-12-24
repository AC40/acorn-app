import AcornApple
import AcornKit
import Foundation

// Made-up data behind the same protocols as the system's stores. For tests
// and the check tool only; never linked into the apps.

public actor MemoryCalendar: CalendarSource {
    public struct Stored: Sendable {
        public var event: EventRecord
        public var rule: RepeatRule?
        var skipped: Set<Int> = []
        public init(_ event: EventRecord, rule: RepeatRule? = nil) {
            self.event = event
            self.rule = rule
        }
    }

    public var infos: [CalendarInfo]
    public private(set) var stored: [Stored]
    private let zone: TimeZone
    private var count = 0

    public init(_ infos: [CalendarInfo], _ stored: [Stored], zone: TimeZone = .current) {
        self.infos = infos
        self.stored = stored
        self.zone = zone
    }

    public func calendars() -> [CalendarInfo] { infos }

    private var calendar: Calendar {
        var c = Calendar(identifier: .gregorian)
        c.timeZone = zone
        return c
    }

    private func dates(_ s: Stored, until end: Date) -> [EventRecord] {
        guard let rule = s.rule else { return [s.event] }
        let cal = calendar, unit: Calendar.Component = switch rule.every { case .day: .day; case .week: .day; case .month: .month; case .year: .year }
        var out: [EventRecord] = [], n = 0, made = 0
        while n < 5000 {
            guard let start = cal.date(byAdding: unit, value: n * (rule.every == .week ? 1 : rule.interval), to: s.event.start), start < end else { break }
            defer { n += 1 }
            if rule.every == .week {
                let days = rule.weekdays.isEmpty ? [cal.component(.weekday, from: s.event.start)] : rule.weekdays
                guard days.contains(cal.component(.weekday, from: start)), (n / 7) % rule.interval == 0 else { continue }
            }
            if let until = rule.until, Day(start, in: zone) > until { break }
            if let count = rule.count, made >= count { break }
            made += 1
            if s.skipped.contains(Int(start.timeIntervalSince1970)) { continue }
            var e = s.event
            e.id = "\(s.event.id)@\(Int(start.timeIntervalSince1970))"
            e.start = start
            e.end = start.addingTimeInterval(s.event.end.timeIntervalSince(s.event.start))
            e.repeats = rule.text
            if e.allDay { (e.firstDay, e.lastDay) = (Day(start, in: zone).description, Day(e.end.addingTimeInterval(-1), in: zone).description) }
            out.append(e)
        }
        return out
    }

    public func events(from: Date, to: Date) -> [EventRecord] {
        stored.flatMap { dates($0, until: to) }.filter { $0.start < to && $0.end >= from }
    }

    private func index(_ id: String) -> Int? {
        let base = id.split(separator: "@")[0]
        return stored.firstIndex { $0.event.id == base }
    }

    public func event(_ id: String) -> EventRecord? {
        guard let i = index(id) else { return nil }
        return dates(stored[i], until: .distantFuture).first { $0.id == id } ?? (stored[i].rule == nil ? stored[i].event : nil)
    }

    private func apply(_ d: EventDraft, _ e: inout EventRecord) {
        if let v = d.title { e.title = v }
        switch d.time {
        case .days(let a, let b)?:
            (e.allDay, e.firstDay, e.lastDay) = (true, a.description, b.description)
            (e.start, e.end) = (a.start(in: zone), b.start(in: zone).addingTimeInterval(86400))
        case .span(let a, let b)?: (e.allDay, e.firstDay, e.lastDay, e.start, e.end) = (false, "", "", a, b)
        case nil: break
        }
        if let v = d.location { e.location = v }
        if let v = d.notes { e.notes = v }
        if let v = d.url { e.url = v }
        if let v = d.alarmMinutes { e.alarmMinutes = v }
        if let v = d.calendar { e.calendar = v }
    }

    public func create(_ d: EventDraft) throws -> EventRecord {
        count += 1
        var e = EventRecord(id: "new-\(count)", title: "", start: Date(), end: Date())
        e.calendar = infos.first(where: \.default)?.name ?? ""
        if let c = d.calendar, !infos.contains(where: { $0.name == c && !$0.readOnly }) { throw AppleDataError(.invalid, "There is no calendar \"\(c)\" that can be changed. Calendars: \(infos.filter { !$0.readOnly }.map(\.name).joined(separator: ", ")).") }
        apply(d, &e)
        let s = Stored(e, rule: d.repeats)
        stored.append(s)
        return dates(s, until: .distantFuture).first ?? e
    }

    public func update(_ id: String, _ d: EventDraft, future: Bool) throws -> EventRecord {
        guard let i = index(id), var e = event(id) else { throw AppleDataError(.notFound) }
        guard !e.readOnly else { throw AppleDataError(.readOnly) }
        if stored[i].rule != nil, !future {
            stored[i].skipped.insert(Int(e.start.timeIntervalSince1970))
            count += 1
            e.id = "changed-\(count)"
            e.repeats = "one changed date of a repeating event"
            apply(d, &e)
            stored.append(Stored(e))
            return e
        }
        apply(d, &stored[i].event)
        if let r = d.repeats { stored[i].rule = r }
        return dates(stored[i], until: .distantFuture).first ?? stored[i].event
    }

    public func delete(_ id: String, future: Bool) throws {
        guard let i = index(id), let e = event(id) else { throw AppleDataError(.notFound) }
        if stored[i].rule != nil, !future { stored[i].skipped.insert(Int(e.start.timeIntervalSince1970)) } else { stored.remove(at: i) }
    }
}

public actor MemoryReminders: ReminderSource {
    public private(set) var all: [ReminderRecord]
    private let names: [String]
    private var count = 0
    public init(lists: [String], _ all: [ReminderRecord]) { (names, self.all) = (lists, all) }
    public func lists() -> [String] { names }
    public func reminders(done: Bool?) -> [ReminderRecord] { all.filter { done == nil || $0.done == done } }
    public func reminder(_ id: String) -> ReminderRecord? { all.first { $0.id == id } }

    private func apply(_ d: ReminderDraft, _ r: inout ReminderRecord) {
        if let v = d.title { r.title = v }
        if let v = d.notes { r.notes = v }
        if let v = d.url { r.url = v }
        if let v = d.list { r.list = v }
        if let v = d.priority { r.priority = v }
        if let v = d.done { (r.done, r.doneAt) = (v, v ? Date() : nil) }
        if let v = d.repeats { r.repeats = v.text }
        switch d.due {
        case nil: break
        case .some(.none): (r.due, r.dueDay) = (nil, "")
        case .day(let day): (r.due, r.dueDay) = (nil, day.description)
        case .at(let at, _): (r.due, r.dueDay) = (at, "")
        }
    }

    public func create(_ d: ReminderDraft) -> ReminderRecord {
        count += 1
        var r = ReminderRecord(id: "R\(count)", title: "")
        r.list = names.first ?? ""
        apply(d, &r)
        all.append(r)
        return r
    }

    public func update(_ id: String, _ d: ReminderDraft) throws -> ReminderRecord {
        guard let i = all.firstIndex(where: { $0.id == id }) else { throw AppleDataError(.notFound) }
        apply(d, &all[i])
        return all[i]
    }

    public func delete(_ id: String) { all.removeAll { $0.id == id } }
}

public actor MemoryContacts: ContactSource {
    public private(set) var all: [ContactRecord]
    public init(_ all: [ContactRecord]) { self.all = all }
    public func contacts() -> [ContactRecord] { all }
    public func contact(_ id: String) -> ContactRecord? { all.first { $0.id == id } }

    private func apply(_ d: ContactDraft, _ c: inout ContactRecord) {
        if d.givenName != nil || d.familyName != nil { c.name = [d.givenName ?? "", d.familyName ?? ""].filter { !$0.isEmpty }.joined(separator: " ") }
        if let v = d.organization { c.organization = v }
        if let v = d.jobTitle { c.jobTitle = v }
        if let v = d.phones { c.phones = v }
        if let v = d.emails { c.emails = v }
        if let v = d.birthday { c.birthday = v }
    }

    public func create(_ d: ContactDraft) -> ContactRecord {
        var c = ContactRecord(id: "C-new-\(all.count)", name: "")
        apply(d, &c)
        all.append(c)
        return c
    }

    public func update(_ id: String, _ d: ContactDraft) throws -> ContactRecord {
        guard let i = all.firstIndex(where: { $0.id == id }) else { throw AppleDataError(.notFound) }
        apply(d, &all[i])
        return all[i]
    }
}

public struct FixedLocation: LocationSource {
    public init() {}
    public func current() -> Place { Place(latitude: 52.5163, longitude: 13.3777, accuracyMeters: 20, at: Date(), place: "Pariser Platz, 10117 Berlin") }
}

public struct FixedHealth: HealthSource {
    public init() {}
    public func read(_ metrics: [String], from: Day, to: Day, zone: TimeZone) -> HealthDays {
        var days: [HealthDays.DayValues] = [], at = from.start(in: zone).addingTimeInterval(43200), n = 0
        while Day(at, in: zone) <= to {
            let all: [String: Double] = ["steps": Double(4000 + 1500 * (n % 4)), "sleep_hours": 6.5 + Double(n % 3) / 2, "active_kcal": Double(300 + 40 * n)]
            days.append(.init(day: Day(at, in: zone).description, values: all.filter { metrics.contains($0.key) }))
            at += 86400
            n += 1
        }
        let run = HealthDays.Workout(type: "running", start: from.start(in: zone).addingTimeInterval(64800), minutes: 31, kcal: 290, distanceKm: 5.1)
        return HealthDays(days: days, workouts: metrics.contains("workouts") ? [run] : [])
    }
}

/// Answers like the system, without a system.
@MainActor public final class FakePermissions: ApplePermissions {
    public var states: [AppleKind: ApplePermission]
    /// What the user answers when asked.
    public var answers: [AppleKind: ApplePermission] = [:]
    public var asked: [AppleKind] = []
    public var opened: [AppleKind] = []
    public var send: [AppleKind: ApplePermission] = [:]
    public init(_ states: [AppleKind: ApplePermission]) { self.states = states }
    public func status(_ kind: AppleKind) -> ApplePermission { states[kind] ?? .notAsked }
    /// Runs while the system's question is on the screen.
    public var whileAsking: (() -> Void)?
    public func request(_ kind: AppleKind) async -> ApplePermission {
        whileAsking?()
        if status(kind) == .notAsked { asked.append(kind); states[kind] = answers[kind] ?? .granted }
        return status(kind)
    }

    public func sendStatus(_ kind: AppleKind) -> ApplePermission? { send[kind] }
    public func openSettings(_ kind: AppleKind) { opened.append(kind) }
}

#if os(macOS)
/// Keeps what would have been sent. Nothing leaves the Mac.
public actor RecordingScripts: ScriptRunner {
    public private(set) var sent: [(app: ScriptedApp, arguments: [String])] = []
    public var failure: AppleDataError?
    /// Called after a send, e.g. to write the message into a test database.
    private let after: (@Sendable (ScriptedApp, [String]) -> Void)?
    public init(failure: AppleDataError? = nil, after: (@Sendable (ScriptedApp, [String]) -> Void)? = nil) {
        self.failure = failure
        self.after = after
    }

    public func run(_ script: String, _ arguments: [String], app: ScriptedApp) throws -> String {
        if let failure { throw failure }
        sent.append((app, arguments))
        after?(app, arguments)
        return "ok"
    }
}
#endif
