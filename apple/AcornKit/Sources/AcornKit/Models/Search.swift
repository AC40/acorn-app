import Foundation

// MARK: - Reactions

/// One emoji on an item, by the user or a bot.
public struct Reaction: Codable, Hashable, Sendable {
    public var emoji: String
    public var author: Author
    public var createdAt: Date?

    public init(emoji: String, author: Author, createdAt: Date? = nil) {
        self.emoji = emoji
        self.author = author
        self.createdAt = createdAt
    }
}

/// The reactions of one emoji on a message, as a chip shows them.
public struct ReactionGroup: Hashable, Identifiable, Sendable {
    public var emoji: String
    public var count: Int
    /// True when the user's own reaction is among them (the chip is marked
    /// and a tap takes it away).
    public var mine: Bool
    /// Names of the bots that reacted (for the tooltip).
    public var botNames: [String]
    public var id: String { emoji }
}

extension Item {
    /// Reactions grouped by emoji, in the order each emoji first came.
    public var reactionGroups: [ReactionGroup] {
        var groups: [ReactionGroup] = []
        for r in reactions {
            if let i = groups.firstIndex(where: { $0.emoji == r.emoji }) {
                groups[i].count += 1
                if r.author.type == .user { groups[i].mine = true }
                if r.author.type == .bot, let n = r.author.name { groups[i].botNames.append(n) }
            } else {
                groups.append(ReactionGroup(emoji: r.emoji, count: 1, mine: r.author.type == .user,
                                            botNames: r.author.type == .bot ? [r.author.name].compactMap { $0 } : []))
            }
        }
        return groups
    }

    /// True when the user has reacted with this emoji.
    public func hasUserReaction(_ emoji: String) -> Bool {
        reactions.contains { $0.emoji == emoji && $0.author.type == .user }
    }

    /// Items the user can reply to and react to.
    public var isMessage: Bool {
        switch kind {
        case .userMessage, .assistantMessage, .botMessage, .routineRun: return !id.hasPrefix("local-")
        default: return false
        }
    }

    /// The message this one answers, for a user message that is a reply.
    public var replyTo: ReplyRef? {
        if case .userMessage(let d) = payload { return d.replyTo }
        return nil
    }
}

/// The emoji offered first, in this order.
public enum QuickReactions {
    public static let emoji = ["👍", "❤️", "😂", "😮", "🙏", "👎"]
    /// More emoji for the full picker, by group.
    public static let more: [(name: String, emoji: [String])] = [
        ("Smileys", ["😀", "😄", "😁", "😅", "🤣", "🙂", "😉", "😊", "😍", "🥰", "😘", "😎", "🤩", "🥳", "🤔", "🤨", "😐", "😑", "🙄",
                     "😏", "😬", "😌", "😴", "🤯", "😳", "🥺", "😢", "😭", "😤", "😡", "🤬", "😱", "😨", "🤗", "🤭", "🫡", "🫠", "🤐", "😇", "🤓"]),
        ("Hands", ["👏", "🙌", "👌", "🤌", "✌️", "🤞", "🤝", "👊", "✊", "💪", "👋", "🫶", "☝️", "👆", "👇", "👈", "👉", "🖐️", "✍️", "🫰"]),
        ("Symbols", ["✅", "❌", "⚠️", "❓", "❗", "💯", "🔥", "✨", "⭐", "🎉", "🎯", "💡", "📌", "🚀", "⏳", "👀", "💬", "🧠", "💤", "🆗"]),
        ("Hearts", ["🧡", "💛", "💚", "💙", "💜", "🖤", "🤍", "💔", "❣️", "💕"]),
        ("Things", ["☕", "🍕", "🍺", "🎂", "🌱", "🌞", "🌧️", "⚡", "🏠", "💻", "📱", "📧", "📅", "💰", "🛠️", "🐛", "📦", "🔒", "🔑", "🎵"]),
    ]
}

// MARK: - Replies

/// The message a user message answers (`data.replyTo`).
public struct ReplyRef: Codable, Hashable, Sendable {
    public var itemId: String
    @Lenient public var seq: Int
    public var author: Author
    @Lenient public var excerpt: String
    /// The part of the message the user selected; nil when the reply is to
    /// all of it. `excerpt` is then the start of this part.
    public var quote: String?

    /// The longest part that can be quoted (the server cuts there too).
    public static let maxQuote = 4000

