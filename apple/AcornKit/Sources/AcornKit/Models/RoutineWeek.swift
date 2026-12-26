import Foundation

/// When routines ran and will run in seven days of the user
/// (`GET /api/routines/week`).
public struct RoutineWeek: Codable, Hashable, Sendable {
    /// One run: it was when `run` is set, else it will be.
    public struct Entry: Codable, Hashable, Sendable {
        public var routineId: String
        public var at: Date
        public var run: RoutineRun?
    }

    /// Many runs of a routine on one day.
    public struct Band: Codable, Hashable, Sendable {
        public var routineId: String
        public var first: Date
        public var last: Date
        public var count: Int
        @Lenient public var everySeconds: Int
        @Lenient public var past: Bool
        @Lenient public var failed: Int
    }

    public var from: Date
    public var to: Date
    @Lenient public var timezone: String
    @Lenient public var runs: [Entry]
    @Lenient public var bands: [Band]

    public var zone: TimeZone { TimeZone(identifier: timezone) ?? .current }

    /// The calendar of the user's zone, for days and times.
    public var calendar: Calendar {
        var c = Calendar.current
        c.timeZone = zone
        return c
    }
}

extension APIClient {
    /// `start`: the first day, "2026-12-24"; nil = today.
    public func routineWeek(bot: String? = nil, start: String? = nil) async throws -> RoutineWeek {
        var q: [URLQueryItem] = []
        if let bot { q.append(.init(name: "botId", value: bot)) }
        if let start { q.append(.init(name: "start", value: start)) }
        return try await request(.get, "/api/routines/week", query: q)
    }
}
