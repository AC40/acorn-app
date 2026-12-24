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
            case .interval: return "Every N hours"
            case .daily: return "Daily"
            case .weekly: return "Weekdays"
            case .custom: return "Custom cron"
            case .once: return "Once"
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

/// Human descriptions of schedules ("Every day at 08:00").
public enum ScheduleText {
    public static func describe(_ schedule: Schedule, locale: Locale = .current) -> String {
        switch schedule.type {
        case .interval:
            let s = schedule.everySeconds ?? 0
            if s <= 0 { return "Never" }
            if s % 86400 == 0 { return s == 86400 ? "Every day" : "Every \(s / 86400) days" }
            if s % 3600 == 0 { return s == 3600 ? "Every hour" : "Every \(s / 3600) hours" }
            if s % 60 == 0 { return s == 60 ? "Every minute" : "Every \(s / 60) minutes" }
            return "Every \(s) seconds"
        case .once:
            guard let at = schedule.at else { return "Once" }
            return once(at)
        case .cron:
            let expr = schedule.cron ?? ""
            guard let c = CronExpression(expr) else { return expr.isEmpty ? "No schedule" : "Custom (\(expr))" }
            if let h = c.everyNHours { return h == 1 ? "Every hour" : "Every \(h) hours" }
            if let m = c.everyNMinutes { return m == 1 ? "Every minute" : "Every \(m) minutes" }
            if let (h, m) = c.fixedTime {
                let time = timeString(hour: h, minute: m, locale: locale)
                if c.isEveryDay { return "Every day at \(time)" }
                if let days = c.weekdays {
                    if days == [1, 2, 3, 4, 5] { return "Weekdays at \(time)" }
                    if days == [6, 7] { return "Weekends at \(time)" }
                    return dayList(days, locale: locale) + " at \(time)"
                }
            }
            if c.hour == "*", c.minute.allSatisfy(\.isNumber), c.isEveryDay { return "Every hour at :\(c.minute.count == 1 ? "0" + c.minute : c.minute)" }
            return "Custom (\(expr))"
        }
    }

    /// A single run, in the reader's own time zone: "Today at 09:15".
    public static func once(_ at: Date, now: Date = Date(), calendar: Calendar = .current) -> String {
        let time = at.formatted(date: .omitted, time: .shortened)
        if calendar.isDate(at, inSameDayAs: now) { return "Today at \(time)" }
        if let tomorrow = calendar.date(byAdding: .day, value: 1, to: now), calendar.isDate(at, inSameDayAs: tomorrow) { return "Tomorrow at \(time)" }
        return "Once, " + at.formatted(date: .abbreviated, time: .shortened)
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

    static func dayList(_ days: Set<Int>, locale: Locale) -> String {
        var cal = Calendar(identifier: .gregorian)
        cal.locale = locale
        let names = cal.weekdaySymbols // Sunday first
        let sorted = days.sorted()
        let words = sorted.map { names[$0 % 7] + "s" }
        if words.count == 1 { return words[0] }
        return words.dropLast().joined(separator: ", ") + " and " + words.last!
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
        if triggers.isEmpty, let schedule, schedule.type == .once || humanSchedule.isEmpty { return ScheduleText.describe(schedule) }
        if !triggers.isEmpty { 
            // Two watches have the same words; once is enough.
            var words: [String] = []
            for t in triggers.map(\.text) where !words.contains(t) { words.append(t) }
            return words.joined(separator: " · ")
        }
        return humanSchedule
    }
}

extension RoutineTrigger {
    /// The trigger in words. A one-time schedule is worked out here, in this
    /// device's time zone; the server's text for it is in UTC.
    public var text: String {
        if type == .schedule, let schedule, schedule.type == .once || humanText.isEmpty { return ScheduleText.describe(schedule) }
        if !humanText.isEmpty { return humanText }
        switch type {
        case .webhook: return "Webhook"
        case .watch: return "When something changes"
        case .event: return "When something happens in an app"
        default: return "Schedule"
        }
    }
}
