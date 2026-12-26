import Foundation

/// Which lines of a file a quote is.
public struct QuotedFile: Codable, Hashable, Sendable {
    /// `shared` or `bot:<id>`.
    public var root: String
    public var path: String
    @Lenient public var name: String
    /// Counted from 1.
    @Lenient public var fromLine: Int
    @Lenient public var toLine: Int

    public init(root: String, path: String, fromLine: Int, toLine: Int) {
        self.root = root
        self.path = path
        self._name = Lenient(wrappedValue: (path as NSString).lastPathComponent)
        self._fromLine = Lenient(wrappedValue: fromLine)
        self._toLine = Lenient(wrappedValue: max(fromLine, toLine))
    }

    /// "line 4" or "lines 4–9".
    public var lines: String { toLine <= fromLine ? String(localized: "line \(fromLine)") : String(localized: "lines \(fromLine)–\(toLine)") }
}

/// One passage a message quotes, with the user's comment on it: a part of a
/// message of the thread, or lines of a file.
public struct MessageQuote: Codable, Hashable, Sendable {
    @Lenient public var itemId: String
    @Lenient public var seq: Int
    public var author: Author?
    @Lenient public var excerpt: String
    @Lenient public var quote: String
    public var comment: String?
    public var file: QuotedFile?

    /// At most this many in one message (the server refuses more).
    public static let max = 20

    public init(_ ref: ReplyRef, comment: String? = nil) {
        self._itemId = Lenient(wrappedValue: ref.itemId)
        self._seq = Lenient(wrappedValue: ref.seq)
        self.author = ref.author
        self._excerpt = Lenient(wrappedValue: ref.excerpt)
        self._quote = Lenient(wrappedValue: ref.quote ?? ref.excerpt)
        self.comment = comment
    }

    public init(file: QuotedFile, text: String) {
        let part = text.count > ReplyRef.maxQuote ? String(text.prefix(ReplyRef.maxQuote - 1)) + "…" : text
        self._itemId = Lenient(wrappedValue: "")
        self._seq = Lenient(wrappedValue: 0)
        self._excerpt = Lenient(wrappedValue: ReplyRef.start(of: part))
        self._quote = Lenient(wrappedValue: part)
        self.file = file
    }

    public var hasComment: Bool { !(comment ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }

    /// The same passage as a plain reply, for one quote without a comment.
    public var reply: ReplyRef? {
        guard file == nil, !itemId.isEmpty, let author else { return nil }
        return ReplyRef(itemId: itemId, seq: seq, author: author, excerpt: excerpt, quote: quote)
    }
}

/// `quotes` of a new message.
public struct QuoteInput: Codable, Hashable, Sendable {
    public var itemId: String?
    public var file: QuotedFile?
    public var quote: String
    public var comment: String?
    public init(_ q: MessageQuote) {
        itemId = q.file == nil ? q.itemId : nil
        file = q.file
        quote = q.quote
        comment = q.hasComment ? q.comment?.trimmingCharacters(in: .whitespacesAndNewlines) : nil
    }
}

/// `POST /api/threads/{id}/suggestion`.
public struct MessageSuggestion: Codable, Hashable, Sendable {
    @Lenient public var itemId: String
    @Lenient public var text: String
    public init(itemId: String, text: String) {
        _itemId = Lenient(wrappedValue: itemId)
        _text = Lenient(wrappedValue: text)
    }
}
