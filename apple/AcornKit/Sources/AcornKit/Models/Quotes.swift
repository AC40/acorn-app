import Foundation

public struct QuotedFile: Codable, Hashable, Sendable {
    public var root: String
    public var path: String
    @Lenient public var name: String
    @Lenient public var fromLine: Int
    @Lenient public var toLine: Int

    public init(root: String, path: String, fromLine: Int, toLine: Int) {
        self.root = root
        self.path = path
        self._name = Lenient(wrappedValue: (path as NSString).lastPathComponent)
        self._fromLine = Lenient(wrappedValue: fromLine)
        self._toLine = Lenient(wrappedValue: max(fromLine, toLine))
    }

    public var lines: String { toLine <= fromLine ? String(localized: "line \(fromLine)") : String(localized: "lines \(fromLine)–\(toLine)") }
}

public struct MessageQuote: Codable, Hashable, Sendable {
    @Lenient public var itemId: String
    @Lenient public var seq: Int
    public var author: Author?
    @Lenient public var excerpt: String
    @Lenient public var quote: String
    public var comment: String?
    public var file: QuotedFile?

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

    public var reply: ReplyRef? {
        guard file == nil, !itemId.isEmpty, let author else { return nil }
        return ReplyRef(itemId: itemId, seq: seq, author: author, excerpt: excerpt, quote: quote)
    }
}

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

public struct MessageSuggestion: Codable, Hashable, Sendable {
    @Lenient public var itemId: String
    @Lenient public var text: String
    public init(itemId: String, text: String) {
        _itemId = Lenient(wrappedValue: itemId)
        _text = Lenient(wrappedValue: text)
    }
}
