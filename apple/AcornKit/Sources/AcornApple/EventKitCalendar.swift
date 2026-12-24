@preconcurrency import EventKit
import Foundation

extension RepeatRule {
    init?(_ r: EKRecurrenceRule) {
        let unit: Unit? = switch r.frequency {
        case .daily: .day
        case .weekly: .week
        case .monthly: .month
        case .yearly: .year
        @unknown default: nil
        }
        guard let unit else { return nil }
        self.init(every: unit, interval: r.interval, weekdays: unit == .week ? (r.daysOfTheWeek ?? []).map(\.dayOfTheWeek.rawValue) : [])
        if let end = r.recurrenceEnd {
            if let d = end.endDate { until = Day(d, in: .current) } else if end.occurrenceCount > 0 { count = end.occurrenceCount }
        }
    }

    func rule(in zone: TimeZone) -> EKRecurrenceRule {
        let frequency: EKRecurrenceFrequency = switch every {
        case .day: .daily
        case .week: .weekly
        case .month: .monthly
        case .year: .yearly
        }
        let end = until.map { d in
            // The last day counts whole.
            EKRecurrenceEnd(end: d.start(in: zone).addingTimeInterval(86400 - 1))
        } ?? count.map { EKRecurrenceEnd(occurrenceCount: $0) }
        let days = weekdays.compactMap { EKWeekday(rawValue: $0).map { EKRecurrenceDayOfWeek($0) } }
        return EKRecurrenceRule(recurrenceWith: frequency, interval: interval, daysOfTheWeek: days.isEmpty ? nil : days,
                                daysOfTheMonth: nil, monthsOfTheYear: nil, weeksOfTheYear: nil, daysOfTheYear: nil, setPositions: nil, end: end)
    }
}

/// The system's store. One that was made before the user allowed access stays
/// empty until the app starts again, so a change of the permission makes a
/// new one.
private final class EventAccess {
    private let type: EKEntityType
    private var made: (store: EKEventStore, status: EKAuthorizationStatus)?

    init(_ type: EKEntityType) { self.type = type }

    var store: EKEventStore {
        let now = EKEventStore.authorizationStatus(for: type)
        if let made, made.status == now { return made.store }
        let store = EKEventStore()
        made = (store, now)
        return store
    }
}

