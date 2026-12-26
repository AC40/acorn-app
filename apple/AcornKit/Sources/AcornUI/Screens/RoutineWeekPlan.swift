import Foundation

enum RoutineLayout: String, CaseIterable {
    case list, week
    static let key = "routines.layout"
    var title: String { self == .list ? String(localized: "List") : String(localized: "Week") }
}

/// A week of routines, sorted into days and, where runs meet, side by side.
struct RoutineWeekPlan: Equatable {
    struct Mark: Equatable, Identifiable {
        var entry: RoutineWeek.Entry
        /// Minutes since midnight.
        var minute: Int
        /// Its place among the runs around the same time, and how many there are.
        var lane = 0
        var lanes = 1
        var id: String { entry.run?.id ?? "\(entry.routineId)-\(entry.at.timeIntervalSince1970)" }
    }

    struct Day: Equatable, Identifiable {
        var date: Date
        var marks: [Mark]
        var bands: [RoutineWeek.Band]
        var id: Date { date }
        var isEmpty: Bool { marks.isEmpty && bands.isEmpty }
    }

    var days: [Day]
    var calendar: Calendar
    /// The hours the grid shows.
    var hours: ClosedRange<Int>
    /// The routines that run often, each with a row of its own.
    var often: [String]

    /// Two runs closer than this many minutes stand side by side: a mark is that high.
    static let height = 40

    init(_ week: RoutineWeek) {
        let c = week.calendar
        calendar = c
        days = (0..<7).compactMap { c.date(byAdding: .day, value: $0, to: week.from) }.map { day in
            let marks = week.runs.filter { c.isDate($0.at, inSameDayAs: day) }.map { e in
                let p = c.dateComponents([.hour, .minute], from: e.at)
                return Mark(entry: e, minute: (p.hour ?? 0) * 60 + (p.minute ?? 0))
            }
            return Day(date: day, marks: Self.sideBySide(marks), bands: week.bands.filter { c.isDate($0.first, inSameDayAs: day) })
        }
        let minutes = days.flatMap { $0.marks.map(\.minute) }
        hours = min(8, (minutes.min() ?? 480) / 60)...max(18, min(24, ((minutes.max() ?? 0) + Self.height + 59) / 60))
        often = week.bands.map(\.routineId).reduce(into: []) { if !$0.contains($1) { $0.append($1) } }
    }

    static func sideBySide(_ marks: [Mark]) -> [Mark] {
        var out = marks.sorted { ($0.minute, $0.entry.routineId) < ($1.minute, $1.entry.routineId) }
        var start = 0, ends: [Int] = []
        func close(_ end: Int) { for i in start..<end { out[i].lanes = ends.count } }
        for i in out.indices {
            if let last = ends.max(), out[i].minute >= last {
                close(i)
                start = i
                ends = []
            }
            let lane = ends.firstIndex { $0 <= out[i].minute } ?? ends.count
            if lane == ends.count { ends.append(0) }
            ends[lane] = out[i].minute + height
            out[i].lane = lane
        }
        close(out.count)
        return out
    }

    /// "every 5 minutes", "every hour"
    static func every(_ seconds: Int) -> String {
        let text = ScheduleText.describe(.every(seconds: seconds))
        return text.prefix(1).lowercased() + text.dropFirst()
    }

    func time(_ d: Date) -> String {
        var f = Date.FormatStyle(date: .omitted, time: .shortened)
        f.timeZone = calendar.timeZone
        return d.formatted(f)
    }

    func text(_ d: Date, _ style: Date.FormatStyle) -> String {
        var f = style
        f.timeZone = calendar.timeZone
        return d.formatted(f)
    }

    func dayName(_ d: Date, now: Date = Date()) -> String {
        if calendar.isDate(d, inSameDayAs: now) { return String(localized: "Today") }
        if let t = calendar.date(byAdding: .day, value: 1, to: now), calendar.isDate(d, inSameDayAs: t) { return String(localized: "Tomorrow") }
        return text(d, .dateTime.weekday(.wide))
    }
}
