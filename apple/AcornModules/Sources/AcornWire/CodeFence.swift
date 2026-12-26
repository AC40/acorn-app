import Foundation

/// The line that opens a block of code in Markdown. Whoever reads the text of
/// a bot asks here, so that all agree on what is code. The rule is that of
/// the server (`fence` in internal/pages/blocks.go): change both together.
public struct CodeFence: Sendable {
    /// The marks it opens with: "```".
    public let marks: String
    /// What stands behind the marks: the language.
    public let info: String

    public init?(_ line: some StringProtocol) {
        let text = line.trimmingCharacters(in: .whitespacesAndNewlines)
        guard text.hasPrefix("```") || text.hasPrefix("~~~") else { return nil }
        marks = String(text.prefix { $0 == text.first })
        info = text.dropFirst(marks.count).trimmingCharacters(in: .whitespaces)
        // "```ls -la```" on a line is code in the text.
        if marks.first == "`", info.contains("`") { return nil }
    }

    /// Only its own mark, at least as long, ends a block: so a block can show another one.
    public func closes(_ line: some StringProtocol) -> Bool {
        let text = line.trimmingCharacters(in: .whitespacesAndNewlines)
        return text.hasPrefix(marks) && text.allSatisfy { $0 == marks.first }
    }
}
