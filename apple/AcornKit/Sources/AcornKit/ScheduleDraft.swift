import Foundation

/// The schedule builder's model: what people pick, converted to and from a
/// protocol `Schedule`, with a human preview.
public enum ScheduleDraft: Hashable, Sendable {
    case everyHours(Int)
    case everyMinutes(Int)
    case dailyAt(hour: Int, minute: Int)
    /// Weekdays: 1 = Monday … 7 = Sunday.
    case weekly(days: Set<Int>, hour: Int, minute: Int)
    case custom(cron: String)
    case once(Date)

    /// True for "every N hours / minutes", which has no time of day.
    public var isInterval: Bool {
        switch self {
        case .everyHours, .everyMinutes: return true
        default: return false
        }
    }

    public enum Mode: String, CaseIterable, Identifiable, Sendable {
        case interval, daily, weekly, custom, once
        public var id: String { rawValue }
        public var title: String {
            switch self {
            case .interval: return String(localized: "Every N hours")
            case .daily: return String(localized: "Daily")
            case .weekly: return String(localized: "Weekdays")
            case .custom: return String(localized: "Custom cron")
            case .once: return String(localized: "Once")
            }
        }
    }

    public var mode: Mode {
        switch self {
        case .everyHours, .everyMinutes: return .interval
        case .dailyAt: return .daily
        case .weekly: return .weekly
        case .custom: return .custom
        case .once: return .once
        }
    }

    public func schedule(timezone: String = TimeZone.current.identifier) -> Schedule {
        switch self {
        case .everyHours(let h): return .every(seconds: max(1, h) * 3600)
        case .everyMinutes(let m): return .every(seconds: max(1, m) * 60)
        case .dailyAt(let h, let m): return .cron("\(m) \(h) * * *", timezone: timezone)
        case .weekly(let days, let h, let m):
            let cronDays = days.sorted().map { $0 == 7 ? 0 : $0 }.sorted().map(String.init).joined(separator: ",")
            return .cron("\(m) \(h) * * \(cronDays.isEmpty ? "*" : Self.compactDays(cronDays))", timezone: timezone)
        case .custom(let cron): return .cron(cron.trimmingCharacters(in: .whitespaces), timezone: timezone)
        case .once(let date): return .once(at: date)
        }
    }

    private static func compactDays(_ list: String) -> String {
        switch list {
        case "1,2,3,4,5": return "1-5"
        case "0,6": return "0,6"
        case "0,1,2,3,4,5,6": return "*"
        default: return list
        }
    }

    /// Builds a draft from a schedule; anything unusual becomes `.custom`.
    public init(_ schedule: Schedule) {
        switch schedule.type {
        case .interval:
            let s = schedule.everySeconds ?? 3600
            self = s % 3600 == 0 ? .everyHours(s / 3600) : .everyMinutes(max(1, s / 60))
        case .once:
            self = .once(schedule.at ?? Date())
        case .cron:
            let expr = schedule.cron ?? ""
            if let parsed = CronExpression(expr) {
                if let h = parsed.everyNHours { self = .everyHours(h); return }
                if let (h, m) = parsed.fixedTime {
                    if parsed.isEveryDay { self = .dailyAt(hour: h, minute: m); return }
                    if let days = parsed.weekdays { self = .weekly(days: days, hour: h, minute: m); return }
                }
            }
            self = .custom(cron: expr)
        }
    }

    public var humanText: String { ScheduleText.describe(schedule()) }
}

extension ScheduleDraft {
    /// A schedule named in plain words ("every morning", "every 2 hours",
    /// "weekdays at 9", "daily at 18:30"), for a routine started from the
    /// message field. Nil when the text names none.
    public static func guess(from text: String) -> ScheduleDraft? {
        let t = " " + ScheduleWords.inEnglish(text).lowercased().replacingOccurrences(of: ",", with: " ") + " "
        if t.contains(" every hour ") || t.contains(" hourly ") { return .everyHours(1) }  // stays English
        let every = t.range(of: " every ").flatMap { Int(t[$0.upperBound...].drop { $0 == " " }.prefix(while: \.isNumber)) } ?? 0
        if every > 0, t.contains(" hours") { return .everyHours(every) }
        if every > 0, t.contains(" minutes") { return .everyMinutes(max(5, every)) }

        let part = PartOfDay.allCases.first { t.contains(" \($0.rawValue) ") || t.contains(" \($0.rawValue)s ") }
        let at = clockTime(in: t, part) ?? part.map { ($0.usualHour, 0) }
        if let days = weekdays(in: t) { return .weekly(days: days, hour: at?.0 ?? 9, minute: at?.1 ?? 0) }
        let isDaily = t.contains(" every day ") || t.contains(" daily ") || t.contains(" each day ")  // stays English
        if isDaily { return .dailyAt(hour: at?.0 ?? 8, minute: at?.1 ?? 0) }
        if let at, t.contains(" every ") || part != nil && t.contains(" each ") { return .dailyAt(hour: at.0, minute: at.1) }
        return nil
    }

