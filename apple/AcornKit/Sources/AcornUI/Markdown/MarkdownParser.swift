import AcornKit
import Foundation

/// Block-level markdown for chat: headings, paragraphs, lists (nested,
/// ordered, tasks), fenced code, quotes, tables and rules. Inline syntax is
/// handled by `AttributedString(markdown:)` when rendering.
///
/// The parser also decides which text is shown as something else (a link on
/// its own line, a diagram): its result is kept, a view asks at each draw.
nonisolated indirect enum MarkdownBlock: Hashable, Sendable {
    case heading(level: Int, text: String)
    case paragraph(String)
    /// A paragraph that is one web address.
    case link(LinkLine)
    case list(ordered: Bool, start: Int, items: [MarkdownListItem])
    case code(language: String?, code: String, closed: Bool)
    /// "> `command`": a command set apart, not a quotation.
    case command(String)
    case mermaid(String)
    case chart(InlineChart, source: String)
    /// ```html show: a small result, to be looked at.
    case html(String)
    /// A view of a page's data, or its buttons.
    case pageBlock(String)
    case quote([MarkdownBlock])
    case table(header: [String], alignments: [TableText.Alignment], rows: [[String]])
    /// LaTeX on lines of its own.
    case math(String)
    case rule
}

nonisolated struct MarkdownListItem: Hashable, Sendable {
    var checked: Bool?
    var blocks: [MarkdownBlock]
}