    public init(itemId: String, seq: Int, author: Author, excerpt: String, quote: String? = nil) {
        self.itemId = itemId
        self._seq = Lenient(wrappedValue: seq)
        self.author = author
        self._excerpt = Lenient(wrappedValue: excerpt)
        self.quote = quote
    }

    /// A reply to a part of a message.
    public init(itemId: String, seq: Int, author: Author, quote: String) {
        let part = quote.count > Self.maxQuote ? String(quote.prefix(Self.maxQuote - 1)) + "…" : quote
        self.init(itemId: itemId, seq: seq, author: author, excerpt: Self.start(of: part), quote: part)
    }

    /// The start of a text on one line.
    static func start(of text: String) -> String {
        let line = text.split(whereSeparator: \.isWhitespace).joined(separator: " ")
        return line.count > 200 ? String(line.prefix(200)) + "…" : line
    }

    /// The quote of an item, as the composer shows it before the server
    /// has made the real one.
    public init(item: Item, quote: String? = nil) {
        if let quote, !quote.isEmpty {
            self.init(itemId: item.id, seq: item.seq, author: item.author, quote: quote)
            return
        }
        var text = Self.start(of: item.text ?? "")
        if text.isEmpty, case .userMessage(let d) = item.payload, let a = d.attachments.first { text = "Attachment: \(a.name)" }
        self.init(itemId: item.id, seq: item.seq, author: item.author, excerpt: text)
    }
}

// MARK: - Search

/// A part of a text in UTF-16 code units.
public struct TextRange: Codable, Hashable, Sendable {
    public var start: Int
    public var length: Int
    public init(start: Int, length: Int) {
        self.start = start
        self.length = length
    }
}

/// One item found by `GET /api/search`.
public struct SearchHit: Codable, Hashable, Identifiable, Sendable {
    public var botId: String
    public var threadId: String
    public var itemId: String
    public var seq: Int
    public var kind: ItemKind
    public var author: Author
    @Lenient public var snippet: String
    @Lenient public var ranges: [TextRange]
    public var createdAt: Date
    /// Set for a hit in a group's thread.
    public var groupId: String?
    public var groupName: String?
    public var id: String { itemId }

    public init(botId: String, threadId: String, itemId: String, seq: Int, kind: ItemKind, author: Author, snippet: String,
                ranges: [TextRange], createdAt: Date, groupId: String? = nil, groupName: String? = nil) {
        self.groupId = groupId
        self.groupName = groupName
        self.botId = botId
        self.threadId = threadId
        self.itemId = itemId
        self.seq = seq
        self.kind = kind
        self.author = author
        self._snippet = Lenient(wrappedValue: snippet)
        self._ranges = Lenient(wrappedValue: ranges)
        self.createdAt = createdAt
    }

    /// The matched parts of the snippet as string ranges.
    public var snippetRanges: [Range<String.Index>] {
        let count = snippet.utf16.count
        return ranges.compactMap { r in
            guard r.start >= 0, r.length > 0, r.start + r.length <= count else { return nil }
            return String.Index(utf16Offset: r.start, in: snippet)..<String.Index(utf16Offset: r.start + r.length, in: snippet)
        }
    }
}

/// `GET /api/search` response.
public struct SearchPage: Codable, Hashable, Sendable {
    @Lenient public var hits: [SearchHit]
    @Lenient public var hasMore: Bool
    public init(hits: [SearchHit], hasMore: Bool) {
        self._hits = Lenient(wrappedValue: hits)
        self._hasMore = Lenient(wrappedValue: hasMore)
    }
}

/// What the user typed into a search field, read the way the server reads
/// it: words match as prefixes, "quoted text" is a phrase, -word excludes.
/// The apps use it to mark matches in loaded messages.
public struct SearchQuery: Hashable, Sendable {
    /// Lowercased words that must match at a word start (prefix).
    public var words: [String]
    /// Lowercased phrases that must match exactly (as words).
    public var phrases: [String]

