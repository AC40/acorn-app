import Foundation

public struct RoutineWeek: Codable, Hashable, Sendable {
    public struct Entry: Codable, Hashable, Sendable {
        public var routineId: String
        public var at: Date
        public var run: RoutineRun?
    }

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

    public var calendar: Calendar {
        var c = Calendar.current
        c.timeZone = zone
        return c
    }
}

extension APIClient {
    public func routineWeek(bot: String? = nil, start: String? = nil) async throws -> RoutineWeek {
        var q: [URLQueryItem] = []
        if let bot { q.append(.init(name: "botId", value: bot)) }
        if let start { q.append(.init(name: "start", value: start)) }
        return try await request(.get, "/api/routines/week", query: q)
    }
}
