import Foundation

// The filter and sort lines of page blocks. The server reads the same lines
// (internal/pages/query.go): change both together.

extension PageCollection {
    /// The column with this name, id or earlier name.
    public func column(_ ref: String?) -> PageColumn? { DataQuery.column(columns, ref ?? "") }
}

public struct DataProblem: Error, Equatable, Sendable {
    public var message: String
    public init(_ message: String) { self.message = message }
}

public enum DataOperator: String, CaseIterable, Hashable, Sendable {
    case `is`, isNot = "is not", contains, notContains = "does not contain"
    case less = "<", atMost = "<=", more = ">", atLeast = ">="
    case empty = "is empty", notEmpty = "is not empty", checked = "is checked", notChecked = "is not checked"

    public var needsValue: Bool { ![.empty, .notEmpty, .checked, .notChecked].contains(self) }
    var compares: Bool { [.less, .atMost, .more, .atLeast].contains(self) }

    /// In words, for a column of this type.
    public func label(_ type: PageColumnType) -> String {
        switch self {
        case .less: type == .date ? String(localized: "before") : String(localized: "less than")
        case .atMost: type == .date ? String(localized: "on or before") : String(localized: "at most")
        case .more: type == .date ? String(localized: "after") : String(localized: "more than")
        case .atLeast: type == .date ? String(localized: "on or after") : String(localized: "at least")
        case .is: String(localized: "is")
        case .isNot: String(localized: "is not")
        case .contains: String(localized: "contains")
        case .notContains: String(localized: "does not contain")
        case .empty: String(localized: "is empty")
        case .notEmpty: String(localized: "is not empty")
        case .checked: String(localized: "is checked")
        case .notChecked: String(localized: "is not checked")
        }
    }

    public static func choices(for type: PageColumnType) -> [DataOperator] {
        switch type {
        case .text, .link: [.contains, .notContains, .is, .isNot, .empty, .notEmpty]
        case .person, .choice: [.is, .isNot, .empty, .notEmpty]
        case .number: [.is, .more, .atLeast, .less, .atMost, .empty, .notEmpty]
        case .date: [.is, .less, .atMost, .more, .atLeast, .empty, .notEmpty]
        case .checkbox: [.checked, .notChecked]
        }
    }
}

public struct DataFilter: Hashable, Sendable {
    public var column: PageColumn
    public var op: DataOperator
    /// `is` and `is not` take several; one is enough to match.
    public var values: [String]

    public init(column: PageColumn, op: DataOperator, values: [String] = []) {
        self.column = column
        self.op = op
        self.values = values
    }

    /// "Stage is Won or Lost", "Due before 24 Dec".
    public var label: String {
        guard op.needsValue else { return "\(column.name) \(op.label(column.type))" }
        let v = values.map { v in
            column.type == .date ? DataCells.date(v, now: .now)
                : column.type == .number ? Double(v).map { DataCells.number($0, unit: column.unit) } ?? v : v
        }
        return "\(column.name) \(op.label(column.type)) \(v.count > 1 ? v.anyOf : v.joined())"
    }

    public func matches(_ row: PageDataRow) -> Bool {
        let value = row.cells[column.id]?.orNil
        let text = DataCells.text(column, value)
        func one(_ want: String) -> Bool {
            switch column.type {
            case .number: return value?.doubleValue != nil && value?.doubleValue == Double(want)
            case .date: return !text.isEmpty && text.hasPrefix(want) // a day matches every time on it
            case .checkbox:
                let on = ["true", "yes", "x", "1", "done"].contains(want.lowercased())
                guard on || ["false", "no", "0"].contains(want.lowercased()) else { return false }
                return (value == true) == on
            default: return DataCells.fold(text) == DataCells.fold(want)
            }
        }
        switch op {
        case .empty: return value == nil
        case .notEmpty: return value != nil
        case .checked: return value == true
        case .notChecked: return value != true
        case .is: return values.contains(where: one)
        case .isNot: return !values.contains(where: one)
        case .contains: return text.lowercased().contains((values.first ?? "").lowercased())
        case .notContains: return !text.lowercased().contains((values.first ?? "").lowercased())
        case .less, .atMost, .more, .atLeast:
            guard let value, let want = values.first else { return false }
            let below: Bool, same: Bool
            if column.type == .number {
                guard let n = value.doubleValue, let w = Double(want) else { return false }
                (below, same) = (n < w, n == w)
            } else {
                // Against a day, only the day of a date with a time counts.
                let t = want.count == 10 ? String(text.prefix(10)) : text
                (below, same) = (t < want, t == want)
            }
            switch op {
            case .less: return below
            case .atMost: return below || same
            case .more: return !below && !same
            default: return !below
            }
        }
    }
}

