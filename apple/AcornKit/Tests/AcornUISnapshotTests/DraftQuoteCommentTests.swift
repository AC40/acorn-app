#if os(macOS)
import SwiftUI
import Testing
@testable import AcornKit
@testable import AcornUI

@MainActor struct DraftQuoteCommentTests {
    private func lines(_ from: Int) -> MessageQuote {
        MessageQuote(file: QuotedFile(root: "shared", path: "/a.txt", fromLine: from, toLine: from), text: "line \(from)")
    }

    @Test func theCommentFieldWritesToItsOwnQuote() {
        let draft = DraftContext()
        draft.quote(lines(1))
        draft.quote(lines(2))
        let second = draft.comment(ofQuote: draft.quotes[1].id)
        second.wrappedValue = "why"
        #expect(draft.quotes.map(\.quote.comment) == [nil, "why"])
        draft.quotes.removeFirst()
        #expect(second.wrappedValue == "why")
        second.wrappedValue = ""
        #expect(draft.quotes.map(\.quote.comment) == [nil])
    }

    @Test func theCommentFieldOfARemovedQuoteIsEmptyAndWritesNothing() {
        let draft = DraftContext()
        draft.quote(lines(1))
        draft.quote(lines(2))
        let last = draft.comment(ofQuote: draft.quotes[1].id)
        last.wrappedValue = "abc"
        draft.quotes.removeLast()
        #expect(last.wrappedValue.isEmpty)
        last.wrappedValue = "late"
        #expect(draft.quotes.map(\.quote.comment) == [nil])
        draft.clear()
        #expect(last.wrappedValue.isEmpty)
    }
}
#endif
