import Foundation

/// How cells read, and how typed text becomes a cell. The rules are those of
/// the server (internal/pages/cells.go), which checks every value again.
public enum DataCells {
    /// Lower case, single spaces: how names are compared.
    static func fold(_ s: String) -> String { s.split(whereSeparator: \.isWhitespace).joined(separator: " ").lowercased() }

    /// A number as the server writes it, without grouping: 1250.5
    static func plain(_ n: Double) -> String {
        n.rounded() == n && abs(n) < 1e15 ? String(Int64(n)) : "\(n)"
    }

    /// The value as filters and exports read it.
    public static func text(_ column: PageColumn, _ value: JSONValue?) -> String {
        guard let value, !value.isNull else { return "" }
        switch (column.type, value) {
        case (.choice, .string(let id)): return column.option(id)?.name ?? id
        case (.checkbox, _): return value == true ? "yes" : ""
        case (_, .number(let n)): return plain(n)
        case (_, .string(let s)): return s
        case (_, .bool(let b)): return b ? "true" : "false"
        default: return value.compactJSON
        }
    }

    /// The value as people read it: "€1,250.50", "22 Dec 2026, 15:30", "acme.com".
    public static func display(_ column: PageColumn, _ value: JSONValue?, now: Date = .now) -> String {
        guard let value, !value.isNull else { return "" }
        switch (column.type, value) {
        case (.number, .number(let n)): return number(n, unit: column.unit)
        case (.date, .string(let s)): return date(s, now: now)
        case (.link, .string(let s)): return linkLabel(s)
        case (.checkbox, _): return value == true ? String(localized: "Yes") : String(localized: "No")
        default: return text(column, value)
        }
    }

    public static func number(_ n: Double, unit: String?) -> String {
        let s = n.formatted(.number.precision(.fractionLength(0...4)))
        guard let unit, !unit.isEmpty else { return s }
        // Money as the user's region writes it: €1,450 or 1.450 €.
        if let code = ["$": "USD", "£": "GBP", "€": "EUR", "¥": "JPY", "EUR": "EUR", "USD": "USD"][unit] {
            return n.formatted(.currency(code: code).presentation(.narrow).precision(.fractionLength(n.rounded() == n ? 0 : 2)))
        }
        return unit == "%" ? s + "%" : s + " " + unit
    }

    static func linkLabel(_ s: String) -> String {
        var t = s
        for prefix in ["mailto:", "https://", "http://", "www."] where t.lowercased().hasPrefix(prefix) { t.removeFirst(prefix.count) }
        if t.hasSuffix("/") { t.removeLast() }
        return t
    }

    // MARK: Dates: "2026-12-22" or "2026-12-22T15:30", on the user's clock

    /// A calendar for day arithmetic. Days are the user's; no zone is stored.
    public static var calendar: Calendar {
        var c = Calendar(identifier: .gregorian)
        c.timeZone = .current
        c.firstWeekday = Calendar.current.firstWeekday
        c.locale = .current
        return c
    }

    public static func parseDate(_ s: String) -> (date: Date, hasTime: Bool)? {
        let parts = s.split(separator: "T", maxSplits: 1)
        guard let day = parts.first else { return nil }
        let d = day.split(separator: "-", omittingEmptySubsequences: false)
        guard d.count == 3, d[0].count == 4, d[1].count == 2, d[2].count == 2, let y = Int(d[0]), let m = Int(d[1]), let n = Int(d[2]) else { return nil }
        var c = DateComponents(year: y, month: m, day: n)
        if parts.count == 2 {
            let t = parts[1].split(separator: ":", omittingEmptySubsequences: false)
            guard t.count == 2, let h = Int(t[0]), let min = Int(t[1]), (0..<24).contains(h), (0..<60).contains(min) else { return nil }
            c.hour = h
            c.minute = min
        }
        guard c.isValidDate(in: calendar) || parts.count == 2, let date = calendar.date(from: c) else { return nil }
        return (date, parts.count == 2)
    }

    /// A date as cells store it, so that the two compare: "2026-12-22 9:30"
    /// is "2026-12-22T09:30". nil when it is none.
    static func storedDate(_ typed: String) -> String? {
        let s = typed.trimmingCharacters(in: .whitespacesAndNewlines)
        // With a zone, it is a moment; cells have the user's clock.
        if let moment = RFC3339.parse(s) { return dayTime(moment) }
        guard let m = s.wholeMatch(of: /(\d{4}-\d{2}-\d{2})(?:[T ](\d{1,2}:\d{2})(?::[0-5]\d)?)?/) else { return nil }
        var stored = String(m.1)
        if let time = m.2 { stored += (time.count == 4 ? "T0" : "T") + time }
        guard let (date, _) = parseDate(stored), day(date) == m.1 else { return nil }
        return stored
    }

    public static func day(_ date: Date) -> String {
        let c = calendar.dateComponents([.year, .month, .day], from: date)
        return String(format: "%04d-%02d-%02d", c.year ?? 0, c.month ?? 0, c.day ?? 0)
    }

    public static func dayTime(_ date: Date) -> String {
        let c = calendar.dateComponents([.hour, .minute], from: date)
        return day(date) + String(format: "T%02d:%02d", c.hour ?? 0, c.minute ?? 0)
    }

    static func date(_ s: String, now: Date) -> String {
        guard let (d, hasTime) = parseDate(s) else { return s }
        let sameYear = calendar.component(.year, from: d) == calendar.component(.year, from: now)
        let style = Date.FormatStyle.dateTime.day().month(.abbreviated)
        let day = d.formatted(sameYear ? style : style.year())
        return hasTime ? day + ", " + d.formatted(date: .omitted, time: .shortened) : day
    }

