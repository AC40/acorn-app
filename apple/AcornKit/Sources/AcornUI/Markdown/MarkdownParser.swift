import AcornKit
import Foundation

/// Block-level markdown for chat: headings, paragraphs, lists (nested,
/// ordered, tasks), fenced code, quotes, tables and rules. Inline syntax is
/// handled by `AttributedString(markdown:)` when rendering.
nonisolated public indirect enum MarkdownBlock: Hashable, Sendable {
    case heading(level: Int, text: String)
    case paragraph(String)
    case list(ordered: Bool, start: Int, items: [MarkdownListItem])
    case code(language: String?, code: String, closed: Bool)
    case quote([MarkdownBlock])
    case table(header: [String], alignments: [MarkdownAlignment], rows: [[String]])
    /// LaTeX on lines of its own.
    case math(String)
    case rule
}

nonisolated public struct MarkdownListItem: Hashable, Sendable {
    public var checked: Bool?
    public var blocks: [MarkdownBlock]
}

nonisolated public enum MarkdownAlignment: Hashable, Sendable { case leading, center, trailing }

nonisolated public enum MarkdownParser {
    public static func parse(_ text: String) -> [MarkdownBlock] {
        let lines = text.replacingOccurrences(of: "\r\n", with: "\n").components(separatedBy: "\n")
        return parseLines(lines[...])
    }

    static func parseLines(_ lines: ArraySlice<String>) -> [MarkdownBlock] {
        var blocks: [MarkdownBlock] = []
        var i = lines.startIndex
        var paragraph: [String] = []

        func flush() {
            if !paragraph.isEmpty {
                // An address on a line of its own is a card, also right under a line of text.
                var lines: [String] = []
                for line in paragraph {
                    if LinkLine(line)?.lead == "" {
                        if !lines.isEmpty { blocks.append(.paragraph(lines.joined(separator: "\n"))) }
                        blocks.append(.paragraph(line))
                        lines = []
                    } else { lines.append(line) }
                }
                if !lines.isEmpty { blocks.append(.paragraph(lines.joined(separator: "\n"))) }
                paragraph = []
            }
        }

        while i < lines.endIndex {
            let line = lines[i]
            let trimmed = line.trimmingCharacters(in: .whitespaces)

            if trimmed.isEmpty {
                flush()
                i += 1
                continue
            }

            // Fenced code.
            if let fence = fenceMarker(trimmed) {
                flush()
                let lang = String(trimmed.dropFirst(fence.count)).trimmingCharacters(in: .whitespaces)
                let indent = line.prefix(while: { $0 == " " }).count
                var code: [String] = []
                var j = i + 1
                var closed = false
                while j < lines.endIndex {
                    let l = lines[j]
                    if l.trimmingCharacters(in: .whitespaces).hasPrefix(fence) && l.trimmingCharacters(in: .whitespaces).allSatisfy({ $0 == fence.first }) {
                        closed = true
                        break
                    }
                    code.append(String(l.dropFirst(min(indent, l.prefix(while: { $0 == " " }).count))))
                    j += 1
                }
                if closed, ["math", "latex-math"].contains(lang.lowercased()) {
                    blocks.append(.math(code.joined(separator: "\n")))
                    i = j + 1
                    continue
                }
                blocks.append(.code(language: lang.isEmpty ? nil : lang, code: code.joined(separator: "\n"), closed: closed))
                i = closed ? j + 1 : j
                continue
            }

            // Math.
            if trimmed.hasPrefix("$$") || trimmed.hasPrefix("\\["), let (tex, next) = MathText.block(lines, from: i) {
                flush()
                blocks.append(.math(tex))
                i = next
                continue
            }

            // Heading.
            if trimmed.hasPrefix("#") {
                let level = trimmed.prefix(while: { $0 == "#" }).count
                if level <= 6, trimmed.count == level || trimmed[trimmed.index(trimmed.startIndex, offsetBy: level)] == " " {
                    flush()
                    var title = String(trimmed.dropFirst(level)).trimmingCharacters(in: .whitespaces)
                    while title.hasSuffix("#") { title.removeLast() }
                    blocks.append(.heading(level: level, text: title.trimmingCharacters(in: .whitespaces)))
                    i += 1
                    continue
                }
            }

            // Rule.
            if isRule(trimmed) {
                flush()
                blocks.append(.rule)
                i += 1
                continue
            }

            // Quote.
            if trimmed.hasPrefix(">") {
                flush()
                var inner: [String] = []
                var j = i
                while j < lines.endIndex {
                    let t = lines[j].trimmingCharacters(in: .whitespaces)
                    guard t.hasPrefix(">") else { break }
                    var rest = t.dropFirst()
                    if rest.first == " " { rest = rest.dropFirst() }
                    inner.append(String(rest))
                    j += 1
                }
                blocks.append(.quote(parseLines(inner[...])))
                i = j
                continue
            }

            // Table.
            if line.contains("|"), i + 1 < lines.endIndex, isTableSeparator(lines[i + 1]) {
                flush()
                let header = splitRow(line)
                let aligns = splitRow(lines[i + 1]).map(alignment)
                var rows: [[String]] = []
                var j = i + 2
                while j < lines.endIndex, lines[j].contains("|"), !lines[j].trimmingCharacters(in: .whitespaces).isEmpty {
                    var row = splitRow(lines[j])
                    if row.count < header.count { row += Array(repeating: "", count: header.count - row.count) }
                    rows.append(Array(row.prefix(header.count)))
                    j += 1
                }
                blocks.append(.table(header: header, alignments: aligns + Array(repeating: .leading, count: max(0, header.count - aligns.count)), rows: rows))
                i = j
                continue
            }

            // List.
            if listMarker(line) != nil {
                flush()
                let (block, next) = parseList(lines, from: i)
                blocks.append(block)
                i = next
                continue
            }

            paragraph.append(line)
            i += 1
        }
        flush()
        return blocks
    }

    // MARK: Lists

    struct Marker {
        var indent: Int
        var ordered: Bool
        var number: Int
        var contentOffset: Int
    }

    static func listMarker(_ line: String) -> Marker? {
        let indent = line.prefix(while: { $0 == " " || $0 == "\t" }).reduce(0) { $0 + ($1 == "\t" ? 4 : 1) }
        let rest = line.drop(while: { $0 == " " || $0 == "\t" })
        guard let first = rest.first else { return nil }
        if "-*+".contains(first) {
            let after = rest.dropFirst()
            guard after.first == " " else { return nil }
            if isRule(String(rest)) { return nil }
            return Marker(indent: indent, ordered: false, number: 0, contentOffset: line.count - after.dropFirst().count)
        }
        let digits = rest.prefix(while: \.isNumber)
        guard !digits.isEmpty, digits.count <= 9 else { return nil }
        let after = rest.dropFirst(digits.count)
        guard let sep = after.first, sep == "." || sep == ")", after.dropFirst().first == " " else { return nil }
        return Marker(indent: indent, ordered: true, number: Int(digits) ?? 1, contentOffset: line.count - after.dropFirst(2).count)
    }

    static func parseList(_ lines: ArraySlice<String>, from start: Int) -> (MarkdownBlock, Int) {
        guard let first = listMarker(lines[start]) else { return (.paragraph(lines[start]), start + 1) }
        var items: [MarkdownListItem] = []
        var i = start
        var current: [String]? = nil
        var blankRun = 0

        func finishItem() {
            guard let content = current else { return }
            var blocks = parseLines(content[...])
            var checked: Bool?
            if case .paragraph(let p) = blocks.first {
                if p.hasPrefix("[ ] ") { checked = false; blocks[0] = .paragraph(String(p.dropFirst(4))) }
                else if p.lowercased().hasPrefix("[x] ") { checked = true; blocks[0] = .paragraph(String(p.dropFirst(4))) }
            }
            items.append(MarkdownListItem(checked: checked, blocks: blocks))
            current = nil
        }

        while i < lines.endIndex {
            let line = lines[i]
            if line.trimmingCharacters(in: .whitespaces).isEmpty {
                blankRun += 1
                if blankRun >= 2 { break }
                current?.append("")
                i += 1
                continue
            }
            if let m = listMarker(line), m.indent <= first.indent + 1 {
                guard m.ordered == first.ordered else { break }
                finishItem()
                blankRun = 0
                current = [String(line.dropFirst(m.contentOffset))]
                i += 1
                continue
            }
            let indent = line.prefix(while: { $0 == " " || $0 == "\t" }).count
            if indent > first.indent, current != nil {
                // Continuation or nested content.
                let strip = min(indent, first.contentOffset)
                current?.append(String(line.dropFirst(strip)))
                blankRun = 0
                i += 1
                continue
            }
            if blankRun == 0, current != nil, listMarker(line) == nil, !line.hasPrefix(" ") && fenceMarker(line.trimmingCharacters(in: .whitespaces)) == nil
                && !line.hasPrefix("#") && !line.hasPrefix(">") {
                // Lazy continuation of the item's paragraph.
                current?.append(line)
                i += 1
                continue
            }
            break
        }
        finishItem()
        // Drop trailing blank lines we consumed so the caller sees them.
        return (.list(ordered: first.ordered, start: first.number, items: items), i)
    }

    // MARK: Helpers

    static func fenceMarker(_ trimmed: String) -> String? {
        if trimmed.hasPrefix("```") { return String(trimmed.prefix(while: { $0 == "`" })) }
        if trimmed.hasPrefix("~~~") { return String(trimmed.prefix(while: { $0 == "~" })) }
        return nil
    }

    static func isRule(_ t: String) -> Bool {
        let chars = t.filter { $0 != " " }
        guard chars.count >= 3, let c = chars.first, "-*_".contains(c) else { return false }
        return chars.allSatisfy { $0 == c }
    }

    static func isTableSeparator(_ line: String) -> Bool {
        let t = line.trimmingCharacters(in: .whitespaces)
        guard t.contains("-") else { return false }
        let cells = splitRow(t)
        guard !cells.isEmpty else { return false }
        return cells.allSatisfy { cell in
            let c = cell.trimmingCharacters(in: .whitespaces)
            return !c.isEmpty && c.allSatisfy { $0 == "-" || $0 == ":" } && c.contains("-")
        }
    }

    static func splitRow(_ line: String) -> [String] {
        var t = line.trimmingCharacters(in: .whitespaces)
        if t.hasPrefix("|") { t.removeFirst() }
        if t.hasSuffix("|") && !t.hasSuffix("\\|") { t.removeLast() }
        var cells: [String] = []
        var cur = ""
        var escaped = false
        var inCode = false
        for ch in t {
            // Only "\|" is the table's own; other marks stay for the cell's text.
            if escaped { if ch != "|" { cur.append("\\") }; cur.append(ch); escaped = false; continue }
            if ch == "\\" { escaped = true; continue }
            if ch == "`" { inCode.toggle() }
            if ch == "|" && !inCode { cells.append(cur.trimmingCharacters(in: .whitespaces)); cur = ""; continue }
            cur.append(ch)
        }
        cells.append(cur.trimmingCharacters(in: .whitespaces))
        return cells
    }

    static func alignment(_ cell: String) -> MarkdownAlignment {
        let c = cell.trimmingCharacters(in: .whitespaces)
        if c.hasPrefix(":") && c.hasSuffix(":") { return .center }
        if c.hasSuffix(":") { return .trailing }
        return .leading
    }
}
