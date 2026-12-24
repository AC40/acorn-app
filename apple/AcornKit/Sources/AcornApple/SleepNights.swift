import Foundation

enum SleepNights {
    /// Hours asleep for each day a sleep ends on. Overlapping times count once.
    static func hours(_ spans: [(Date, Date)], from: Date, to: Date, zone: TimeZone) -> [String: Double] {
        var merged: [(start: Date, end: Date)] = []
        for (a, b) in spans.sorted(by: { $0.0 < $1.0 }) where b > a {
            if let last = merged.last, a <= last.end { merged[merged.count - 1].end = max(last.end, b) } else { merged.append((a, b)) }
        }
        // Pieces of one night are less than two hours apart; the night belongs
        // to the day its last piece ends on, also when some pieces end before midnight.
        var nights: [(end: Date, seconds: Double)] = []
        for (i, m) in merged.enumerated() {
            let seconds = m.end.timeIntervalSince(m.start)
            if i > 0, m.start.timeIntervalSince(merged[i - 1].end) < 7200 { nights[nights.count - 1] = (m.end, nights[nights.count - 1].seconds + seconds) } else { nights.append((m.end, seconds)) }
        }
        var out: [String: Double] = [:]
        for n in nights where n.end > from && n.end <= to { out[Day(n.end, in: zone).description, default: 0] += n.seconds / 3600 }
        return out
    }
}
