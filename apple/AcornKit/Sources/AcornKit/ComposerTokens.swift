import Foundation

public struct ComposerTrigger: Hashable, Sendable {
    public enum Kind: Hashable, Sendable {
        case command
        case skill
        case mention
        case emoji
        case argument(command: String)
    }

    public var kind: Kind
    public var query: String
    public var range: Range<String.Index>

    public init(kind: Kind, query: String, range: Range<String.Index>) {
        self.kind = kind
        self.query = query
        self.range = range
    }

    public var key: String {
        switch kind {
        case .command: return "/"
        case .skill: return "$"
        case .mention: return "@"
        case .emoji: return ":"
        case .argument(let c): return "/" + c + " "
        }
    }
}

public enum ComposerTokens {
    public static func trigger(in text: String, cursor: String.Index? = nil) -> ComposerTrigger? {
        let cursor = min(cursor ?? text.endIndex, text.endIndex)
        let before = text[..<cursor]

        let lead = before.drop { $0 == " " }
        if lead.first == "/", let space = lead.firstIndex(where: { $0 == " " }) {
            let name = String(lead[lead.index(after: lead.startIndex)..<space])
            let rest = lead[lead.index(after: space)...]
            guard isName(name), !rest.contains("\n") else { return nil }
            return ComposerTrigger(kind: .argument(command: name.lowercased()), query: String(rest), range: rest.startIndex..<cursor)
        }

        var start = cursor
        while start > text.startIndex {
            let prev = text.index(before: start)
            if text[prev].isWhitespace { break }
            start = prev
        }
        guard start < cursor else { return nil }
        let word = text[start..<cursor]
        let query = String(word.dropFirst())
        switch word.first {
        case "/":
            guard text[..<start].allSatisfy({ $0 == " " }), !query.contains("/"), query.isEmpty || isName(query) else { return nil }
            return ComposerTrigger(kind: .command, query: query, range: start..<cursor)
        case "$":
            guard query.isEmpty || (isName(query) && !query.allSatisfy(\.isNumber)) else { return nil }
            return ComposerTrigger(kind: .skill, query: query, range: start..<cursor)
        case "@":
            guard query.allSatisfy({ $0.isLetter || $0.isNumber || "-_./".contains($0) }) else { return nil }
            return ComposerTrigger(kind: .mention, query: query, range: start..<cursor)
        case ":":
            guard query.count >= 2, query.contains(where: \.isLetter) || query.hasPrefix("+") || query.hasPrefix("-"), query.allSatisfy(isEmojiName) else { return nil }
            return ComposerTrigger(kind: .emoji, query: query, range: start..<cursor)
        default:
            return nil
        }
    }

    private static func isEmojiName(_ c: Character) -> Bool { c.isASCII && (c.isLetter || c.isNumber || "_+-".contains(c)) }

    public static func finishedEmoji(in text: String, cursor: String.Index) -> (range: Range<String.Index>, emoji: String)? {
        let before = text[..<min(cursor, text.endIndex)]
        guard before.last == ":" else { return nil }
        let close = before.index(before: before.endIndex)
        guard let open = before[..<close].lastIndex(where: { !isEmojiName($0) }), before[open] == ":",
              open == text.startIndex || text[text.index(before: open)].isWhitespace,
              let emoji = EmojiNames.emoji(named: String(before[before.index(after: open)..<close])) else { return nil }
        return (open..<before.endIndex, emoji)
    }

    static func isName(_ s: some StringProtocol) -> Bool {
        !s.isEmpty && s.allSatisfy { $0.isLetter || $0.isNumber || "-_:.".contains($0) }
    }

    public static func slashCommand(in text: String) -> (name: String, args: String)? {
        let t = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard t.first == "/" else { return nil }
        let body = t.dropFirst()
        let end = body.firstIndex(where: \.isWhitespace) ?? body.endIndex
        let name = body[..<end]
        guard isName(name), !name.contains("/") else { return nil }
        let args = body[end...].trimmingCharacters(in: .whitespacesAndNewlines)
        return (name.lowercased(), args)
    }

    public static func activeMentions(_ mentions: [Mention], in text: String) -> [Mention] {
        var seen = Set<String>()
        return mentions.filter { m in
            m.kind != .unknown && text.contains(m.token) && seen.insert("\(m.kind.rawValue)|\(m.id)").inserted
        }
    }

    public static func skillTokens(in text: String) -> [Range<String.Index>] {
        var out: [Range<String.Index>] = []
        var i = text.startIndex
        while i < text.endIndex {
            if text[i] == "$" {
                let ok = i == text.startIndex || { let p = text[text.index(before: i)]; return !(p.isLetter || p.isNumber || p == "_" || p == "$") }()
                var j = text.index(after: i)
                while j < text.endIndex, text[j].isASCII, text[j].isLowercase || text[j].isNumber || text[j] == "-" { j = text.index(after: j) }
                let name = text[text.index(after: i)..<j]
                if ok, !name.isEmpty, !name.allSatisfy(\.isNumber) {
                    out.append(i..<j)
                    i = j
                    continue
                }
            }
            i = text.index(after: i)
        }
        return out
    }
}

public enum FuzzyMatch {
    public static func score(_ query: String, _ candidate: String) -> Int? {
        let q = query.lowercased()
        let c = candidate.lowercased()
        if q.isEmpty { return 1 }
        if c == q { return 100 }
        if c.hasPrefix(q) { return 80 - min(c.count - q.count, 30) }
        let words = c.split(whereSeparator: { " -_./:".contains($0) })
        if words.contains(where: { $0.hasPrefix(q) }) { return 40 }
        if c.contains(q) { return 25 }
        guard let first = q.first, words.contains(where: { $0.first == first }) else { return nil }
        var it = c[...]
        for ch in q {
            guard let i = it.firstIndex(of: ch) else { return nil }
            it = it[it.index(after: i)...]
        }
        return 10
    }

    public static func score(_ query: String, any candidates: [String]) -> Int? {
        candidates.compactMap { score(query, $0) }.max()
    }
}
