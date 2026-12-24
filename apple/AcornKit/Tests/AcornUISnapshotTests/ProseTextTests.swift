#if os(macOS)
import AppKit
import AcornKit
import SwiftUI
import Testing
@testable import AcornUI

@MainActor
@Suite("Selecting and quoting")
struct ProseTextTests {
    func text(_ md: String) -> NSAttributedString {
        ProseBuilder.build(ProseContent(body: .blocks(MarkdownParser.parse(md))))
    }

    @Test func partsJoinProseAndKeepBlocksApart() {
        let parts = MarkdownBlock.parts(MarkdownParser.parse("One\n\n- a\n- b\n\n> said\n\n```sh\nls\n```\n\nTwo"))
        #expect(parts.count == 3)
        if case .prose(let b) = parts[0] { #expect(b.count == 3) } else { Issue.record("no prose first") }
        if case .block(.code) = parts[1] {} else { Issue.record("no code") }
        // A list with code in an item keeps its own layout.
        let mixed = MarkdownParser.parse("- a\n  ```\n  x\n  ```").contains { !$0.isProse }
        #expect(mixed)
    }

    @Test func quotedTextReadsAsTyped() {
        let s = text("# Title\n\nHello **bold** `code`\nsecond line\n\n3. three\n4. four\n   - nested\n\n- [x] done\n- [ ] open")
        #expect(ProseBuilder.plain(s) == "Title\nHello bold code\nsecond line\n3. three\n4. four\n- nested\n- [x] done\n- [ ] open")
        #expect(ProseBuilder.plain(NSAttributedString(string: " \n ")) == "")
    }

    @Test func stylesAndLinks() {
        let s = text("a **b** [c](https://example.com) `d`")
        func at(_ sub: String) -> [NSAttributedString.Key: Any] { s.attributes(at: (s.string as NSString).range(of: sub).location, effectiveRange: nil) }
        #expect((at("b")[.font] as? NSFont)?.fontDescriptor.symbolicTraits.contains(.bold) == true)
        #expect((at("c")[.link] as? URL)?.absoluteString == "https://example.com")
        #expect((at("d")[.font] as? NSFont)?.isFixedPitch == true)
    }

    @Test func selectionIsReportedOnceItIsMadeAndCleared() {
        let view = ProseTextView()
        var picks: [String?] = []
        view.onPick = { _, p in picks.append(p?.text) }
        view.show(ProseContent(body: .blocks(MarkdownParser.parse("First one.\n\n1. alpha\n2. beta"))))
        _ = view.size(width: 300)
        view.setSelectedRanges([NSValue(range: NSRange(location: 6, length: 3))], affinity: .downstream, stillSelecting: true)
        #expect(picks.isEmpty)
        let all = view.string as NSString
        let to = NSMaxRange(all.range(of: "alpha"))
        view.setSelectedRange(NSRange(location: 6, length: to - 6))
        #expect(picks == ["one.\n1. alpha"])
        // More text from the bot below keeps the selection.
        view.show(ProseContent(body: .blocks(MarkdownParser.parse("First one.\n\n1. alpha\n2. beta and more"))))
        #expect(view.selectedRange().length == to - 6)
        view.clearSelection()
        #expect(picks.count == 2 && picks.last! == nil)
    }

    @Test func heightFollowsTheWidth() {
        let view = ProseTextView()
        view.show(ProseContent(body: .blocks([.paragraph(String(repeating: "word ", count: 60))])))
        let wide = view.size(width: 600), narrow = view.size(width: 200)
        #expect(narrow.height > wide.height * 2)
        #expect(view.size(width: 600) == wide)
    }

    /// The selectable text takes the same room as the plain rendering, so a
    /// thread keeps its spacing.
    @Test(arguments: [
        "One short line",
        String(repeating: "Some words that wrap. ", count: 30),
        "Line one\nline two\n\nAnother paragraph with **bold** and `code`.",
        "# Title\n\nText\n\n## Second\n\nText",
        "- one\n- two\n  - nested\n- three\n\n1. first\n2. second",
        "> quoted words\n> more\n\nafter",
        "```sh\nls -la\ncd /tmp\n```",
    ])
    func sameHeightAsPlainRendering(_ md: String) {
        func height(_ source: QuoteSource?) -> CGFloat {
            let host = NSHostingView(rootView: MarkdownView(md).environment(\.quoteSource, source).frame(width: 560))
            host.layoutSubtreeIfNeeded()
            return host.fittingSize.height
        }
        let old = height(nil), new = height(QuoteSource(Item(id: "i", threadId: "t", seq: 1, kind: .assistantMessage, author: Author(type: .bot, id: "b"), createdAt: Date(), status: .done)))
        #expect(abs(old - new) <= max(4, old * 0.03), "plain \(old), selectable \(new)")
    }
}
#endif