public struct DataSort: Hashable, Sendable {
    public var column: PageColumn
    public var descending: Bool
    public init(column: PageColumn, descending: Bool = false) {
        self.column = column
        self.descending = descending
    }
}

public enum DataQuery {
    static func column(_ columns: [PageColumn], _ ref: String) -> PageColumn? {
        let want = DataCells.fold(ref)
        guard !want.isEmpty else { return nil }
        let live = columns.filter { !$0.deleted }
        return live.first { DataCells.fold($0.name) == want || $0.id == ref } ?? live.first { $0.was.contains { DataCells.fold($0) == want } }
    }

    /// What is wrong with a column name in a block, for the user.
    static func missing(_ columns: [PageColumn], _ ref: String) -> DataProblem {
        let want = DataCells.fold(ref)
        if let gone = columns.first(where: { $0.deleted && (DataCells.fold($0.name) == want || $0.id == ref) }) {
            return DataProblem(String(localized: "The column “\(gone.name)” was deleted."))
        }
        return DataProblem(String(localized: "There is no column “\(ref)”."))
    }

    // Longer words come first, so "is not" is not read as "is".
    private static let words: [(String, DataOperator)] = [
        ("does not contain", .notContains), ("is not checked", .notChecked), ("is not empty", .notEmpty), ("on or before", .atMost),  // stays English
        ("on or after", .atLeast), ("is checked", .checked), ("is empty", .empty), ("contains", .contains), ("is not", .isNot),  // stays English
        ("before", .less), ("after", .more), (">=", .atLeast), ("<=", .atMost), ("!=", .isNot), (">", .more), ("<", .less), ("=", .is), ("is", .is),
    ]

    public static func filter(_ columns: [PageColumn], _ line: String, today: Date = .now) throws(DataProblem) -> DataFilter {
        let line = line.trimmingCharacters(in: .whitespaces), lower = line.lowercased()
        var names: [String] = []
        for c in columns { names += [c.name.lowercased()] + c.was.map { $0.lowercased() } }
        for name in Set(names).sorted(by: { ($1.count, $0) < ($0.count, $1) }) where lower.hasPrefix(name) {
            let rest = lower.dropFirst(name.count)
            let spaced = rest.first == " "
            let trimmed = rest.drop { $0 == " " }
            for (word, op) in words where trimmed.hasPrefix(word) {
                let after = trimmed.dropFirst(word.count)
                let symbol = "><=!".contains(word.first!)
                if !symbol, !spaced || !(after.isEmpty || after.first == " ") { continue }
                guard let column = column(columns, name) else { throw missing(columns, name) }
                let value = String(line.suffix(after.count)).trimmingCharacters(in: .whitespaces)
                return try filter(column, op, value, line, today)
            }
        }
        throw DataProblem(String(localized: "The filter “\(line)” is not understood."))
    }

    private static func filter(_ c: PageColumn, _ op: DataOperator, _ value: String, _ line: String, _ today: Date) throws(DataProblem) -> DataFilter {
        let bad = DataProblem(String(localized: "The filter “\(line)” is not understood."))
        guard op.needsValue else {
            if !value.isEmpty { throw bad }
            return DataFilter(column: c, op: op)
        }
        if value.isEmpty { throw bad }
        var values: [String] = []
        for part in op == .is || op == .isNot ? value.components(separatedBy: "|") : [value] {
            var p = part.trimmingCharacters(in: .whitespaces).trimmingCharacters(in: CharacterSet(charactersIn: "\""))
            if c.type == .date {
                guard let day = relativeDay(p, today) ?? DataCells.storedDate(p) else { throw bad }
                p = day
            }
            if op.compares, c.type != .date, c.type != .number || Double(p) == nil { throw bad }
            values.append(p)
        }
        return DataFilter(column: c, op: op, values: values)
    }

