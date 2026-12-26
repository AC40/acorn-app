import Foundation

/// An `acorn` block of a Markdown page: a view of a table, or buttons.
public enum PageBlock: Hashable, Sendable {
    case view(DataViewSpec)
    case buttons([ButtonSpec])
    case invalid(String)

    public struct ButtonSpec: Hashable, Sendable {
        public var label: String
        public var kind: String
        public var target: String
    }

    public static let language = "acorn"

    public static func parse(_ code: String) -> PageBlock {
        var lines: [(key: String, value: String)] = []
        for raw in code.components(separatedBy: .newlines) {
            guard let colon = raw.firstIndex(of: ":") else { continue }
            lines.append((raw[..<colon].trimmingCharacters(in: .whitespaces).lowercased(), raw[raw.index(after: colon)...].trimmingCharacters(in: .whitespaces)))
        }
        if lines.contains(where: { $0.key == "button" }) {
            var out: [ButtonSpec] = []
            for l in lines {
                if l.key == "button" {
                    let label = l.value.split(whereSeparator: \.isWhitespace).joined(separator: " ")
                    out.append(ButtonSpec(label: label, kind: "", target: ""))
                } else if l.key != "style", let i = out.indices.last, out[i].kind.isEmpty {
                    out[i].kind = l.key
                    out[i].target = l.value
                }
            }
            return .buttons(out)
        }
        func get(_ key: String) -> String? { lines.first { $0.key == key && !$0.value.isEmpty }?.value }
        guard let kind = get("view").flatMap({ DataViewKind(rawValue: $0.lowercased()) }) else {
            return .invalid(String(localized: "This part of the page needs a newer version of Acorn, or its bot wrote it wrong."))
        }
        var v = DataViewSpec(kind: kind)
        v.data = get("data")
        v.title = get("title")
        v.columns = (get("columns") ?? "").components(separatedBy: ",").map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
        v.filters = lines.filter { $0.key == "filter" && !$0.value.isEmpty }.map(\.value)
        v.sort = get("sort") ?? ""
        v.group = get("group")
        v.date = get("date")
        v.x = get("x")
        v.y = get("y")
        v.chart = get("chart").flatMap { DataChartKind(rawValue: $0.lowercased()) } ?? .bar
        v.limit = get("limit").flatMap(Int.init).flatMap { $0 > 0 ? $0 : nil }
        return .view(v)
    }
}

public enum DataViewKind: String, CaseIterable, Hashable, Sendable { case table, board, list, calendar, chart }
public enum DataChartKind: String, CaseIterable, Hashable, Sendable { case bar, line, pie }

/// What a view block says, with column names as they are written.
public struct DataViewSpec: Hashable, Sendable {
    public var kind: DataViewKind
    /// The table's name; nil: the page's only one.
    public var data: String?
    public var title: String?
    public var columns: [String] = []
    public var filters: [String] = []
    public var sort = ""
    public var group: String?
    public var date: String?
    public var x: String?
    public var y: String?
    public var chart = DataChartKind.bar
    public var limit: Int?

    public init(kind: DataViewKind, data: String? = nil) {
        self.kind = kind
        self.data = data
    }
}

/// A view block, resolved against the columns the table has now.
public struct DataViewPlan: Hashable, Sendable {
    public var columns: [PageColumn]
    public var filters: [DataFilter] = []
    public var sort: [DataSort] = []
    public var group: PageColumn?
    public var date: PageColumn?
    public var x: PageColumn?
    /// nil: count the rows.
    public var y: PageColumn?
    /// Parts of the block that do not work any more. The view shows without them.
    public var problems: [String] = []
    /// Why the view cannot be drawn at all.
    public var blocked: String?

    public init(_ spec: DataViewSpec, _ table: PageCollection, today: Date = .now) {
        let all = table.columns, live = table.liveColumns
        var problems: [String] = []
        func find(_ ref: String?, _ types: Set<PageColumnType>? = nil) -> PageColumn? {
            guard let ref else { return nil }
            guard let c = DataQuery.column(all, ref) else { problems.append(DataQuery.missing(all, ref).message); return nil }
            if let types, !types.contains(c.type) { problems.append(String(localized: "The column “\(c.name)” does not fit here.")); return nil }
            return c
        }
        let named = spec.columns.compactMap { find($0) }
        columns = named.isEmpty ? live : named
        for line in spec.filters {
            do { filters.append(try DataQuery.filter(all, line, today: today)) } catch { problems.append(error.message) }
        }
        do { sort = try DataQuery.sort(all, spec.sort) } catch { problems.append(error.message) }
        switch spec.kind {
        case .board:
            group = find(spec.group, [.choice, .person, .checkbox]) ?? live.first { $0.type == .choice }
            if group == nil { blocked = String(localized: "This board needs a column with choices.") }
        case .calendar:
            date = find(spec.date, [.date]) ?? live.first { $0.type == .date }
            if date == nil { blocked = String(localized: "This calendar needs a column with dates.") }
        case .chart:
            x = find(spec.x) ?? (spec.x == nil ? live.first : nil)
            if let ref = spec.y, ref.lowercased() != "count" { y = find(ref, [.number]) }
            if x == nil { blocked = String(localized: "This chart needs a column to group by.") }
        case .table, .list:
            group = find(spec.group)
        }
        self.problems = problems
    }
}
