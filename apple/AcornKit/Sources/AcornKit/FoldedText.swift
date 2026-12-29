import Foundation

public enum FoldedText {
    public struct Limit: Sendable {
        public var characters: Int
        public var lines: Int
        public static let message = Limit(characters: 1600, lines: 24)
        public static let answer = Limit(characters: 9000, lines: 200)
        public static let note = Limit(characters: 700, lines: 10)
    }

    public static func head(_ text: String, _ limit: Limit) -> String? {
        guard text.utf8.count > limit.characters / 2 || text.contains("\n") else { return nil }
        let lines = text.split(separator: "\n", omittingEmptySubsequences: false)
        guard text.count > limit.characters * 5 / 4 || lines.count > limit.lines * 5 / 4 else { return nil }
        var used = 0, kept = 0, fence: CodeFence?, fenceStart = 0, blankOutside = 0
        for line in lines {
            if kept >= limit.lines || used + line.count > limit.characters { break }
            used += line.count + 1
            kept += 1
            if let open = fence {
                if open.closes(line) { fence = nil }
            } else if let opened = CodeFence(line) {
                fence = opened
                fenceStart = kept - 1
            } else if line.allSatisfy(\.isWhitespace) {
                blankOutside = kept
            }
        }
        guard kept > 0 else {
            let cut = lines[0].prefix(limit.characters)
            return String(cut.lastIndex(of: " ").map { cut[..<$0] } ?? cut) + "…"
        }
        if let fence {
            if fenceStart > kept / 2 { kept = fenceStart } else { return lines[..<kept].joined(separator: "\n") + "\n" + fence.marks }
        } else if blankOutside > kept * 2 / 3 {
            kept = blankOutside
        }
        return lines[..<kept].joined(separator: "\n").trimmingCharacters(in: .newlines)
    }
}
