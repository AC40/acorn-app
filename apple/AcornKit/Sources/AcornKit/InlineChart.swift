import Foundation

/// A small chart a bot writes into its answer as a ```chart block:
///
///     type: bar
///     title: Rainy days
///     unit: days
///     Month, Lisbon, Porto
///     Jan, 11, 14
///
/// Rows may also be cut by tabs, semicolons or as a Markdown table.
public struct InlineChart: Hashable, Sendable {
    public enum Kind: String, Sendable { case bar, line, pie }
    public struct Series: Hashable, Sendable {
        public var name: String
        /// One for each label; nil where the cell is empty.
        public var values: [Double?]
    }

    public var kind: Kind
    public var title: String?
    public var unit: String?
    /// The name of the first column.
    public var axis: String
    public var labels: [String]
    public var series: [Series]

    /// More would not be readable, and a chart must not slow the thread down.
    static let mostRows = 200
    public static let mostSeries = 6

    public init?(_ text: String) {
        var kind = Kind.bar, title: String?, unit: String?
        var rows: [[String]] = []
        for raw in text.split(whereSeparator: \.isNewline) {
            let line = raw.trimmingCharacters(in: .whitespaces)
            if line.isEmpty || line.hasPrefix("#") { continue }
            if rows.isEmpty, let m = line.wholeMatch(of: /([A-Za-z]+)\s*:\s*(.*)/) {
                let value = String(m.2).trimmingCharacters(in: CharacterSet(charactersIn: " \"'"))
                switch m.1.lowercased() {
                case "type", "kind":
                    let v = value.lowercased()
                    kind = Kind(rawValue: v) ?? (["donut", "doughnut"].contains(v) ? .pie : v == "area" ? .line : .bar)
                    continue
                case "title": title = value.isEmpty ? nil : value; continue
                case "unit": unit = value.isEmpty ? nil : value; continue
                case "data", "x", "y", "xlabel", "ylabel": continue
                default: break
                }
            }
            if line.contains("|"), line.allSatisfy({ "|-: ".contains($0) }) { continue }
            rows.append(Self.cells(line))
            if rows.count > Self.mostRows { return nil }
        }
        guard let first = rows.first, first.count >= 2 else { return nil }
        // Without a header the first row holds numbers already.
        let hasHeader = first.dropFirst().contains { !$0.isEmpty && Self.number($0) == nil } || Self.yearsAsHeader(rows)
        let names = hasHeader ? Array(first.dropFirst()) : (1..<first.count).map { first.count == 2 ? (title ?? String(localized: "Value")) : String(localized: "Series \($0)") }
        let body = hasHeader ? Array(rows.dropFirst()) : rows
        guard !body.isEmpty, names.count <= Self.mostSeries else { return nil }
        axis = hasHeader ? first[0] : ""
        labels = body.map { $0[0] }
        series = names.enumerated().map { i, name in
            Series(name: name.isEmpty ? String(localized: "Series \(i + 1)") : name, values: body.map { $0.count > i + 1 ? Self.number($0[i + 1]) : nil })
        }
        guard series.contains(where: { $0.values.contains { $0 != nil } }) else { return nil }
        // Parts of a whole need one series and no negative part.
        if kind == .pie, series.count != 1 || series[0].values.contains(where: { ($0 ?? 0) < 0 }) || !series[0].values.contains(where: { ($0 ?? 0) > 0 }) { kind = .bar }
        self.kind = kind
        self.title = title
        self.unit = unit
    }

    /// The numbers as a table (copy, VoiceOver).
    public var table: (header: [String], rows: [[String]]) {
        ([axis] + series.map(\.name), labels.indices.map { i in
            [labels[i]] + series.map { s in s.values[i].map { $0.formatted(.number.grouping(.never).precision(.fractionLength(0...6)).locale(Locale(identifier: "en_US_POSIX"))) } ?? "" }
        })
    }

    /// "Quarter, 2025, 2026": the years name the columns, though they are
    /// numbers. Two or more in even steps are a header; one alone only when
    /// no value under it is large enough to be of its kind.
    private static func yearsAsHeader(_ rows: [[String]]) -> Bool {
        guard rows.count > 1, let first = rows.first else { return false }
        let years = first.dropFirst().compactMap { $0.count == 4 ? Int($0) : nil }.filter { (1900...2100).contains($0) }
        guard years.count == first.count - 1 else { return false }
        if years.count == 1 {
            return rows.dropFirst().allSatisfy { row in row.dropFirst().allSatisfy { abs(number($0) ?? 0) < 1000 } }
        }
        let step = years[1] - years[0]
        return step != 0 && zip(years, years.dropFirst()).allSatisfy { $1 - $0 == step }
    }

    static func cells(_ line: String) -> [String] {
        let cut: Character = line.contains("|") ? "|" : line.contains("\t") ? "\t" : line.contains(";") ? ";" : ","
        var t = line
        if cut == "|" {
            if t.hasPrefix("|") { t.removeFirst() }
            if t.hasSuffix("|") { t.removeLast() }
        }
        var out: [String] = [], cell = "", quoted = false
        for ch in t {
            if ch == "\"" { quoted.toggle() } else if ch == cut, !quoted { out.append(cell); cell = "" } else { cell.append(ch) }
        }
        out.append(cell)
        return out.map { $0.trimmingCharacters(in: .whitespaces) }
    }

    /// "1200", "1,200.5" (quoted or in a table), "12 %", "€ 4.2".
    static func number(_ s: String) -> Double? {
        let t = s.filter { !$0.isWhitespace && !"%€$£_".contains($0) }.replacingOccurrences(of: "−", with: "-")
        if let v = Double(t), v.isFinite { return v }
        guard t.wholeMatch(of: /-?\d{1,3}(,\d{3})+(\.\d+)?/) != nil else { return nil }
        return Double(t.replacingOccurrences(of: ",", with: ""))
    }
}