    /// today, today+7, today - 30
    static func relativeDay(_ s: String, _ today: Date) -> String? {
        let t = s.lowercased().filter { $0 != " " }
        guard t.hasPrefix("today") else { return nil }
        let rest = t.dropFirst(5)
        var days = 0
        if !rest.isEmpty {
            guard let sign = rest.first, sign == "+" || sign == "-", rest.count <= 5, rest.dropFirst().allSatisfy(\.isNumber), let n = Int(rest.dropFirst()) else { return nil }
            days = sign == "-" ? -n : n
        }
        return DataCells.calendar.date(byAdding: .day, value: days, to: today).map(DataCells.day)
    }

    /// "Value desc, Name"
    public static func sort(_ columns: [PageColumn], _ line: String) throws(DataProblem) -> [DataSort] {
        var out: [DataSort] = []
        for part in line.components(separatedBy: ",") {
            var name = part.trimmingCharacters(in: .whitespaces), descending = false
            if name.isEmpty { continue }
            if let space = name.lastIndex(of: " ") {
                switch name[name.index(after: space)...].lowercased() {
                case "desc", "descending": (name, descending) = (String(name[..<space]), true)
                case "asc", "ascending": name = String(name[..<space])
                default: break
                }
            }
            guard let c = column(columns, name) else { throw missing(columns, name) }
            out.append(DataSort(column: c, descending: descending))
        }
        return out
    }

    /// The rows that match all filters and the search text, sorted. Rows
    /// that are the same for the sort keep their own order.
    public static func run(_ rows: [PageDataRow], columns: [PageColumn], filters: [DataFilter], search: String = "", sort: [DataSort]) -> [PageDataRow] {
        let live = columns.filter { !$0.deleted }
        let words = search.lowercased().split(whereSeparator: \.isWhitespace)
        var out = rows
        if !filters.isEmpty || !words.isEmpty {
            out = rows.filter { row in
                guard filters.allSatisfy({ $0.matches(row) }) else { return false }
                guard !words.isEmpty else { return true }
                let all = live.map { DataCells.text($0, row.cells[$0.id]).lowercased() }
                return words.allSatisfy { w in all.contains { $0.contains(w) } }
            }
        }
        guard !sort.isEmpty else { return out }
        // Read each key once: comparing 2,000 rows looks at them 20,000 times.
        let ranks = sort.map { s in Dictionary(uniqueKeysWithValues: s.column.options.enumerated().map { ($1.id, Double($0)) }) }
        let keyed = out.enumerated().map { i, row in
            (i, row, sort.enumerated().map { k, s in key(s.column, row.cells[s.column.id], ranks[k]) })
        }
        return keyed.sorted { a, b in
            for (k, s) in sort.enumerated() {
                switch (a.2[k], b.2[k]) {
                case (.none, .none): continue
                case (.none, _): return false // empty cells last, in both directions
                case (_, .none): return true
                case (.number(let x), .number(let y)) where x != y: return (x < y) != s.descending
                case (.text(let x), .text(let y)) where x != y: return (x < y) != s.descending
                default: continue
                }
            }
            return a.0 < b.0
        }.map(\.1)
    }

    private enum Key { case none, number(Double), text(String) }

    private static func key(_ c: PageColumn, _ v: JSONValue?, _ ranks: [String: Double]) -> Key {
        guard let v, !v.isNull else { return .none }
        switch c.type {
        case .number: return .number(v.doubleValue ?? 0)
        case .choice: return .number(v.stringValue.flatMap { ranks[$0] } ?? -1)
        case .checkbox: return .number(1)
        case .date: return .text(DataCells.text(c, v))
        default: return .text(DataCells.text(c, v).lowercased())
        }
    }
}
