import Foundation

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

    static func fold(_ s: String) -> String {
        s.folding(options: [.caseInsensitive, .diacriticInsensitive], locale: nil)
    }
}
