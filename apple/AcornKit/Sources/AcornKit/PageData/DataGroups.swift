import Foundation

/// Rows that share a value.
public struct DataGroup: Identifiable, Equatable, Sendable {
    public var id: String
    public var title: String
    public var option: PageColumnOption?
    /// What a row gets when it moves here.
    public var value: JSONValue
    public var rows: [PageDataRow]
    public var count: Int

    public init(id: String, title: String, option: PageColumnOption? = nil, value: JSONValue, rows: [PageDataRow], count: Int) {
        self.id = id
        self.title = title
        self.option = option
        self.value = value
        self.rows = rows
        self.count = count
    }

    /// `all`: the rows to count, when only the first ones are shown.
    public static func make(_ c: PageColumn, _ rows: [PageDataRow], all: [PageDataRow]? = nil, showsEmpty: Bool) -> [DataGroup] {
        func id(_ r: PageDataRow) -> String {
            if c.type == .checkbox { return r.cells[c.id] == true ? "yes" : "no" }
            let text = DataCells.text(c, r.cells[c.id])
            return text.isEmpty ? "" : r.cells[c.id]?.stringValue ?? text
        }
        let by = Dictionary(grouping: rows, by: id), counts = Dictionary(grouping: all ?? rows, by: id).mapValues(\.count)
        func group(_ id: String, _ title: String, _ option: PageColumnOption? = nil, _ value: JSONValue) -> DataGroup {
            DataGroup(id: id.isEmpty ? "none" : id, title: title, option: option, value: value, rows: by[id] ?? [], count: counts[id] ?? 0)
        }
        var out: [DataGroup]
        switch c.type {
        case .choice:
            out = c.options.filter { !$0.deleted || counts[$0.id] != nil }.map { group($0.id, $0.name, $0, .string($0.id)) }
        case .checkbox:
            out = [group("no", String(localized: "Not \(c.name.insideSentence)"), nil, .null), group("yes", c.name, nil, true)]
        default:
            out = counts.keys.filter { !$0.isEmpty }.sorted { $0.localizedStandardCompare($1) == .orderedAscending }.map { key in
                let v = by[key]?.first?.cells[c.id] ?? .string(key)
                return group(key, DataCells.display(c, v), nil, v)
            }
        }
        if counts[""] != nil { out.append(group("", String(localized: "No \(c.name.insideSentence)"), nil, .null)) }
        return showsEmpty ? out : out.filter { !$0.rows.isEmpty }
    }
}

/// The rows of a chart, added up by one column.
public struct DataSums: Equatable, Sendable {
    public struct Point: Identifiable, Equatable, Sendable {
        public var id: String
        public var label: String
        public var value: Double
        public var day: Date?
        public var option: PageColumnOption?
        /// Everything that is not among the largest ones.
        public var isRest = false
    }

    public let points: [Point]
    /// The dates lie so far apart that each point is a month.
    public let monthly: Bool

    /// One point for each value of `x`: the sum of `y`, or how many rows.
    public init(_ rows: [PageDataRow], x: PageColumn, y: PageColumn?) {
        let monthly = x.type == .date && Self.spansMonths(rows.compactMap { $0.cells[x.id]?.stringValue })
        var sums: [String: Double] = [:], order: [String] = []
        for r in rows {
            var key = DataCells.text(x, r.cells[x.id])
            if x.type == .date { key = String(key.prefix(monthly ? 7 : 10)); if key.isEmpty { continue } }
            if x.type == .checkbox { key = key.isEmpty ? String(localized: "No") : String(localized: "Yes") }
            if let y, r.cells[y.id] == nil { continue }
            if sums[key] == nil { order.append(key) }
            sums[key, default: 0] += y.map { r.cells[$0.id]?.doubleValue ?? 0 } ?? 1
        }
        switch x.type {
        case .choice:
            let rank = Dictionary(x.options.enumerated().map { ($1.name, $0) }, uniquingKeysWith: { a, _ in a })
            order.sort { rank[$0] ?? .max < rank[$1] ?? .max }
        case .date: order.sort()
        case .number: order.sort { Double($0) ?? .infinity < Double($1) ?? .infinity }
        default: break // as the rows are sorted
        }
        let points = order.map { key -> Point in
            let day = x.type == .date ? DataCells.parseDate(monthly ? key + "-01" : key)?.date : nil
            let label = day.map { $0.formatted(monthly ? .dateTime.month(.abbreviated).year() : .dateTime.day().month(.abbreviated)) }
                ?? (key.isEmpty ? String(localized: "Empty") : x.type == .number ? DataCells.number(Double(key) ?? 0, unit: x.unit) : key)
            return Point(id: key, label: label, value: sums[key] ?? 0, day: day, option: x.type == .choice ? x.options.first { $0.name == key } : nil)
        }
        self.monthly = monthly
        // Bars nobody can read say less than the largest ones.
        guard x.type != .date, points.count > 24 else { self.points = points; return }
        let top = Set(points.sorted { $0.value > $1.value }.prefix(23).map(\.id))
        let rest = points.filter { !top.contains($0.id) }
        self.points = points.filter { top.contains($0.id) } + [Point(id: "…", label: String(localized: "Others"), value: rest.reduce(0) { $0 + $1.value }, isRest: true)]
    }

    private static func spansMonths(_ dates: [String]) -> Bool {
        guard let a = dates.min().flatMap(DataCells.parseDate)?.date, let b = dates.max().flatMap(DataCells.parseDate)?.date else { return false }
        return b.timeIntervalSince(a) > 75 * 86400
    }
}
