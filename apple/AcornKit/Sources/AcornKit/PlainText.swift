import Foundation

/// One-line plain text from markdown, for list previews and notifications.
public enum PlainText {
    public static func fromMarkdown(_ markdown: String) -> String {
        var lines: [String] = []
        var tableLines: [String] = []
        var inFence = false
        /// Set inside a block that the thread draws: its source says nothing here.
        var drawing: String?
        for raw in MathText.readable(markdown).split(separator: "\n", omittingEmptySubsequences: false) {
            var line = raw.trimmingCharacters(in: .whitespaces)
            if line.hasPrefix("```") || line.hasPrefix("~~~") {
                inFence.toggle()
                drawing = inFence ? drawn(line.drop { $0 == "`" || $0 == "~" }.prefix { !$0.isWhitespace }.lowercased()) : nil
                if let drawing { lines.append(drawing) }
                continue
            }
            if drawing != nil {
                if drawing == "Chart", let title = line.wholeMatch(of: /title:\s*(.+)/)?.1 { lines[lines.count - 1] = "Chart: \(title)" }
                continue
            }
            if !inFence, line.hasPrefix("|") {
                // A table row: keep the cells, drop the |---|---| rule.
                let cells = line.split(separator: "|").map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
                if cells.allSatisfy({ $0.allSatisfy { "-: ".contains($0) } }) { continue }
                // Cells read badly in one line, so they are only the fallback
                // for a message that is nothing but a table.
                tableLines.append(cells.joined(separator: " · "))
                continue
            }
            if !inFence {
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
        case "chart": "Chart"
        case "mermaid": "Diagram"
        case "html": "HTML"
        default: nil
        }
    }
}
