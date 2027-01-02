import Foundation

public enum FoldedText {
    public struct Limit: Sendable {
        public var characters: Int
        public var lines: Int
        public var foldsAboveLines: Int
        public var lineLength: Int?

        public init(characters: Int, lines: Int, foldsAboveLines: Int? = nil, lineLength: Int? = nil) {
            self.characters = characters
            self.lines = lines
            self.foldsAboveLines = foldsAboveLines ?? lines * 5 / 4
            self.lineLength = lineLength
        }

        #if os(macOS)
        private static let messageLine = 76
        #else
        private static let messageLine = 40
        #endif

        public static let message = Limit(characters: 14 * messageLine, lines: 14, foldsAboveLines: 20, lineLength: messageLine)
        public static let note = Limit(characters: 700, lines: 10)

        private static let longestCodeLine = 80

        fileprivate func size(of line: Substring, isCode: Bool) -> Size {
            if isCode { return Size(characters: min(line.count, Self.longestCodeLine) + 1, height: 1) }
            return Size(characters: line.count + 1, height: lineLength.map { max(1, (FoldedText.width(of: line) + $0 - 1) / $0) } ?? 1)
        }

        fileprivate func isExceeded(by sizes: [Size]) -> Bool {
            if sizes.reduce(0, { $0 + $1.height }) > foldsAboveLines { return true }
            return lineLength == nil && sizes.reduce(0) { $0 + $1.characters } > characters * 5 / 4
        }
    }

    fileprivate struct Size {
        var characters: Int
        var height: Int
    }

    public static func head(_ text: String, _ limit: Limit, isMarkdown: Bool = true) -> String? {
        guard text.utf8.count > limit.characters / 2 || text.contains("\n") else { return nil }
        let lines = text.split(separator: "\n", omittingEmptySubsequences: false)
        let sizes = sizes(of: lines, limit, isMarkdown: isMarkdown)
        guard limit.isExceeded(by: sizes) else { return nil }
        var used = 0, kept = 0, height = 0, fence: CodeFence?, fenceStart = 0, blankOutside = 0
        for (line, size) in zip(lines, sizes) {
            if height + size.height > limit.lines || (limit.lineLength == nil && used + size.characters > limit.characters + 1) { break }
            used += size.characters
            height += size.height
            kept += 1
            if let open = fence {
                if open.closes(line) { fence = nil }
            } else if isMarkdown, let opened = CodeFence(line) {
                fence = opened
                fenceStart = kept - 1
            } else if line.allSatisfy(\.isWhitespace) {
                blankOutside = kept
            }
        }
        let cutsInLine = fence == nil && kept < lines.count && !(isMarkdown && CodeFence(lines[kept]) != nil)
        if cutsInLine, height <= limit.lines * 2 / 3, limit.lineLength != nil || kept == 0 {
            let room = limit.lineLength.map { (limit.lines - height) * $0 } ?? limit.characters
            return (lines[..<kept] + [words(of: lines[kept], within: room, isMarkdown: isMarkdown)]).joined(separator: "\n")
        }
        if let fence {
            let isEmpty = fenceStart == kept - 1
            if isEmpty || fenceStart > kept / 2 { kept = fenceStart } else { return lines[..<kept].joined(separator: "\n") + "\n" + fence.marks }
        } else if blankOutside > kept * 2 / 3 {
            kept = blankOutside
        }
        return lines[..<kept].joined(separator: "\n").trimmingCharacters(in: .newlines)
    }

    private static func sizes(of lines: [Substring], _ limit: Limit, isMarkdown: Bool) -> [Size] {
        var fence: CodeFence?
        return lines.map { line in
            if let open = fence {
                if open.closes(line) { fence = nil }
                return limit.size(of: line, isCode: true)
            }
            if isMarkdown { fence = CodeFence(line) }
            return limit.size(of: line, isCode: fence != nil)
        }
    }

    private static let nearSpace = 40

    private static func width(of character: Character) -> Int { character.standsAlone ? 2 : 1 }

    private static func width(of line: Substring) -> Int { line.reduce(0) { $0 + width(of: $1) } }

    private static func start(of line: Substring, within room: Int) -> Substring {
        var used = 0
        return line.prefix { character in
            used += width(of: character)
            return used <= room
        }
    }

    private static func ended(_ part: Substring) -> Substring {
        part[..<(part.lastIndex { !$0.isWhitespace }.map(part.index(after:)) ?? part.startIndex)] + "…"
    }

    private static func words(of line: Substring, within room: Int, isMarkdown: Bool) -> Substring {
        func whole(_ part: Substring) -> Substring { isMarkdown ? MarkdownEdge.whole(part) : part }
        let cut = whole(start(of: line, within: room))
        let endsAWord = cut.endIndex == line.endIndex || line[cut.endIndex].isWhitespace
        guard !endsAWord, let space = cut.suffix(nearSpace).lastIndex(of: " ") else { return ended(cut) }
        return ended(whole(cut[..<space]))
    }
}
