import SwiftUI

@MainActor
@Observable
final class DraftContext {
    private(set) var replyTo: ReplyRef?
    var quotes: [DraftQuote] = []
    var commentFocus: String?
    var isCommenting = false
    var editUnsent: String?
    var dropped: [NSItemProvider] = []
    var dropOnField = false
    var notice: String?
    private(set) var keyboard = 0

    func takeKeyboard() { keyboard += 1 }

    func reply(to item: Item) {
        guard item.isMessage else { return }
        replyTo = ReplyRef(item: item)
        takeKeyboard()
    }

    func cancelReply() { replyTo = nil }

    func quote(_ q: MessageQuote) {
        guard quotes.count < MessageQuote.max else {
            notice = String(localized: "At most \(MessageQuote.max) quotes fit in one message")
            return
        }
        guard !quotes.contains(where: { $0.quote.quote == q.quote && $0.quote.itemId == q.itemId && $0.quote.file == q.file }) else {
            takeKeyboard()
            return
        }
        let new = DraftQuote(q)
        quotes.append(new)
        if quotes.count > 1 { commentFocus = new.id } else { takeKeyboard() }
    }

    func comment(ofQuote id: String) -> Binding<String> {
        Binding(get: { self.quotes.first { $0.id == id }?.quote.comment ?? "" },
                set: { new in
                    guard let i = self.quotes.firstIndex(where: { $0.id == id }) else { return }
                    self.quotes[i].quote.comment = new.isEmpty ? nil : new
                })
    }

    func put(replyTo: ReplyRef?, quotes: [DraftQuote]) {
        self.replyTo = replyTo
        self.quotes = quotes
    }

    func clear() { put(replyTo: nil, quotes: []) }
}