    private enum PartOfDay: String, CaseIterable {
        case morning, noon, afternoon, evening, night

        /// When nothing says the hour.
        var usualHour: Int {
            switch self {
            case .morning: 8
            case .noon: 12
            case .afternoon: 15
            case .evening: 18
            case .night: 21
            }
        }

        /// "At 7" in the evening is 19:00. At night only the hours before
        /// midnight: "every night at 2" is 02:00.
        func isAfterNoon(_ hour: Int) -> Bool {
            switch self {
            case .afternoon, .evening: (1...11).contains(hour)
            case .night: (5...11).contains(hour)
            case .morning, .noon: false
            }
        }
    }

    /// "at 9", "at 9:30", "at 18:00", "at 7am", "at 7 pm".
    private static func clockTime(in t: String, _ part: PartOfDay?) -> (Int, Int)? {
        guard let m = t.firstMatch(of: #/ at (\d{1,2})(?!\d)(?::(\d{1,2}))? ?(am\b|pm\b)?/#), let hour = Int(m.1), hour < 24 else { return nil }
        let minute = m.2.flatMap { Int($0) } ?? 0
        guard minute < 60 else { return nil }
        switch m.3 {
        case "pm"?: return (hour < 12 ? hour + 12 : hour, minute)
        case "am"?: return (hour == 12 ? 0 : hour, minute)
        default: return (part?.isAfterNoon(hour) == true ? hour + 12 : hour, minute)
        }
    }

    /// The days a text names (1 = Monday); nil when it names none.
    private static func weekdays(in t: String) -> Set<Int>? {
        if t.contains(" weekday") || t.contains(" workday") { return [1, 2, 3, 4, 5] }
        let names = ["monday", "tuesday", "wednesday", "thursday", "friday", "saturday", "sunday"]
        let days = Set(names.enumerated().filter { t.contains(" " + $0.element) }.map { $0.offset + 1 })
        return days.isEmpty ? nil : days
    }
}

/// Human descriptions of schedules ("Every day at 08:00").
public enum ScheduleText {
    public static func describe(_ schedule: Schedule, locale: Locale = .current) -> String {
        switch schedule.type {
        case .interval:
            let s = schedule.everySeconds ?? 0
            if s <= 0 { return String(localized: "Never") }
            if s % 86400 == 0 { return s == 86400 ? String(localized: "Every day") : String(localized: "Every \(s / 86400) days") }
            if s % 3600 == 0 { return s == 3600 ? String(localized: "Every hour") : String(localized: "Every \(s / 3600) hours") }
            if s % 60 == 0 { return s == 60 ? String(localized: "Every minute") : String(localized: "Every \(s / 60) minutes") }
            return String(localized: "Every \(s) seconds")
        case .once:
            guard let at = schedule.at else { return String(localized: "Once") }
            return once(at)
        case .cron:
            let expr = schedule.cron ?? ""
            guard let c = CronExpression(expr) else { return expr.isEmpty ? String(localized: "No schedule") : String(localized: "Custom (\(expr))") }
            if let h = c.everyNHours { return h == 1 ? String(localized: "Every hour") : String(localized: "Every \(h) hours") }
            if let m = c.everyNMinutes { return m == 1 ? String(localized: "Every minute") : String(localized: "Every \(m) minutes") }
            if let (h, m) = c.fixedTime {
                let time = timeString(hour: h, minute: m, locale: locale)
                if c.isEveryDay { return String(localized: "Every day at \(time)") }
                if let days = c.weekdays {
                    if days == [1, 2, 3, 4, 5] { return String(localized: "Weekdays at \(time)") }
                    if days == [6, 7] { return String(localized: "Weekends at \(time)") }
                    return dayList(days, at: time, locale: locale)
                }
            }
            if c.hour == "*", c.minute.allSatisfy(\.isNumber), c.isEveryDay { return String(localized: "Every hour at :\(c.minute.count == 1 ? "0" + c.minute : c.minute)") }
            return String(localized: "Custom (\(expr))")
        }
    }

    /// A single run, in the reader's own time zone: "Today at 09:15".
    public static func once(_ at: Date, now: Date = Date(), calendar: Calendar = .current) -> String {
        let time = at.formatted(date: .omitted, time: .shortened)
        if calendar.isDate(at, inSameDayAs: now) { return String(localized: "Today at \(time)") }
        if let tomorrow = calendar.date(byAdding: .day, value: 1, to: now), calendar.isDate(at, inSameDayAs: tomorrow) { return String(localized: "Tomorrow at \(time)") }
        return String(localized: "Once, \(at.formatted(date: .abbreviated, time: .shortened))")
    }

