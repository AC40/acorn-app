import Foundation

/// What the user is typing at the cursor that opens the suggestion menu.
public struct ComposerTrigger: Hashable, Sendable {
    public enum Kind: Hashable, Sendable {
        /// `/name` at the start of the message.
        case command
        /// `$name` anywhere a word starts.
        case skill
        /// `@name` anywhere a word starts.
        case mention
        /// `:name` anywhere a word starts: an emoji.
        case emoji
        /// The text after `/name ` at the start of the message.
        case argument(command: String)
    }

    public var kind: Kind
    /// The text typed after the trigger character, up to the cursor.
    public var query: String
    /// The part of the text that a choice replaces: from the trigger
    /// character (or the start of the argument) to the cursor.
    public var range: Range<String.Index>

    public init(kind: Kind, query: String, range: Range<String.Index>) {
        self.kind = kind
        self.query = query
        self.range = range
    }

    /// Names the trigger without its position in the text.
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

/// Parsing the message field: triggers at the cursor, leading slash
/// commands, mentions still in the text.
public enum ComposerTokens {
    /// The trigger under the cursor, or nil when the menu should stay closed.
    ///
    /// - `/` only at the start of the message (after leading spaces): a slash
    ///   anywhere else is a path or a fraction. A second `/` makes it a path.
    /// - `$` and `@` at the start or after a space; the query has no spaces.
    ///   `$5` (only digits) is money, not a skill.
    /// - `:` where a word starts, with two or more letters after it: `:)`,
    ///   `:D`, `10:30` and `https://` are not emoji names.
    /// - After `/name ` the rest of the first line is that command's argument.
    public static func trigger(in text: String, cursor: String.Index? = nil) -> ComposerTrigger? {
        let cursor = min(cursor ?? text.endIndex, text.endIndex)
        let before = text[..<cursor]

        // An argument of a leading command: "/model son|".
        let lead = before.drop { $0 == " " }
        if lead.first == "/", let space = lead.firstIndex(where: { $0 == " " }) {
            let name = String(lead[lead.index(after: lead.startIndex)..<space])
            let rest = lead[lead.index(after: space)...]
            guard isName(name), !rest.contains("\n") else { return nil }
            return ComposerTrigger(kind: .argument(command: name.lowercased()), query: String(rest), range: rest.startIndex..<cursor)
        }

        // The word that ends at the cursor.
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
            // Only the first word of the message is a command.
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

    /// A whole `:name:` just before the cursor, where a word starts, with
    /// the emoji it names.
    public static func finishedEmoji(in text: String, cursor: String.Index) -> (range: Range<String.Index>, emoji: String)? {
        let before = text[..<min(cursor, text.endIndex)]
        guard before.last == ":" else { return nil }
        let close = before.index(before: before.endIndex)
        guard let open = before[..<close].lastIndex(where: { !isEmojiName($0) }), before[open] == ":",
              open == text.startIndex || text[text.index(before: open)].isWhitespace,
              let emoji = EmojiNames.emoji(named: String(before[before.index(after: open)..<close])) else { return nil }
        return (open..<before.endIndex, emoji)
    }

    /// Letters, digits, `-`, `_`, `:` (agents name commands like `review:pr`).
    static func isName(_ s: some StringProtocol) -> Bool {
        !s.isEmpty && s.allSatisfy { $0.isLetter || $0.isNumber || "-_:.".contains($0) }
    }

    /// A message that starts with a slash command: its name (lowercased,
    /// without the slash) and the text after it. `/home/x` is a path.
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

    /// The mentions whose `@label` is still in the text, each once.
    public static func activeMentions(_ mentions: [Mention], in text: String) -> [Mention] {
        var seen = Set<String>()
        return mentions.filter { m in
            m.kind != .unknown && text.contains(m.token) && seen.insert("\(m.kind.rawValue)|\(m.id)").inserted
        }
    }

    /// The skill names invoked with `$name` in a text, as the server reads
    /// them: a `$` at the start or after a character that is not a letter,
    /// digit, `_` or `$`, then a name (lowercase letters, digits, hyphens).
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

/// Fuzzy matching for the suggestion menu: the start of the name first, then
/// the start of a word in it, then the letters in order.
public enum FuzzyMatch {
    /// Higher is better; nil when it does not match. An empty query matches everything.
    public static func score(_ query: String, _ candidate: String) -> Int? {
        let q = query.lowercased()
        let c = candidate.lowercased()
        if q.isEmpty { return 1 }
        if c == q { return 100 }
        if c.hasPrefix(q) { return 80 - min(c.count - q.count, 30) }
        let words = c.split(whereSeparator: { " -_./:".contains($0) })
        if words.contains(where: { $0.hasPrefix(q) }) { return 40 }
        if c.contains(q) { return 25 }
        // Letters in order, the first one at the start of a word.
        guard let first = q.first, words.contains(where: { $0.first == first }) else { return nil }
        var it = c[...]
        for ch in q {
            guard let i = it.firstIndex(of: ch) else { return nil }
            it = it[it.index(after: i)...]
        }
        return 10
    }

    /// The best score over several names of one thing (a name and a handle).
    public static func score(_ query: String, any candidates: [String]) -> Int? {
        candidates.compactMap { score(query, $0) }.max()
    }
}