/// The system's calendars (EventKit).
public actor EventKitCalendar: CalendarSource {
    private let access = EventAccess(.event)
    private var store: EKEventStore { access.store }
    public init() {}

    public func calendars() -> [CalendarInfo] {
        let standard = store.defaultCalendarForNewEvents?.calendarIdentifier
        return store.calendars(for: .event).map {
            CalendarInfo(name: $0.title, account: $0.source?.title ?? "", readOnly: !$0.allowsContentModifications, isDefault: $0.calendarIdentifier == standard)
        }.sorted { ($0.account, $0.name) < ($1.account, $1.name) }
    }

    public func events(from: Date, to: Date) -> [EventRecord] {
        store.events(matching: store.predicateForEvents(withStart: from, end: to, calendars: nil)).map(record)
    }

    public func event(_ id: String) -> EventRecord? { find(id).map(record) }

    // MARK: Ids

    /// All dates of a repeating event share one identifier, so the id also
    /// names the date: "<identifier>@<seconds>".
    private func id(_ e: EKEvent) -> String {
        let base = e.eventIdentifier ?? e.calendarItemIdentifier
        guard e.hasRecurrenceRules || e.isDetached, let date = e.occurrenceDate else { return base }
        return "\(base)@\(Int(date.timeIntervalSince1970))"
    }

    private func find(_ id: String) -> EKEvent? {
        guard let cut = id.lastIndex(of: "@"), let seconds = TimeInterval(id[id.index(after: cut)...]) else { return store.event(withIdentifier: id) }
        let base = String(id[..<cut]), date = Date(timeIntervalSince1970: seconds)
        guard let first = store.event(withIdentifier: base) else { return nil }
        func isIt(_ e: EKEvent) -> Bool { e.occurrenceDate.map { abs($0.timeIntervalSince(date)) < 1 } ?? false }
        if isIt(first) { return first }
        let near = store.predicateForEvents(withStart: date.addingTimeInterval(-86400), end: date.addingTimeInterval(86400 * 2), calendars: first.calendar.map { [$0] })
        return store.events(matching: near).first { $0.eventIdentifier == base && isIt($0) }
    }

    // MARK: Reading

    private func record(_ e: EKEvent) -> EventRecord {
        var r = EventRecord(id: id(e), title: e.title ?? "", start: e.startDate, end: e.endDate)
        r.allDay = e.isAllDay
        if e.isAllDay {
            // EventKit gives an all-day event in this device's zone.
            let first = Day(e.startDate, in: .current)
            r.firstDay = first.description
            r.lastDay = max(first, Day(e.endDate.addingTimeInterval(-1), in: .current)).description
        }
        r.calendar = e.calendar?.title ?? ""
        r.location = e.location ?? ""
        r.notes = e.notes ?? ""
        r.url = e.url?.absoluteString ?? ""
        let invited = e.organizer.map { !$0.isCurrentUser } ?? false
        r.organizer = e.organizer.map { $0.name ?? Self.address($0) } ?? ""
        r.attendees = (e.attendees ?? []).map { .init(name: $0.name ?? "", email: Self.address($0), answer: Self.answer($0.participantStatus)) }
        r.myAnswer = e.attendees?.first(where: \.isCurrentUser).map { Self.answer($0.participantStatus) } ?? ""
        r.repeats = e.recurrenceRules?.first.flatMap(RepeatRule.init)?.text ?? (e.isDetached ? "one changed date of a repeating event" : "")
        r.status = switch e.status { case .tentative: "tentative"; case .canceled: "cancelled"; default: "" }
        r.free = e.availability == .free
        r.readOnly = !(e.calendar?.allowsContentModifications ?? false) || invited
        r.fromOthers = invited || e.calendar?.type == .subscription
        r.alarmMinutes = (e.alarms ?? []).filter { $0.absoluteDate == nil && $0.relativeOffset <= 0 }.map { Int(-$0.relativeOffset / 60) }
        return r
    }

    private static func address(_ p: EKParticipant) -> String {
        let s = p.url.absoluteString
        return s.lowercased().hasPrefix("mailto:") ? String(s.dropFirst(7)).removingPercentEncoding ?? "" : ""
    }

    private static func answer(_ s: EKParticipantStatus) -> String {
        switch s {
        case .accepted, .completed, .inProcess: "accepted"
        case .declined: "declined"
        case .tentative: "maybe"
        case .pending: "no answer yet"
        default: ""
        }
    }

    // MARK: Changing

    private func calendar(_ name: String?) throws -> EKCalendar {
        let open = store.calendars(for: .event).filter(\.allowsContentModifications)
        guard let name else {
            guard let c = store.defaultCalendarForNewEvents ?? open.first else { throw AppleDataError(.readOnly, "There is no calendar that can be changed.") }
            return c
        }
        if let c = open.first(where: { Words.fold($0.title) == Words.fold(name) }) { return c }
        throw AppleDataError(.invalid, "There is no calendar \"\(name)\" that can be changed. Calendars: \(open.map(\.title).joined(separator: ", ")).")
    }

    private func apply(_ d: EventDraft, to e: EKEvent) throws {
        if let v = d.title { e.title = v }
        switch d.time {
        case .days(let first, let last):
            e.isAllDay = true
            e.timeZone = nil
            e.startDate = first.start(in: .current)
            e.endDate = last.start(in: .current)
        case .span(let start, let end):
            e.isAllDay = false
            e.timeZone = d.zone ?? .current
            e.startDate = start
            e.endDate = end
        case nil: break
        }
        if let v = d.location { e.location = v.isEmpty ? nil : v }
        if let v = d.notes { e.notes = v.isEmpty ? nil : v }
        if let v = d.url { e.url = v.isEmpty ? nil : URL(string: v) }
        if let v = d.alarmMinutes { e.alarms = v.map { EKAlarm(relativeOffset: -Double($0) * 60) } }
        if let v = d.repeats { e.recurrenceRules = [v.rule(in: d.zone ?? .current)] }
        if let name = d.calendar, name != e.calendar?.title { e.calendar = try calendar(name) }
    }

    private func changeable(_ id: String) throws -> EKEvent {
        guard let e = find(id) else { throw AppleDataError(.notFound) }
        guard !record(e).readOnly else { throw AppleDataError(.readOnly) }
        return e
    }

    public func create(_ d: EventDraft) throws -> EventRecord {
        let e = EKEvent(eventStore: store)
        e.calendar = try calendar(d.calendar)
        try apply(d, to: e)
        try store.save(e, span: .thisEvent, commit: true)
        return record(e)
    }

    public func update(_ id: String, _ d: EventDraft, future: Bool) throws -> EventRecord {
        let e = try changeable(id)
        do {
            try apply(d, to: e)
            try store.save(e, span: future ? .futureEvents : .thisEvent, commit: true)
        } catch {
            store.reset()
            throw error
        }
        return record(e)
    }

    public func delete(_ id: String, future: Bool) throws {
        try store.remove(changeable(id), span: future ? .futureEvents : .thisEvent, commit: true)
    }
}