nonisolated enum MarkdownParser {
    /// Quotes and lists in each other. Nobody writes more levels, and each one
    /// is a view in a view: a line of a thousand ">" would end the app.
    static let maxDepth = 12

    static func parse(_ text: String) -> [MarkdownBlock] {
        parse(text.replacingOccurrences(of: "\r\n", with: "\n").components(separatedBy: "\n")[...], depth: 0)
    }

    /// A block and the line after it.
    private typealias Found = (block: MarkdownBlock, next: Int)

    private static func parse(_ lines: ArraySlice<String>, depth: Int) -> [MarkdownBlock] {
        guard depth < maxDepth else { return lines.allSatisfy(isBlank) ? [] : [.paragraph(lines.joined(separator: "\n"))] }
        var blocks: [MarkdownBlock] = []
        var words: [String] = []
        var i = lines.startIndex
        while i < lines.endIndex {
            if isBlank(lines[i]) {
                blocks += paragraphs(words)
                words = []
                i += 1
            } else if let found = code(lines, from: i) ?? math(lines, from: i) ?? heading(lines, from: i) ?? rule(lines, from: i)
                ?? quote(lines, from: i, depth: depth) ?? table(lines, from: i) ?? list(lines, from: i, depth: depth) {
                blocks += paragraphs(words) + [found.block]
                words = []
                i = found.next
            } else {
                words.append(lines[i])
                i += 1
            }
        }
        return blocks + paragraphs(words)
    }

    /// An address on a line of its own is a card, also right under a line of text.
    private static func paragraphs(_ lines: [String]) -> [MarkdownBlock] {
        var blocks: [MarkdownBlock] = []
        var words: [String] = []
        func flush() {
            guard !words.isEmpty else { return }
            let text = words.joined(separator: "\n")
            blocks.append(LinkLine(text).map(MarkdownBlock.link) ?? .paragraph(text))
            words = []
        }
        for line in lines {
            if let link = LinkLine(line), link.lead.isEmpty {
                flush()
                blocks.append(.link(link))
            } else {
                words.append(line)
            }
        }
        flush()
        return blocks
    }

    // MARK: Code

    private static func code(_ lines: ArraySlice<String>, from start: Int) -> Found? {
        guard let fence = CodeFence(lines[start]) else { return nil }
        let indent = spaces(lines[start])
        let end = lines[(start + 1)...].firstIndex { fence.closes($0) }
        let code = lines[(start + 1)..<(end ?? lines.endIndex)].map { $0.dropFirst(min(indent, spaces($0))) }.joined(separator: "\n")
        return (fenced(fence.info, code, closed: end != nil), end.map { $0 + 1 } ?? lines.endIndex)
    }

    /// What a block of code is shown as. One without its end is still being
    /// written, and stays code until then.
    private static func fenced(_ info: String, _ code: String, closed: Bool) -> MarkdownBlock {
        let language = info.lowercased()
        let isResult = language.split(separator: " ").prefix(2) == ["html", "show"]
        switch language {
        case PageBlock.language: return .pageBlock(code)
        case "math" where closed, "latex-math" where closed: return .math(code)
        case "mermaid" where closed: return .mermaid(code)
        case "chart" where closed: if let chart = InlineChart(code) { return .chart(chart, source: code) }
        case _ where isResult && closed: return .html(code)
        default: break
        }
        return .code(language: isResult ? "html" : info.isEmpty ? nil : info, code: code, closed: closed)
    }

    // MARK: Lines

    private static func math(_ lines: ArraySlice<String>, from start: Int) -> Found? {
        let text = lines[start].trimmingCharacters(in: .whitespaces)
        guard text.hasPrefix("$$") || text.hasPrefix("\\["), let (tex, next) = MathText.block(lines, from: start) else { return nil }
        return (.math(tex), next)
    }

    private static func heading(_ lines: ArraySlice<String>, from start: Int) -> Found? {
        let text = lines[start].trimmingCharacters(in: .whitespaces)
        let level = text.prefix { $0 == "#" }.count
        let rest = text.dropFirst(level)
        guard (1...6).contains(level), rest.first.map({ $0 == " " }) ?? true else { return nil }
        var title = rest.trimmingCharacters(in: .whitespaces)
        // "## Title ##" closes with marks of its own; the one of "C#" is a letter.
        let words = title.dropLast(title.reversed().prefix { $0 == "#" }.count)
        if words.last.map({ $0 == " " }) ?? true { title = words.trimmingCharacters(in: .whitespaces) }
        return (.heading(level: level, text: title), start + 1)
    }

    private static func rule(_ lines: ArraySlice<String>, from start: Int) -> Found? {
        isRule(lines[start].trimmingCharacters(in: .whitespaces)) ? (.rule, start + 1) : nil
    }

    // MARK: Quotes and tables

    private static func quote(_ lines: ArraySlice<String>, from start: Int, depth: Int) -> Found? {
        var inner: [String] = []
        for line in lines[start...] {
            let text = line.trimmingCharacters(in: .whitespaces)
            guard text.hasPrefix(">") else { break }
            inner.append(String(text.dropFirst(text.hasPrefix("> ") ? 2 : 1)))
        }
        guard !inner.isEmpty else { return nil }
        let blocks = parse(inner[...], depth: depth + 1)
        return (command(in: blocks).map(MarkdownBlock.command) ?? .quote(blocks), start + inner.count)
    }

    /// The command of a quote that holds nothing but one inline code span
    /// ("> `git log`"), nil for any other quote.
    private static func command(in quote: [MarkdownBlock]) -> String? {
        guard quote.count == 1, case .paragraph(let p) = quote[0] else { return nil }
        let t = p.trimmingCharacters(in: .whitespacesAndNewlines)
        guard t.count > 2, t.first == "`", t.last == "`" else { return nil }
        let inner = t.dropFirst().dropLast()
        guard !inner.contains("`"), !inner.allSatisfy(\.isWhitespace) else { return nil }
        return inner.replacingOccurrences(of: "\n", with: " ")
    }

    private static func table(_ lines: ArraySlice<String>, from start: Int) -> Found? {
        guard lines[start].contains("|"), start + 1 < lines.endIndex, isTableSeparator(lines[start + 1]) else { return nil }
        let header = splitRow(lines[start])
        /// As many cells as the header has.
        func fitted<T>(_ cells: [T], _ empty: T) -> [T] { header.indices.map { $0 < cells.count ? cells[$0] : empty } }
        let rows = lines[(start + 2)...].prefix { $0.contains("|") }.map { fitted(splitRow($0), "") }
        return (.table(header: header, alignments: fitted(splitRow(lines[start + 1]).map(alignment), .leading), rows: rows), start + 2 + rows.count)
    }

    // MARK: Lists

    private struct Marker {
        var indent: Int
        /// The number of an ordered item.
        var number: Int?
        /// Where the words of the item start.
        var contentOffset: Int
    }

    private static func listMarker(_ line: String) -> Marker? {
        let rest = line.drop(while: { $0 == " " || $0 == "\t" })
        guard let first = rest.first else { return nil }
        if "-*+".contains(first) {
            guard rest.dropFirst().first == " ", !isRule(String(rest)) else { return nil }
            return Marker(indent: width(line), number: nil, contentOffset: line.count - rest.count + 2)
        }
        let digits = rest.prefix(while: \.isNumber)
        guard !digits.isEmpty, digits.count <= 9 else { return nil }
        let after = rest.dropFirst(digits.count)
        guard let sep = after.first, sep == "." || sep == ")", after.dropFirst().first == " " else { return nil }
        return Marker(indent: width(line), number: Int(digits) ?? 1, contentOffset: line.count - rest.count + digits.count + 2)
    }

    private static func list(_ lines: ArraySlice<String>, from start: Int, depth: Int) -> Found? {
        guard let first = listMarker(lines[start]) else { return nil }
        var items: [MarkdownListItem] = []
        var content: [String] = []
        var blanks = 0
        /// Code that is still open belongs to the item, whatever stands in it.
        var fence: CodeFence?

        func add(_ line: String) {
            content.append(line)
            if let open = fence { if open.closes(line) { fence = nil } } else { fence = openedFence(line) }
        }

        add(String(lines[start].dropFirst(first.contentOffset)))
        var i = start + 1
        while i < lines.endIndex {
            let line = lines[i]
            /// The line without the room before the words of the item.
            var inner: String { String(line.dropFirst(min(line.prefix { $0 == " " || $0 == "\t" }.count, first.contentOffset))) }
            if fence != nil {
                add(inner)
            } else if isBlank(line) {
                blanks += 1
                if blanks == 2 { break }
                content.append("")
                i += 1
                continue
            } else if let next = listMarker(line), next.indent <= first.indent + 1 {
                guard (next.number == nil) == (first.number == nil) else { break }
                items.append(item(content, depth: depth))
                content = []
                add(String(line.dropFirst(next.contentOffset)))
            } else if width(line) > first.indent {
                add(inner)
            } else if blanks == 0, CodeFence(line) == nil, !line.hasPrefix("#"), !line.hasPrefix(">") {
                // The paragraph of the item goes on without the room before it.
                add(line)
            } else {
                break
            }
            blanks = 0
            i += 1
        }
        items.append(item(content, depth: depth))
        return (.list(ordered: first.number != nil, start: first.number ?? 0, items: items), i)
    }

    /// The fence a line of an item opens, also behind the marks of more items ("- - ```").
    private static func openedFence(_ line: String) -> CodeFence? {
        var rest = line
        for _ in 0..<maxDepth {
            if let fence = CodeFence(rest) { return fence }
            guard let marker = listMarker(rest) else { return nil }
            rest = String(rest.dropFirst(marker.contentOffset))
        }
        return nil
    }

    private static func item(_ content: [String], depth: Int) -> MarkdownListItem {
        var content = content
        let checked: Bool? = switch content[0].prefix(4) {
        case "[ ] ": false
        case "[x] ", "[X] ": true
        default: nil
        }
        if checked != nil { content[0].removeFirst(4) }
        return MarkdownListItem(checked: checked, blocks: parse(content[...], depth: depth + 1))
    }

    // MARK: Helpers

    private static func isBlank(_ line: String) -> Bool { line.allSatisfy(\.isWhitespace) }

    private static func spaces(_ line: String) -> Int { line.prefix { $0 == " " }.count }

    /// The room before a line, a tab as four spaces.
    private static func width(_ line: String) -> Int { line.prefix { $0 == " " || $0 == "\t" }.reduce(0) { $0 + ($1 == "\t" ? 4 : 1) } }

    private static func isRule(_ t: String) -> Bool {
        let chars = t.filter { $0 != " " }
        guard chars.count >= 3, let c = chars.first, "-*_".contains(c) else { return false }
        return chars.allSatisfy { $0 == c }
    }

    private static func isTableSeparator(_ line: String) -> Bool {
        let t = line.trimmingCharacters(in: .whitespaces)
        guard t.contains("-") else { return false }
        let cells = splitRow(t)
        guard !cells.isEmpty else { return false }
        return cells.allSatisfy { cell in
            let c = cell.trimmingCharacters(in: .whitespaces)
            return !c.isEmpty && c.allSatisfy { $0 == "-" || $0 == ":" } && c.contains("-")
        }
    }

    private static func splitRow(_ line: String) -> [String] {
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

    private static func alignment(_ cell: String) -> TableText.Alignment {
        if cell.hasPrefix(":") && cell.hasSuffix(":") { return .center }
        return cell.hasSuffix(":") ? .trailing : .leading
    }
}
