import Foundation

/// Page data in files: a view block as a Markdown table, a table as CSV, an
/// HTML page with a copy of its data.
public enum PageExport {
    public typealias Table = (info: PageCollection, rows: [PageDataRow])

    /// The rows a view block shows.
    public static func rows(_ spec: DataViewSpec, _ plan: DataViewPlan, _ t: Table) -> [PageDataRow] {
        let all = DataQuery.run(t.rows, columns: t.info.columns, filters: plan.filters, sort: plan.sort)
        return spec.limit.map { Array(all.prefix($0)) } ?? all
    }

    /// The Markdown of a page with every view as a plain table, so the file
    /// says the same without Acorn. Other text stays as it is.
    public static func markdown(_ text: String, table: (String?) -> Table?) -> String {
        var out: [String] = [], block: [String] = [], fence: String?, isBlock = false
        for line in text.components(separatedBy: "\n") {
            let t = line.trimmingCharacters(in: .whitespacesAndNewlines)
            if let f = fence {
                let closes = t.hasPrefix(f) && t.allSatisfy { $0 == f.first }
                if isBlock {
                    if closes { out += render(block.joined(separator: "\n"), table) } else { block.append(line) }
                } else { out.append(line) }
                if closes { (fence, isBlock, block) = (nil, false, []) }
                continue
            }
            if let mark = t.first, mark == "`" || mark == "~" {
                let n = t.prefix { $0 == mark }.count
                if n >= 3 {
                    fence = String(repeating: mark, count: n)
                    isBlock = t.dropFirst(n).trimmingCharacters(in: .whitespaces).lowercased() == PageBlock.language
                    if isBlock { continue }
                }
            }
            out.append(line)
        }
        if isBlock, let fence { out += [fence + PageBlock.language] + block } // never closed: as it was
        return out.joined(separator: "\n")
    }

    private static func render(_ code: String, _ table: (String?) -> Table?) -> [String] {
        switch PageBlock.parse(code) {
        case .buttons(let list): return ["*" + list.map { "[\($0.label)]" }.joined(separator: " ") + "*"]
        case .invalid: return ["```" + PageBlock.language] + code.components(separatedBy: "\n") + ["```"]
        case .view(let spec):
            guard let t = table(spec.data), !t.info.deleted else { return ["*" + String(localized: "\(spec.title ?? spec.data ?? String(localized: "Table")): no data") + "*"] }
            let plan = DataViewPlan(spec, t.info)
            var lines: [String] = []
            if let title = spec.title { lines += ["**" + escape(title) + "**", ""] }
            lines.append("| " + plan.columns.map { escape($0.name) }.joined(separator: " | ") + " |")
            lines.append("|" + plan.columns.map { $0.type == .number ? " ---: |" : " --- |" }.joined())
            for r in rows(spec, plan, t) {
                lines.append("| " + plan.columns.map { c in
                    c.type == .link ? (r.cells[c.id]?.stringValue ?? "") : escape(DataCells.display(c, r.cells[c.id]))
                }.joined(separator: " | ") + " |")
            }
            return lines
        }
    }

    private static func escape(_ s: String) -> String {
        s.replacingOccurrences(of: "\\", with: "\\\\").replacingOccurrences(of: "|", with: "\\|").replacingOccurrences(of: "\n", with: "<br>")
    }

    /// Comma-separated values, readable by Numbers and Excel.
    public static func csv(_ info: PageCollection, _ rows: [PageDataRow]) -> String {
        let columns = info.liveColumns
        func field(_ s: String) -> String {
            // A text that a spreadsheet would run as a formula gets a quote mark.
            var s = s
            if let c = s.first, "=+@\t\r".contains(c) || c == "-" && Double(s) == nil { s = "'" + s }
            return s.contains(where: { ",\"\n\r".contains($0) }) ? "\"" + s.replacingOccurrences(of: "\"", with: "\"\"") + "\"" : s
        }
        var lines = [columns.map { field($0.name) }.joined(separator: ",")]
        for r in rows { lines.append(columns.map { field(DataCells.text($0, r.cells[$0.id])) }.joined(separator: ",")) }
        return lines.joined(separator: "\r\n") + "\r\n"
    }

    /// An HTML page as a file: with a read-only copy of its data, when it has any.
    public static func html(_ html: String, tables: [Table]) -> String {
        guard !tables.isEmpty else { return html }
        return PageSandbox.insertInHead(html, PageBridge.snapshotScript(tables.map { ($0.info, $0.rows) }))
    }
}