/// The system's reminders (EventKit).
public actor EventKitReminders: ReminderSource {
    private let access = EventAccess(.reminder)
    private var store: EKEventStore { access.store }
    public init() {}

    public func lists() -> [String] { store.calendars(for: .reminder).map(\.title).sorted() }

    public func reminders(done: Bool?) async -> [ReminderRecord] {
        let predicate = switch done {
        case nil: store.predicateForReminders(in: nil)
        case true?: store.predicateForCompletedReminders(withCompletionDateStarting: nil, ending: nil, calendars: nil)
        case false?: store.predicateForIncompleteReminders(withDueDateStarting: nil, ending: nil, calendars: nil)
        }
        return await withCheckedContinuation { c in
            _ = store.fetchReminders(matching: predicate) { c.resume(returning: ($0 ?? []).map(Self.record)) }
        }
    }

    public func reminder(_ id: String) -> ReminderRecord? { find(id).map(Self.record) }
    private func find(_ id: String) -> EKReminder? { store.calendarItem(withIdentifier: id) as? EKReminder }

    private static func record(_ r: EKReminder) -> ReminderRecord {
        var o = ReminderRecord(id: r.calendarItemIdentifier, title: r.title ?? "")
        o.list = r.calendar?.title ?? ""
        o.notes = r.notes ?? ""
        o.url = r.url?.absoluteString ?? ""
        if let c = r.dueDateComponents {
            if c.hour == nil, let y = c.year, let m = c.month, let d = c.day {
                o.dueDay = Day(year: y, month: m, day: d).description
            } else {
                o.due = Day.calendar(c.timeZone ?? .current).date(from: c)
            }
        }
        o.done = r.isCompleted
        o.doneAt = r.completionDate
        o.priority = switch r.priority { case 1...4: "high"; case 5: "medium"; case 6...9: "low"; default: "" }
        o.repeats = r.recurrenceRules?.first.flatMap(RepeatRule.init)?.text ?? ""
        o.readOnly = !(r.calendar?.allowsContentModifications ?? false)
        return o
    }

    private func apply(_ d: ReminderDraft, to r: EKReminder) throws {
        if let v = d.title { r.title = v }
        if let v = d.notes { r.notes = v.isEmpty ? nil : v }
        if let v = d.url { r.url = v.isEmpty ? nil : URL(string: v) }
        if let v = d.priority { r.priority = ["high": 1, "medium": 5, "low": 9][v] ?? 0 }
        var zone = TimeZone.current
        switch d.due {
        case nil: break
        case .some(.none):
            r.dueDateComponents = nil
            r.recurrenceRules = nil
            r.alarms = nil
        case .day(let day):
            r.dueDateComponents = DateComponents(year: day.year, month: day.month, day: day.day)
            r.alarms = nil
        case .at(let at, let z):
            zone = z
            var c = Day.calendar(z).dateComponents([.year, .month, .day, .hour, .minute], from: at)
            c.calendar = Day.calendar(z)
            c.timeZone = z
            r.dueDateComponents = c
            // Without an alarm the Reminders app shows the time but stays silent.
            r.alarms = [EKAlarm(absoluteDate: at)]
        }
        if let v = d.repeats { r.recurrenceRules = [v.rule(in: zone)] }
        if let v = d.done { r.isCompleted = v }
        if let name = d.list, name != r.calendar?.title { r.calendar = try list(name) }
    }

    private func list(_ name: String?) throws -> EKCalendar {
        let open = store.calendars(for: .reminder).filter(\.allowsContentModifications)
        guard let name else {
            guard let c = store.defaultCalendarForNewReminders() ?? open.first else { throw AppleDataError(.readOnly, "There is no list that can be changed.") }
            return c
        }
        if let c = open.first(where: { Words.fold($0.title) == Words.fold(name) }) { return c }
        throw AppleDataError(.invalid, "There is no list \"\(name)\" that can be changed. Lists: \(open.map(\.title).joined(separator: ", ")).")
    }

    public func create(_ d: ReminderDraft) throws -> ReminderRecord {
        let r = EKReminder(eventStore: store)
        r.calendar = try list(d.list)
        try apply(d, to: r)
        try store.save(r, commit: true)
        return Self.record(r)
    }

    public func update(_ id: String, _ d: ReminderDraft) throws -> ReminderRecord {
        guard let r = find(id) else { throw AppleDataError(.notFound) }
        guard r.calendar?.allowsContentModifications ?? false else { throw AppleDataError(.readOnly) }
        do {
            try apply(d, to: r)
            try store.save(r, commit: true)
        } catch {
            store.reset()
            throw error
        }
        return Self.record(r)
    }

    public func delete(_ id: String) throws {
        guard let r = find(id) else { throw AppleDataError(.notFound) }
        guard r.calendar?.allowsContentModifications ?? false else { throw AppleDataError(.readOnly) }
        try store.remove(r, commit: true)
    }
}
