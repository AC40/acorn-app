import SwiftUI

/// What the thread gives to the message field: whom the message answers, the
/// passages it quotes, files dropped on the thread.
@MainActor
@Observable
final class DraftContext {
    /// The quote above the message field.
    private(set) var replyTo: ReplyRef?
    /// Passages the message quotes, each with its comment.
    var quotes: [DraftQuote] = []
    /// The quote whose comment gets the keyboard next.
    var commentFocus: String?
    /// A quote's comment has the keyboard.
    var isCommenting = false
    /// The unsent message to take back into the field (its outbox id).
    var editUnsent: String?
    /// Files dropped on the thread, for the message field.
    var dropped: [NSItemProvider] = []
    /// Files are held over the message field, which takes drops itself.
    var dropOnField = false
    /// A short note for the bottom of the window.
    var notice: String?
    /// Counts up to put the keyboard in the message field (after "Reply").
    private(set) var keyboard = 0

    func takeKeyboard() { keyboard += 1 }

    func reply(to item: Item) {
        guard item.isMessage else { return }
        replyTo = ReplyRef(item: item)
        takeKeyboard()
    }

    func cancelReply() { replyTo = nil }

    /// Adds a passage to the message.
    func quote(_ q: MessageQuote) {
        guard quotes.count < MessageQuote.max else {
            notice = String(localized: "At most \(MessageQuote.max) quotes fit in one message")
            return
        }
        // The same part twice says nothing more.
        guard !quotes.contains(where: { $0.quote.quote == q.quote && $0.quote.itemId == q.itemId && $0.quote.file == q.file }) else {
            takeKeyboard()
            return
        }
        let new = DraftQuote(q)
        quotes.append(new)
        if quotes.count > 1 { commentFocus = new.id } else { takeKeyboard() }
    }

    /// A kept draft is in the field again.
    func put(replyTo: ReplyRef?, quotes: [DraftQuote]) {
        self.replyTo = replyTo
        self.quotes = quotes
    }

    func clear() { put(replyTo: nil, quotes: []) }
}
