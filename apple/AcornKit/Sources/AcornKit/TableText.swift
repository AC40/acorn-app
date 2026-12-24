import Foundation

/// A table as text to paste elsewhere. Cells come in as plain text for CSV
/// and spreadsheets, and as they were written for Markdown.
public enum TableText {
    public enum Alignment: Sendable { case leading, center, trailing }

    public static func markdown(header: [String], alignments: [Alignment], rows: [[String]]) -> String {
        func cell(_ s: String) -> String {
            s.replacingOccurrences(of: "\n", with: "<br>").replacingOccurrences(of: "|", with: "\\|").trimmingCharacters(in: .whitespaces)
        }
        func line(_ cells: [String]) -> String { "| " + cells.map(cell).joined(separator: " | ") + " |" }
        let marks = header.indices.map { i -> String in
            switch i < alignments.count ? alignments[i] : .leading {
            case .leading: "---"
            case .center: ":---:"
            case .trailing: "---:"
            }
        }
        return ([line(header), "| " + marks.joined(separator: " | ") + " |"] + rows.map(line)).joined(separator: "\n")
    }

    /// RFC 4180: commas, quotes where they are needed.
    public static func csv(header: [String], rows: [[String]]) -> String {
        ([header] + rows).map { $0.map { quoted($0, separator: ",") }.joined(separator: ",") }.joined(separator: "\r\n")
    }

    /// Cells between tabs, as Numbers, Excel and Google Sheets paste them.
    /// Text a bot wrote never becomes a formula there: a formula can send
    /// what stands in the sheet to a web address.
    public static func spreadsheet(header: [String], rows: [[String]]) -> String {
        ([header] + rows).map { $0.map { quoted(inert($0), separator: "\t") }.joined(separator: "\t") }.joined(separator: "\n")
    }

    static func inert(_ cell: String) -> String {
        guard let first = cell.first, "=@+-".contains(first) else { return cell }
        if "+-".contains(first), cell.dropFirst().allSatisfy({ $0.isNumber || ".,%  \u{202F}\u{A0}€$£eE".contains($0) }) { return cell }
        return "'" + cell
    }

    private static func quoted(_ s: String, separator: Character) -> String {
        guard s.contains(where: { $0 == separator || $0 == "\"" || $0.isNewline }) else { return s }
        return "\"" + s.replacingOccurrences(of: "\"", with: "\"\"") + "\""
    }
}
