import Testing
import Foundation
@testable import AcornKit

/// Text with a cursor: "|" marks it, "[" and "]" a selection.
private func split(_ marked: String) -> (String, NSRange) {
    var text = marked
    if let bar = text.firstIndex(of: "|") {
        let at = text.utf16.distance(from: text.startIndex, to: bar)
        text.remove(at: bar)
        return (text, NSRange(location: at, length: 0))
    }
    let open = text.firstIndex(of: "⟦")!
    let start = text.utf16.distance(from: text.startIndex, to: open)
    text.remove(at: open)
    let close = text.firstIndex(of: "⟧")!
    let end = text.utf16.distance(from: text.startIndex, to: close)
    text.remove(at: close)
    return (text, NSRange(location: start, length: end - start))
}

private func show(_ text: String, _ r: NSRange) -> String {
    let ns = text as NSString
    if r.length == 0 { return ns.replacingCharacters(in: r, with: "|") }
    let closed = ns.replacingCharacters(in: NSRange(location: NSMaxRange(r), length: 0), with: "⟧") as NSString
    return closed.replacingCharacters(in: NSRange(location: r.location, length: 0), with: "⟦")
}

private func run(_ marked: String, _ op: (String, NSRange) -> ComposerEdit?) -> String? {
    let (text, sel) = split(marked)
    guard let edit = op(text, sel) else { return nil }
    return show(edit.applied(to: text), edit.selection)
}

@Suite("Composer editing")
struct ComposerEditingTests {
    // MARK: New lines in lists

    @Test func numberedListContinues() {
        #expect(run("1. product recap w/tobi and luca|", ComposerEditing.newLine) == "1. product recap w/tobi and luca\n2. |")
        #expect(run("9) a|", ComposerEditing.newLine) == "9) a\n10) |")
    }

    @Test func bulletsAndTasksContinue() {
        #expect(run("- a|", ComposerEditing.newLine) == "- a\n- |")
        #expect(run("* a|", ComposerEditing.newLine) == "* a\n* |")
        #expect(run("  - nested|", ComposerEditing.newLine) == "  - nested\n  - |")
        #expect(run("- [x] done|", ComposerEditing.newLine) == "- [x] done\n- [ ] |")
    }

    @Test func splitsTheItemAtTheCursorAndRenumbers() {
        #expect(run("1. ab|cd\n2. next", ComposerEditing.newLine) == "1. ab\n2. |cd\n3. next")
    }

    @Test func emptyItemEndsTheList() {
        #expect(run("1. a\n2. |", ComposerEditing.newLine) == "1. a\n|")
        #expect(run("- a\n- |", ComposerEditing.newLine) == "- a\n|")
    }

    @Test func emptyNestedItemMovesUpALevel() {
        #expect(run("1. a\n   1. b\n   2. |", ComposerEditing.newLine) == "1. a\n   1. b\n2. |")
    }

    @Test func notAList() {
        #expect(run("hello|", ComposerEditing.newLine) == nil)
        #expect(run("-not a list|", ComposerEditing.newLine) == nil)
        #expect(run("2024. was a year|", ComposerEditing.newLine) != nil) // a number with a dot and a space is a list in Markdown
        #expect(run("|- a", ComposerEditing.newLine) == nil)               // cursor before the marker
        #expect(run("⟦- a⟧", ComposerEditing.newLine) == nil)
    }

    // MARK: Tab and Shift-Tab

    @Test func tabNestsUnderTheItemAbove() {
        #expect(run("- a\n- b|", ComposerEditing.indent) == "- a\n  - b|")
        #expect(run("1. a\n2. b|\n3. c", ComposerEditing.indent) == "1. a\n   1. b|\n2. c")
    }

    @Test func tabOnTheFirstItemChangesNothingButIsTaken() {
        let (text, sel) = split("- a|")
        let edit = ComposerEditing.indent(in: text, selection: sel)
        #expect(edit != nil)
        #expect(edit?.applied(to: text) == text)
    }

    @Test func shiftTabLiftsAndRenumbers() {
        #expect(run("1. a\n   1. b|\n2. c", ComposerEditing.outdent) == "1. a\n2. b|\n3. c")
        #expect(run("- a|", ComposerEditing.outdent).map { $0 } == "- a|")
    }

    @Test func tabOnSeveralSelectedItems() {
        #expect(run("1. a\n⟦2. b\n3. c⟧", ComposerEditing.indent) == "1. a\n⟦   1. b\n   2. c⟧")
        #expect(run("1. a\n⟦   1. b\n   2. c⟧", ComposerEditing.outdent) == "1. a\n⟦2. b\n3. c⟧")
    }

    @Test func tabOutsideAListIsNotTaken() {
        #expect(run("plain|", ComposerEditing.indent) == nil)
    }

    // MARK: Markdown wrapping

    @Test func wrapsAndUnwraps() {
        #expect(run("say ⟦hi⟧", { ComposerEditing.toggleWrap(in: $0, selection: $1, marker: "**") }) == "say **⟦hi⟧**")
        #expect(run("say **⟦hi⟧**", { ComposerEditing.toggleWrap(in: $0, selection: $1, marker: "**") }) == "say ⟦hi⟧")
        #expect(run("say ⟦**hi**⟧", { ComposerEditing.toggleWrap(in: $0, selection: $1, marker: "**") }) == "say ⟦hi⟧")
        #expect(run("x|", { ComposerEditing.toggleWrap(in: $0, selection: $1, marker: "`") }) == "x`|`")
        #expect(run("x`|`", { ComposerEditing.toggleWrap(in: $0, selection: $1, marker: "`") }) == "x|")
    }

    @Test func spacesStayOutsideTheMarkers() {
        #expect(run("⟦word ⟧next", { ComposerEditing.toggleWrap(in: $0, selection: $1, marker: "_") }) == "_⟦word⟧_ next")
    }

    @Test func typingAPairOverASelectionWraps() {
        #expect(run("call ⟦f⟧", { ComposerEditing.wrapSelection(in: $0, selection: $1, typed: "`") }) == "call `⟦f⟧`")
        #expect(run("⟦x⟧", { ComposerEditing.wrapSelection(in: $0, selection: $1, typed: "(") }) == "(⟦x⟧)")
        #expect(run("x|", { ComposerEditing.wrapSelection(in: $0, selection: $1, typed: "(") }) == nil)
        #expect(run("⟦x⟧", { ComposerEditing.wrapSelection(in: $0, selection: $1, typed: "a") }) == nil)
    }

    // MARK: Paste

    @Test func addressOverWordsMakesALink() {
        #expect(run("see ⟦the docs⟧", { ComposerEditing.pasteLink(in: $0, selection: $1, pasted: "https://example.com/a?b=1") })
                == "see [the docs](https://example.com/a?b=1)|")
        #expect(run("see |", { ComposerEditing.pasteLink(in: $0, selection: $1, pasted: "https://example.com") }) == nil)
        #expect(run("⟦words⟧", { ComposerEditing.pasteLink(in: $0, selection: $1, pasted: "not a link") }) == nil)
        #expect(run("⟦https://old.example⟧", { ComposerEditing.pasteLink(in: $0, selection: $1, pasted: "https://new.example") }) == nil)
    }

    // MARK: Edits

    @Test func smallestEditKeepsEmojiWhole() {
        let e = ComposerEdit.between("a 👍 b", "a 👎 b", selection: NSRange())
        #expect(e.applied(to: "a 👍 b") == "a 👎 b")
        #expect(e.range.length == 2)
        let same = ComposerEdit.between("abc", "abc", selection: NSRange())
        #expect(same.range.length == 0 && same.text.isEmpty)
    }
}
