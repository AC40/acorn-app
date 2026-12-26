import SwiftUI
import Testing
@testable import AcornUI

@MainActor @Suite struct CodeHighlighterTests {
    private func comments(_ code: String, _ language: String) -> [String] {
        let a = CodeHighlighter.highlight(code, language: language)
        #expect(String(a.characters) == code)
        return a.runs.filter { $0.foregroundColor == AcornColor.inkTertiary }.map { String(a[$0.range].characters) }
    }

    /// A command on an approval card must not look half commented out.
    @Test func shellAddressesAreNotComments() {
        #expect(comments("curl https://example.com/a#b -o x", "sh").isEmpty)
        #expect(comments("ls # all files", "sh") == ["# all files"])
        #expect(comments("let a = 1 // one", "swift") == ["// one"])
    }

    @Test func sqlCommentsInAnyCase() {
        #expect(comments("select 1 -- one", "SQL") == ["-- one"])
    }

    /// An apostrophe in a log is no string, and a word of a sentence no keyword.
    @Test(arguments: ["text", "log", "diff", "", "no-such-language"])
    func wordsAreNotColored(_ language: String) {
        let words = "Don't do it in 3 // steps"
        #expect(CodeHighlighter.highlight(words, language: language) == AttributedString(words))
    }
}
