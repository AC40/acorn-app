import Foundation

public struct RuleEndChoice: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var title: String
    public init(id: String, title: String) {
        self.id = id
        self.title = title
    }

    public static let always = "always"
    public static let hour = "hour"
    public static let today = "today"
    public static let task = "task"
}

public struct RuleEnds: Codable, Hashable, Sendable {
    public var at: Date?
    public var taskId: String?
    public var turnId: String?
    public init(at: Date? = nil, taskId: String? = nil, turnId: String? = nil) {
        self.at = at
        self.taskId = taskId
        self.turnId = turnId
    }
}

extension ApprovalRule {
    public func hasEnded(now: Date = .now) -> Bool { endedAt != nil || (ends?.at).map { $0 <= now } == true }

    public func endText(now: Date = .now, locale: Locale = .current, timeZone: TimeZone = .current) -> String? {
        if hasEnded(now: now) { return String(localized: "Expired") }
        guard let ends else { return nil }
        if ends.taskId != nil { return String(localized: "Until task finishes") }
        guard let at = ends.at else { return String(localized: "Until reply finishes") }
        var calendar = Calendar.current
        calendar.timeZone = timeZone
        var style = Date.FormatStyle(date: .omitted, time: .shortened, locale: locale, timeZone: timeZone)
        if !calendar.isDate(at.addingTimeInterval(-1), inSameDayAs: now) { style = style.weekday(.abbreviated) }
        return String(localized: "Ends \(at.formatted(style))")
    }
}

extension Array where Element == ApprovalRule {
    public func endedLast(now: Date = .now) -> [ApprovalRule] {
        filter { !$0.hasEnded(now: now) } + filter { $0.hasEnded(now: now) }
    }
}
