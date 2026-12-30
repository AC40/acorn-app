#if os(macOS)
import AppKit
import SwiftUI
import Testing
@testable import AcornUI

struct ComposerMeasureTests {
    private let font = NSFont.systemFont(ofSize: 14)

    private func field(maxLines: Int = 12) -> ComposerTextView {
        ComposerTextView(text: .constant(""), selection: .constant(NSRange()), editor: ComposerEditor(), font: font, maxLines: maxLines,
                         onKey: { _ in false }, onFiles: { _ in }, onImage: { _ in }, onLongText: { _ in })
    }

    private func composer(_ text: String) -> (NSScrollView, NSTextView) {
        let view = ComposerNSTextView(usingTextLayoutManager: false)
        view.frame = NSRect(x: 0, y: 0, width: 300, height: 100)
        view.textContainerInset = .zero
        view.textContainer?.lineFragmentPadding = 0
        view.layoutManager?.backgroundLayoutEnabled = false
        view.font = font
        view.string = text
        let scroll = NSScrollView(frame: NSRect(x: 0, y: 0, width: 300, height: 100))
        scroll.documentView = view
        return (scroll, view)
    }

    private func height(_ text: String, width: CGFloat = 300, maxLines: Int = 12) -> CGFloat {
        let (scroll, _) = composer(text)
        return field(maxLines: maxLines).fit(ProposedViewSize(width: width, height: nil), in: scroll, measure: ComposerMeasure())?.height ?? 0
    }

    private var line: CGFloat { ComposerMeasure().lineHeight(font) }

    @Test func anEmptyFieldIsOneLineHigh() {
        #expect(height("") == ceil(line))
    }

    @Test func eachNewLineAddsALine() {
        #expect(abs(height("a\nb\nc") - 3 * line) < 1)
    }

    @Test func aTrailingNewLineShowsTheEmptyLineBelow() {
        #expect(abs(height("a\n") - 2 * line) < 1)
    }

    @Test func longTextWrapsAtTheProposedWidth() {
        let text = String(repeating: "word ", count: 40)
        #expect(height(text, width: 80) > height(text, width: 2000))
        #expect(abs(height(text, width: 2000) - line) < 1)
    }

    @Test func theHeightStopsAtTheLineLimit() {
        let text = Array(repeating: "line", count: 30).joined(separator: "\n")
        #expect(height(text, maxLines: 4) == ceil(line * 4))
    }

    @Test func measuringNeverLaysOutTheFieldItself() throws {
        let (scroll, view) = composer("hello world")
        let manager = try #require(view.layoutManager)
        let container = try #require(view.textContainer)
        let size = container.size
        let storage = try #require(view.textStorage)
        let unlaid = manager.firstUnlaidCharacterIndex()
        storage.beginEditing()
        storage.deleteCharacters(in: NSRange(location: 10, length: 1))
        let fitted = field().fit(ProposedViewSize(width: 120, height: nil), in: scroll, measure: ComposerMeasure())
        #expect(manager.firstUnlaidCharacterIndex() == unlaid)
        #expect(container.size == size)
        storage.endEditing()
        #expect(fitted?.height == ceil(line))
    }

    @Test func aChangedTextIsMeasuredAgain() {
        let measure = ComposerMeasure()
        let first = measure.height(of: "a\nb", font: font, width: 200)
        #expect(measure.height(of: "a\nb", font: font, width: 200) == first)
        #expect(measure.height(of: "a", font: font, width: 200) < first)
    }
}
#endif
