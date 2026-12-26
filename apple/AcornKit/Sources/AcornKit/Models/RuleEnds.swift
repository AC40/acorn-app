import Foundation

// Rules that end ("Rules that end" in docs/PROTOCOL.md). The server decides
// when a rule has ended; the app only says it. An older server sends no
// choices, and then the app does not offer an end.

/// How long a rule may count: one of the choices of the server.
public struct RuleEndChoice: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var title: String
    public init(id: String, title: String) {
        self.id = id
        self.title = title
    }

    /// The rule counts until it is deleted.
    public static let always = "always"
    public static let hour = "hour"
    /// Until midnight where the user is.
    public static let today = "today"
    /// Until the background task, or the answer in a chat, is done.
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
    /// The time of an open list may pass, so the clock counts, too.
    public func hasEnded(now: Date = .now) -> Bool { endedAt != nil || (ends?.at).map { $0 <= now } == true }

    /// "Ends at 14:05", "Until its task ends", "Ended"; nil for a rule without an end.
    public func endText(now: Date = .now, locale: Locale = .current, timeZone: TimeZone = .current) -> String? {
        if hasEnded(now: now) { return String(localized: "Ended") }
        guard let ends else { return nil }
        if ends.taskId != nil { return String(localized: "Until its task ends") }
        guard let at = ends.at else { return String(localized: "Until its answer is done") }
        var calendar = Calendar.current
        calendar.timeZone = timeZone
        var style = Date.FormatStyle(date: .omitted, time: .shortened, locale: locale, timeZone: timeZone)
        // Midnight belongs to the day before it: "at 00:00" alone is enough for today.
        if !calendar.isDate(at.addingTimeInterval(-1), inSameDayAs: now) { style = style.weekday(.abbreviated) }
        return String(localized: "Ends \(at.formatted(style))")
    }
}

extension Array where Element == ApprovalRule {
    /// The ones that count first; what has ended is at the end.
    public func endedLast(now: Date = .now) -> [ApprovalRule] {
        filter { !$0.hasEnded(now: now) } + filter { $0.hasEnded(now: now) }
    }
}