    public init(_ text: String) {
        var words: [String] = []
        var phrases: [String] = []
        var rest = Substring(text)
        func parts(_ s: Substring) -> [String] {
            s.lowercased().split(whereSeparator: { !($0.isLetter || $0.isNumber) }).map(String.init)
        }
        while !rest.isEmpty {
            rest = rest.drop(while: \.isWhitespace)
            guard let first = rest.first else { break }
            var neg = false
            if first == "-", rest.count > 1, !(rest.dropFirst().first?.isWhitespace ?? true) {
                neg = true
                rest = rest.dropFirst()
            }
            if rest.first == "\"" {
                let body = rest.dropFirst()
                let end = body.firstIndex(of: "\"") ?? body.endIndex
                let p = parts(body[..<end])
                if !neg, !p.isEmpty { phrases.append(p.joined(separator: " ")) }
                rest = end < body.endIndex ? body[body.index(after: end)...] : ""
                continue
            }
            let end = rest.firstIndex(where: \.isWhitespace) ?? rest.endIndex
            let p = parts(rest[..<end])
            if !neg {
                if p.count == 1, p[0].count < 2, !(p[0].unicodeScalars.first.map { $0.properties.isIdeographic } ?? false) {
                    // single letters are ignored, as on the server
                } else if p.count == 1 {
                    words.append(p[0])
                } else if !p.isEmpty {
                    phrases.append(p.joined(separator: " "))
                }
            }
            rest = rest[end...]
        }
        self.words = words
        self.phrases = phrases
    }

    public var isEmpty: Bool { words.isEmpty && phrases.isEmpty }

    /// The match to show first in a long text: where most of the words stand
    /// close together. `score` is how many of them do.
    public func best(in text: String) -> (range: Range<String.Index>, score: Int)? {
        let all = matches(in: text)
        var best: (range: Range<String.Index>, score: Int)?, reach = 0
        let whole = words.count + phrases.count
        for (i, r) in all.enumerated() {
            let end = text.index(r.lowerBound, offsetBy: 80, limitedBy: text.endIndex) ?? text.endIndex
            let near = all[i...].prefix(while: { $0.lowerBound < end }).prefix(whole + 2)
            // The matches from here on, and nothing twice: "point 1 of point 2" is not better than "point 120 of".
            var seen: Set<String> = [], score = 0, last = r
            for m in near {
                guard seen.insert(text[m].lowercased()).inserted else { break }
                score += 1
                last = m
            }
            // As many words closer together are better: not the end of one line and the start of the next.
            let long = text.distance(from: r.lowerBound, to: last.lowerBound)
            if score > best?.score ?? 0 || (score == best?.score && long < reach) { (best, reach) = ((r, score), long) }
        }
        return best
    }

    /// Ranges of `text` to mark: every word that starts with a query word,
    /// and every run of words that equals a phrase. Case and accents are
    /// ignored.
    public func matches(in text: String) -> [Range<String.Index>] {
        guard !isEmpty else { return [] }
        // Word ranges of the text.
        var tokens: [(range: Range<String.Index>, folded: String)] = []
        var i = text.startIndex
        while i < text.endIndex {
            guard text[i].isLetter || text[i].isNumber else { i = text.index(after: i); continue }
            var j = i
            while j < text.endIndex, text[j].isLetter || text[j].isNumber { j = text.index(after: j) }
            tokens.append((i..<j, Self.fold(String(text[i..<j]))))
            i = j
        }
        var out: [Range<String.Index>] = []
        for t in tokens where words.contains(where: { t.folded.hasPrefix(Self.fold($0)) }) {
            out.append(t.range)
        }
        for phrase in phrases {
            let p = phrase.split(separator: " ").map { Self.fold(String($0)) }
            guard !p.isEmpty, tokens.count >= p.count else { continue }
            for s in 0...(tokens.count - p.count) where (0..<p.count).allSatisfy({ tokens[s + $0].folded == p[$0] }) {
                out.append(tokens[s].range.lowerBound..<tokens[s + p.count - 1].range.upperBound)
            }
        }
        return out.sorted { $0.lowerBound < $1.lowerBound }
    }

    /// True when the text has every word and phrase of the query.
    public func isMatched(by text: String) -> Bool {
        guard !isEmpty else { return false }
        let found = matches(in: text).map { Self.fold(String(text[$0])) }
        let wordsOK = words.allSatisfy { w in found.contains { $0.hasPrefix(Self.fold(w)) } }
        let phrasesOK = phrases.allSatisfy { p in found.contains(Self.fold(p)) }
        return wordsOK && phrasesOK
    }

    static func fold(_ s: String) -> String {
        s.folding(options: [.caseInsensitive, .diacriticInsensitive], locale: nil)
    }
}
