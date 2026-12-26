import SwiftUI

extension Text {
    /// Bold, code and links in a text that is already in the right language: a
    /// hint, a footer, or words of the server or a bot. `LocalizedStringKey`
    /// draws them too, but it looks its text up first, and a text of a bot must
    /// not turn into another one.
    init(markdown text: String) {
        self.init((try? AttributedString(markdown: text, options: .init(interpretedSyntax: .inlineOnlyPreservingWhitespace))) ?? AttributedString(text))
    }
}