    public static func timeString(hour: Int, minute: Int, locale: Locale = .current) -> String {
        var comps = DateComponents()
        comps.hour = hour
        comps.minute = minute
        let cal = Calendar(identifier: .gregorian)
        guard let date = cal.date(from: comps) else { return String(format: "%02d:%02d", hour, minute) }
        var style = Date.FormatStyle(date: .omitted, time: .shortened)
        style.locale = locale
        style.timeZone = cal.timeZone
        return date.formatted(style)
    }

    static func dayList(_ days: Set<Int>, at time: String, locale: Locale) -> String {
        var cal = Calendar(identifier: .gregorian)
        cal.locale = locale
        let names = cal.weekdaySymbols // Sunday first
        let sorted = days.sorted().map { names[$0 % 7] }
        if sorted.count == 1 { return String(localized: "\(sorted[0])s at \(time)") }
        // "Mondays and Fridays" is English; other languages name the days.
        let words = Locale.appIsEnglish ? sorted.map { $0 + "s" } : sorted
        return String(localized: "\(words.dropLast().joined(separator: ", ")) and \(words.last!) at \(time)")
    }
}

/// A five-field cron expression, parsed just enough for previews.
struct CronExpression {
    var minute: String
    var hour: String
    var dayOfMonth: String
    var month: String
    var dayOfWeek: String

    init?(_ expr: String) {
        let parts = expr.split(whereSeparator: \.isWhitespace).map(String.init)
        guard parts.count == 5 else { return nil }
        (minute, hour, dayOfMonth, month, dayOfWeek) = (parts[0], parts[1], parts[2], parts[3], parts[4])
    }

    var isEveryDay: Bool { dayOfMonth == "*" && month == "*" && dayOfWeek == "*" }

    var everyNHours: Int? {
        guard minute == "0", dayOfMonth == "*", month == "*", dayOfWeek == "*" else { return nil }
        if hour == "*" { return 1 }
        if hour.hasPrefix("*/"), let n = Int(hour.dropFirst(2)), n > 0 { return n }
        return nil
    }

    var everyNMinutes: Int? {
        guard hour == "*", dayOfMonth == "*", month == "*", dayOfWeek == "*" else { return nil }
        if minute == "*" { return 1 }
        if minute.hasPrefix("*/"), let n = Int(minute.dropFirst(2)), n > 0 { return n }
        return nil
    }

    var fixedTime: (Int, Int)? {
        guard let h = Int(hour), let m = Int(minute), (0..<24).contains(h), (0..<60).contains(m) else { return nil }
        return (h, m)
    }

    /// Days of week as 1 = Monday … 7 = Sunday, when only day-of-week is set.
    var weekdays: Set<Int>? {
        guard dayOfMonth == "*", month == "*", dayOfWeek != "*" else { return nil }
        var out = Set<Int>()
        for part in dayOfWeek.split(separator: ",") {
            if part.contains("-") {
                let ends = part.split(separator: "-").compactMap { Int($0) }
                guard ends.count == 2, ends[0] <= ends[1] else { return nil }
                for d in ends[0]...ends[1] { out.insert(d == 0 ? 7 : d) }
            } else if let d = Int(part), (0...7).contains(d) {
                out.insert(d == 0 ? 7 : d)
            } else {
                return nil
            }
        }
        return out.isEmpty ? nil : out
    }
}

extension Routine {
    /// When the routine runs, in words. A single run is worked out here, in
    /// this device's time zone; the server's text for it is in UTC.
    public var scheduleText: String {
        // Without a trigger it only runs by hand, and the server says so.
        if triggers.isEmpty { return humanSchedule }
        // Two watches have the same words; once is enough.
        var words: [String] = []
        for t in triggers.map(\.text) where !words.contains(t) { words.append(t) }
        return words.joined(separator: " · ")
    }
}

extension RoutineTrigger {
    /// The trigger in words. A one-time schedule is worked out here, in this
    /// device's time zone; the server's text for it is in UTC.
    public var text: String {
        if type == .schedule, let schedule, schedule.type == .once || humanText.isEmpty { return ScheduleText.describe(schedule) }
        if !Locale.appIsEnglish, type == .schedule, let schedule { return ScheduleText.describe(schedule) }
        if !humanText.isEmpty { return humanText }
        switch type {
        case .webhook: return String(localized: "Webhook")
        case .watch: return String(localized: "When something changes")
        case .event: return String(localized: "When something happens in an app")
        default: return String(localized: "Schedule")
        }
    }
}
