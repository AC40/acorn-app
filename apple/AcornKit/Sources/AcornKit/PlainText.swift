import Foundation

/// One-line plain text from markdown, for list previews and notifications.
public enum PlainText {
    /// The lines made so far: lists ask for the same ones each time they are drawn.
    /// (An `NSCache` may be used from any thread, and empties itself when memory is short.)
    nonisolated(unsafe) private static let made: NSCache<NSString, NSString> = {
        let cache = NSCache<NSString, NSString>()
        cache.countLimit = 1000
        return cache
    }()

    public static func fromMarkdown(_ markdown: String) -> String {
        let key = markdown as NSString
        if let line = made.object(forKey: key) { return line as String }
        let line = line(from: markdown)
        made.setObject(line as NSString, forKey: key)
        return line
    }

    private static func line(from markdown: String) -> String {
        var lines: [String] = []
        var tableLines: [String] = []
        var fence: CodeFence?
        /// Set inside a block that the thread draws: its source says nothing here.
        var drawing: String?
        for raw in MathText.readable(markdown).split(separator: "\n", omittingEmptySubsequences: false) {
            var line = raw.trimmingCharacters(in: .whitespaces)
            if let open = fence, open.closes(line) {
                (fence, drawing) = (nil, nil)
                continue
            }
            if fence == nil, let opened = CodeFence(line) {
                fence = opened
                drawing = drawn(opened.info.prefix { !$0.isWhitespace }.lowercased())
                if let drawing { lines.append(drawing) }
                continue
            }
            if drawing != nil {
                if drawing == drawn("chart"), let title = line.wholeMatch(of: /title:\s*(.+)/)?.1 { lines[lines.count - 1] = String(localized: "Chart: \(title)") }
                continue
            }
            if fence == nil, line.hasPrefix("|") {
                // A table row: keep the cells, drop the |---|---| rule.
                let cells = line.split(separator: "|").map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
                if cells.allSatisfy({ $0.allSatisfy { "-: ".contains($0) } }) { continue }
                // Cells read badly in one line, so they are only the fallback
                // for a message that is nothing but a table.
                tableLines.append(cells.joined(separator: " · "))
                continue
            }
            if fence == nil {
                while line.hasPrefix("#") { line.removeFirst() }
                for bullet in ["- ", "* ", "+ ", "> "] where line.hasPrefix(bullet) { line.removeFirst(2) }
            }
            line = line.trimmingCharacters(in: .whitespaces)
            if !line.isEmpty { lines.append(line) }
        }
        var s = (lines.isEmpty ? tableLines : lines).joined(separator: " ")
        // [text](url) → text, ![alt](url) → alt
        s = s.replacingOccurrences(of: #"!?\[([^\]]*)\]\([^)]*\)"#, with: "$1", options: .regularExpression)
        for marker in ["**", "__", "`", "~~"] { s = s.replacingOccurrences(of: marker, with: "") }
        s = s.replacingOccurrences(of: #"(?<![\w*])\*(?!\s)([^*]+)(?<!\s)\*(?![\w*])"#, with: "$1", options: .regularExpression)
        s = s.replacingOccurrences(of: #"\s+"#, with: " ", options: .regularExpression)
            .trimmingCharacters(in: .whitespaces)
        // A routine run that found nothing answers with this marker; it is not for people.
        return s == "NOTHING_TO_REPORT" ? "" : s
    }

    private static func drawn(_ language: String) -> String? {
        switch language {
        case "chart": String(localized: "Chart")
        case "mermaid": String(localized: "Diagram")
        case "html": "HTML"
        default: nil
        }
    }
}
