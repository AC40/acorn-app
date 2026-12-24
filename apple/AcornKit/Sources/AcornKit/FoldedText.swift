import Foundation

/// The start of a very long message, for a folded view of it.
public enum FoldedText {
    public struct Limit: Sendable {
        public var characters: Int
        public var lines: Int
        /// What a person pasted or another bot sent.
        public static let message = Limit(characters: 1600, lines: 24)
        /// An answer is there to be read: only reports are folded.
        public static let answer = Limit(characters: 9000, lines: 200)
    }

    /// The part to show, or nil when the text is not long enough to fold. Cut
    /// at the end of a line, between blocks when one ends near, and never
    /// inside a code block.
    public static func head(_ text: String, _ limit: Limit) -> String? {
        // Worth a button only when a good part is hidden.
        guard text.utf8.count > limit.characters / 2 || text.contains("\n") else { return nil }
        let lines = text.split(separator: "\n", omittingEmptySubsequences: false)
        guard text.count > limit.characters * 5 / 4 || lines.count > limit.lines * 5 / 4 else { return nil }
        var used = 0, kept = 0, fence: String?, fenceStart = 0, blankOutside = 0
        for line in lines {
            if kept >= limit.lines || used + line.count > limit.characters { break }
            used += line.count + 1
            kept += 1
            let t = line.trimmingCharacters(in: .whitespaces)
            if let open = fence {
                if t.hasPrefix(open), t.allSatisfy({ $0 == open.first }) { fence = nil }
            } else if t.hasPrefix("```") || t.hasPrefix("~~~") {
                fence = String(t.prefix(while: { $0 == t.first }))
                fenceStart = kept - 1
            } else if t.isEmpty {
                blankOutside = kept
            }
        }
        // One endless line: cut inside it, between words.
        guard kept > 0 else {
            let cut = lines[0].prefix(limit.characters)
            return String(cut.lastIndex(of: " ").map { cut[..<$0] } ?? cut) + "…"
        }
        if fence != nil {
            if fenceStart > kept / 2 { kept = fenceStart } else { return lines[..<kept].joined(separator: "\n") + "\n" + (fence ?? "```") }
        } else if blankOutside > kept * 2 / 3 {
            kept = blankOutside
        }
        return lines[..<kept].joined(separator: "\n").trimmingCharacters(in: .newlines)
    }
}
