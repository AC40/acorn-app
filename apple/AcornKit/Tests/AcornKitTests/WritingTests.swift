import Testing
import Foundation
@testable import AcornKit

@Suite("Writing helpers")
struct WritingTests {
    // MARK: Emoji

    @Test func everyEmojiLineIsRead() {
        #expect(EmojiNames.all.count > 1800)
        #expect(EmojiNames.all.allSatisfy { !$0.emoji.isEmpty && !$0.names.isEmpty })
        #expect(EmojiNames.emoji(named: "tada") == "🎉")
        #expect(EmojiNames.emoji(named: "+1") == "👍")
        #expect(EmojiNames.emoji(named: "nothing_like_it") == nil)
    }

    @Test func searchPutsWhatPeopleMeanFirst() {
        #expect(EmojiNames.search("smi").first?.emoji == "😄")
        #expect(EmojiNames.search("fire").first?.emoji == "🔥")
        #expect(EmojiNames.search("heart").first?.emoji == "❤️")
        #expect(EmojiNames.search("rocket").first?.emoji == "🚀")
        // By what it stands for, not only by name.
        #expect(EmojiNames.search("party").contains { $0.emoji == "🎉" })
        #expect(EmojiNames.search("zzqq").isEmpty)
        #expect(EmojiNames.search("a", limit: 5).count == 5)
    }

    @Test func colonOpensTheListOnlyForNames() {
        func kind(_ s: String) -> ComposerTrigger.Kind? { ComposerTokens.trigger(in: s)?.kind }
        #expect(kind(":smi") == .emoji)
        #expect(kind("nice :+1") == .emoji)
        for s in [":", ":)", ":D", ":s", "10:30", "https://a", "note:this", "::", ":30", "a :b c"] { #expect(kind(s) == nil, "\(s)") }
        let t = ComposerTokens.trigger(in: "hello :tad")
        #expect(t?.query == "tad")
    }

    @Test func aWholeNameBecomesTheEmoji() {
        func done(_ s: String) -> String? {
            ComposerTokens.finishedEmoji(in: s, cursor: s.endIndex).map { s.replacingCharacters(in: $0.range, with: $0.emoji) }
        }
        #expect(done("great :tada:") == "great 🎉")
        #expect(done(":+1:") == "👍")
        #expect(done("a:tada:") == nil)
        #expect(done("10:30:") == nil)
        #expect(done(":no_such:") == nil)
        #expect(done("plain") == nil)
    }

    // MARK: Long pastes

    @Test func longPastes() {
        #expect(!LongPaste.isLong(String(repeating: "a", count: 3999)))
        #expect(LongPaste.isLong(String(repeating: "a", count: 4000)))
        #expect(!LongPaste.isLong(String(repeating: "x\n", count: 78)))
        #expect(LongPaste.isLong(String(repeating: "x\n", count: 79)))
        #expect(LongPaste.name(taken: []) == "Pasted Text.txt")
        #expect(LongPaste.name(taken: ["Pasted Text.txt", "Pasted Text 2.txt"]) == "Pasted Text 3.txt")
    }

    @Test func longPasteIsFoundInTheMiddle() {
        let long = String(repeating: "line\n", count: 100)
        let edit = LongPaste.inserted("ab", "a" + long + "b")
        #expect(edit?.text == long)
        #expect(edit?.range.location == 1)
        #expect(LongPaste.inserted("a", "ab") == nil)
        #expect(LongPaste.inserted("", String(repeating: "word ", count: 50)) == nil)
    }

    // MARK: Lines of a file

    @Test func linesArePicked() {
        var s = LineSelection()
        s.start(4)
        s.extend(to: 2)
        #expect(s.range == 2...4)
        #expect(s.text(in: ["a", "b", "c", "d", "e"]) == "b\nc\nd")
        // Taps on a phone: first, last, and again.
        s = LineSelection()
        s.tap(3); #expect(s.range == 3...3)
        s.tap(6); #expect(s.range == 3...6)
        s.tap(5); #expect(s.range == 5...5)
        s.tap(5); #expect(s.range == nil)
        #expect(LineSelection(4...99).text(in: ["a", "b", "c", "d"]) == "d")
    }

    @Test func textFilesAreKnown() {
        #expect(TextFiles.isText(name: "main.go"))
        #expect(TextFiles.isText(name: "Makefile"))
        #expect(TextFiles.isText(name: "notes", mime: "text/plain; charset=utf-8"))
        #expect(!TextFiles.isText(name: "page.html", mime: "text/html"))
        #expect(!TextFiles.isText(name: "photo.png", mime: "image/png"))
        #expect(!TextFiles.isText(name: "huge.log", size: TextFiles.maxBytes + 1))
        #expect(TextFiles.lines(Data("a\r\nb\n".utf8)) == ["a", "b"])
        #expect(TextFiles.lines(Data([0x50, 0, 1])) == nil)
        #expect(TextFiles.lines(Data()) == [""])
        #expect(FileRoot(queryValue: "bot:x") == .bot("x"))
        #expect(FileRoot(queryValue: "bot:") == nil)
    }

    // MARK: Drafts

    @Test func whatADraftSays() {
        #expect(MessageDraft(text: "  \n").isEmpty)
        let ref = ReplyRef(itemId: "i", seq: 1, author: Author(type: .user), quote: "a part")
        var d = MessageDraft(quotes: [DraftQuote(MessageQuote(ref))])
        #expect(!d.isEmpty)
        #expect(!d.canSend, "A quote alone says nothing")
        d.quotes[0].quote.comment = "why?"
        #expect(d.canSend)
        #expect(d.summary == "why?")
        #expect(MessageDraft(files: [DraftFile(name: "a.txt", mimeType: "text/plain", size: 1)]).canSend)
    }
}

/// A background task takes only text: what the draft quotes goes into it.
@Test func aDraftSaysItsQuotesAsText() {
    var d = MessageDraft(text: "Do it")
    #expect(d.quotedText == "")
    var q = MessageQuote(file: QuotedFile(root: "shared", path: "/plan.txt", fromLine: 4, toLine: 5), text: "walk 4 km\nthen eat")
    q.comment = "too far"
    d.quotes = [DraftQuote(q)]
    #expect(d.quotedText == "\n\nplan.txt, lines 4–5:\n> walk 4 km\n> then eat\ntoo far")
}