    // MARK: Typed text

    public struct Invalid: Error, Equatable { public var message: String }

    /// The text to start editing a value with.
    public static func editText(_ column: PageColumn, _ value: JSONValue?, locale: Locale = .current) -> String {
        guard let value, !value.isNull else { return "" }
        if column.type == .number, let n = value.doubleValue {
            return n.formatted(.number.grouping(.never).precision(.fractionLength(0...10)).locale(locale))
        }
        if column.type == .link, let s = value.stringValue, s.hasPrefix("mailto:") { return String(s.dropFirst(7)) }
        return text(column, value)
    }

    /// Typed text as a cell; nil empties it.
    public static func parse(_ column: PageColumn, _ typed: String, locale: Locale = .current) throws(Invalid) -> JSONValue? {
        let t = typed.trimmingCharacters(in: .whitespacesAndNewlines)
        if t.isEmpty { return nil }
        guard t.count <= 10_000 else { throw Invalid(message: String(localized: "This is too long for a cell.")) }
        switch column.type {
        case .text: return .string(typed)
        case .person: return .string(t.split(whereSeparator: \.isWhitespace).joined(separator: " "))
        case .number:
            guard let n = parseNumber(t, unit: column.unit, locale: locale) else { throw Invalid(message: String(localized: "Enter a number.")) }
            return .number(n)
        case .checkbox:
            switch t.lowercased() {
            case String(localized: "Yes").lowercased(): return true
            case String(localized: "No").lowercased(): return nil
            case "yes", "true", "x", "1", "done": return true
            case "no", "false", "0": return nil
            default: throw Invalid(message: String(localized: "Enter yes or no."))
            }
        case .date:
            guard let d = storedDate(t) else { throw Invalid(message: String(localized: "Enter a date like \(day(.now)).")) }
            return .string(d)
        case .choice:
            guard let o = column.options.first(where: { $0.id == t }) ?? column.liveOptions.first(where: { fold($0.name) == fold(t) }) else {
                throw Invalid(message: String(localized: "Choose one of the choices."))
            }
            return .string(o.id)
        case .link:
            guard let l = cleanLink(t) else { throw Invalid(message: String(localized: "Enter a web address or an email address.")) }
            return .string(l)
        }
    }

    static func parseNumber(_ typed: String, unit: String?, locale: Locale) -> Double? {
        var t = typed.replacingOccurrences(of: "\u{2212}", with: "-")
        if let unit, !unit.isEmpty { t = t.replacingOccurrences(of: unit, with: "") }
        t = t.filter { !$0.isWhitespace && !"€$£¥%'’".contains($0) }
        guard !t.isEmpty, t.allSatisfy({ $0.isNumber || ".,+-eE".contains($0) }) else { return nil }
        let dec = locale.decimalSeparator ?? ".", other = dec == "," ? "." : ","
        // "1.250,50": the other mark only groups, when it stands before groups of three.
        let parts = t.components(separatedBy: dec)
        if parts.count <= 2 {
            let groups = parts[0].components(separatedBy: other)
            let grouped = groups.count > 1 && (parts.count == 1 || !parts[1].contains(other)) && groups.dropFirst().allSatisfy { $0.count == 3 }
            if groups.count == 1 && (parts.count == 1 || !parts[1].contains(other)) || grouped {
                let s = groups.joined() + (parts.count == 2 ? "." + parts[1] : "")
                if let n = Double(s), n.isFinite { return n }
            }
        }
        guard let n = Double(t), n.isFinite else { return nil }
        return n
    }

    /// Only http, https and mailto addresses are links.
    public static func cleanLink(_ s: String) -> String? {
        if s.range(of: #"^[^\s@:/]+@[^\s@:/]+\.[^\s@:/]+$"#, options: .regularExpression) != nil { return "mailto:" + s }
        var t = s
        if t.range(of: #"^[a-zA-Z0-9-]+(\.[a-zA-Z0-9-]+)+(:\d+)?([/?#]\S*)?$"#, options: .regularExpression) != nil { t = "https://" + t }
        guard t.rangeOfCharacter(from: CharacterSet(charactersIn: " \n\t<>\"")) == nil, let u = URL(string: t) else { return nil }
        switch u.scheme?.lowercased() {
        case "http", "https": return u.host?.isEmpty == false ? t : nil
        case "mailto": return t.count > 7 ? t : nil
        default: return nil
        }
    }

    /// The web or mail address of a link cell, safe to open.
    public static func url(_ value: JSONValue?) -> URL? {
        guard let s = value?.stringValue, let clean = cleanLink(s) else { return nil }
        return URL(string: clean)
    }

    /// Names a row: its first text cell, else its first cell with a value.
    public static func title(_ row: PageDataRow, _ columns: [PageColumn]) -> String {
        for textOnly in [true, false] {
            for c in columns where !c.deleted && (!textOnly || c.type == .text || c.type == .person) {
                let t = display(c, row.cells[c.id]).split(whereSeparator: \.isWhitespace).joined(separator: " ")
                if !t.isEmpty { return t }
            }
        }
        return String(localized: "Empty row")
    }

    /// The column whose cell names a row.
    public static func titleColumn(_ columns: [PageColumn]) -> PageColumn? {
        let live = columns.filter { !$0.deleted }
        return live.first { $0.type == .text } ?? live.first { $0.type == .person } ?? live.first
    }
}
