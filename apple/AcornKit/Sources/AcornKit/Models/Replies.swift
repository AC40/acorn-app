import Foundation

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
        if text.isEmpty, case .userMessage(let d) = item.payload, let a = d.attachments.first { text = String(localized: "Attachment: \(a.name)") }
        self.init(itemId: item.id, seq: item.seq, author: item.author, excerpt: text)
    }
}
