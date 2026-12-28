import Foundation

public struct ReplyRef: Codable, Hashable, Sendable {
    public var itemId: String
    @Lenient public var seq: Int
    public var author: Author
    @Lenient public var excerpt: String
    public var quote: String?

    public static let maxQuote = 4000

    public init(itemId: String, seq: Int, author: Author, excerpt: String, quote: String? = nil) {
        self.itemId = itemId
        self._seq = Lenient(wrappedValue: seq)
        self.author = author
        self._excerpt = Lenient(wrappedValue: excerpt)
        self.quote = quote
    }

    public init(itemId: String, seq: Int, author: Author, quote: String) {
        let part = quote.count > Self.maxQuote ? String(quote.prefix(Self.maxQuote - 1)) + "…" : quote
        self.init(itemId: itemId, seq: seq, author: author, excerpt: Self.start(of: part), quote: part)
    }

    static func start(of text: String) -> String {
        let line = text.split(whereSeparator: \.isWhitespace).joined(separator: " ")
        return line.count > 200 ? String(line.prefix(200)) + "…" : line
    }

    public init(item: Item, quote: String? = nil) {
        if let quote, !quote.isEmpty {
            self.init(itemId: item.id, seq: item.seq, author: item.author, quote: quote)
            return
        }
        var text = Self.start(of: item.text ?? "")
        if text.isEmpty, case .userMessage(let d) = item.payload, let a = d.attachments.first { text = String(localized: "Attachment: \(a.name)") }
        self.init(itemId: item.id, seq: item.seq, author: item.author, excerpt: text)
    }
}
