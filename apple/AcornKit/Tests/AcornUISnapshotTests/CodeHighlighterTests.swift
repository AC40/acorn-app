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
}
