import SwiftUI
import Testing
@testable import AcornUI

@MainActor
@Suite("Calm answers")
struct CalmAnswerTests {
    @Test func linkLine() {
        let long = "https://app.t3.codes/threads/8b2129d2-98a5-45ad-8d68-d5c7060a289b/mcp%3Alaunch%3Afa936fed"
        let a = LinkLine("👉 " + long)
        #expect(a?.lead == "👉")
        #expect(a?.host == "app.t3.codes")
        #expect(a?.tail == "/threads/8b2129d2-98a5-45ad-8d68-d5c7060a289b/mcp:launch:fa936fed")
        #expect(LinkLine(long)?.lead == "")
        #expect(LinkLine("<\(long)>")?.url.absoluteString == long)
        #expect(LinkLine("[\(long)](\(long))") != nil)
        // A named link, words before the address, or a second line stay text.
        #expect(LinkLine("[the thread](\(long))") == nil)
        #expect(LinkLine("Open " + long) == nil)
        #expect(LinkLine(long + "\nmore") == nil)
        #expect(LinkLine("see `code`") == nil)
        #expect(LinkLine("ftp://example.com/x") == nil)
    }

    @Test func quotedCode() {
        #expect(MarkdownBlock.quotedCode([.paragraph("`git log --oneline`")]) == "git log --oneline")
        #expect(MarkdownBlock.quotedCode([.paragraph("A real quote with `code` in it")]) == nil)
        #expect(MarkdownBlock.quotedCode([.paragraph("`a` and `b`")]) == nil)
        #expect(MarkdownBlock.quotedCode([.paragraph("`x`"), .paragraph("`y`")]) == nil)
    }

    static let answer = """
    Started the thread on **`acorn`** (`home-server`) with `claude-opus-5-5`:

    👉 https://app.t3.codes/threads/8b2129d2-98a5-45ad-8d68-d5c7060a289b/mcp%3Alaunch%3Afa936fed4d93e33621f27f0c0143cc6943a9998777276f617c67c5a8c9e9e6c6

    ## Current status: waiting for your approval

    It located the native SwiftUI voice code (`apple/AcornModules/Sources/AcornVoice/*.swift` and `apple/Apps/Shared/VoiceIntegration.swift`) and paused on a permission prompt (since my MCP session is capped at `approval-required`, I can't approve commands for it):

    > `cd /home/sam/projects/acorn/apple && wc -l AcornModules/Sources/AcornVoice/*.swift Apps/Shared/VoiceIntegration.swift; git log --oneline -15 -- AcornModules/Sources/AcornVoice Apps/Shared/VoiceIntegration.swift Apps/iOS`

    Open the [link above](https://app.t3.codes) to approve it (or switch that thread to `full-access` to let it finish without stopping).

    > A real quote stays a quote.

    ```swift
    let x = "string" // comment
    func f() { return 42 }
    ```
    """

    @Test func answerInThemes() async {
        let saved = AcornTheme.current
        defer { AcornTheme.current = saved }
        for theme in AcornTheme.allCases {
            AcornTheme.current = theme
            await Snapshot.record("calm-answer-\(theme.rawValue)", size: CGSize(width: 700, height: 720)) {
                VStack(alignment: .leading, spacing: 14) {
                    Text("Try again").padding(.horizontal, 14).padding(.vertical, 9)
                        .background(AcornColor.userBubble, in: BubbleShape())
                        .frame(maxWidth: .infinity, alignment: .trailing)
                    MarkdownView(Self.answer)
                }
                .padding(22)
                .frame(maxHeight: .infinity, alignment: .top)
            }
        }
    }
}
