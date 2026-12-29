import Testing
import Foundation
@testable import AcornKit

@Suite("Words for realistic worst cases")
struct WordsTests {
    @Test func groupNamesFit() {
        #expect(BotGroup.defaultName(["Ana"]) == "Ana")
        #expect(BotGroup.defaultName(["Ana", "Ben", "Cy"]) == "Ana, Ben and Cy")
        #expect(BotGroup.defaultName(["Ana", "Ben", "Cy", "Di", "Eve"]) == "Ana, Ben, Cy and 2 more")
        #expect(BotGroup.defaultName(["Aleksandra Wiśniewska-Kowalczyk", "Christopher Montgomery-Featherstone III", "Bartholomew Fitzgerald"]) == "Aleksandra Wiśniewska-Kowalczyk and 2 more")
        #expect(BotGroup.defaultName([String(repeating: "x", count: 90), "Ben"]) == String(repeating: "x", count: 68) + "… and 1 more")
    }

    @Test func namesInASentence() {
        #expect(["Ana"].allOf == "Ana")
        #expect(["Ana", "Ben"].allOf == "Ana and Ben")
        #expect(["Ana", "Ben", "Cy"].allOf == "Ana, Ben, and Cy")
    }

    @Test func durations() {
        #expect(DurationWords.short(3.2) == "3.2s")
        #expect(DurationWords.short(42) == "42s")
        #expect(DurationWords.short(5) == "5s" && DurationWords.short(60) == "1m" && DurationWords.short(7200) == "2h")
        #expect(DurationWords.short(185) == "3m 5s")
        #expect(DurationWords.short(7500) == "2h 5m")
        #expect(DurationWords.short(77040 * 60) == "53d 12h")
    }

    @Test func rightToLeft() {
        #expect("نور الهدى".startsRightToLeft && "1. عقد".startsRightToLeft)
        #expect(!"Ana نور".startsRightToLeft && !"42".startsRightToLeft)
        #expect("Ana".isolated == "Ana" && "report.pdf".isolatedFileName == "report.pdf")
        #expect("نور".isolated == "\u{2068}نور\u{2069}")
        #expect("عقد.pdf".isolatedFileName == "\u{200E}\u{2068}عقد\u{2069}.pdf")
    }

    @Test func rawErrors() {
        #expect("401 Unauthorized: https://example.com/a?b=c".isRawError && "{\"error\":1}".isRawError)
        #expect(!"The key does not work.".isRawError)
    }

    @Test func technicalNames() {
        #expect(ToolTitle.display(title: "mcp__github__create_issue", server: nil, tool: nil) == .init(title: "Create issue", subtitle: "Github"))
        #expect(ToolTitle.display(title: "mcp__acorn__bot_chat_read", server: nil, tool: nil).title == "Read the chat of a bot")
        #expect(ToolTitle.display(title: "bot_chat_search", server: "acorn", tool: "bot_chat_search").title == "Search the chats of your bots")
        #expect(BrainNames.prettify("claude-opus-5-5") == "Claude Opus 5.5")
        #expect(BrainNames.prettify("gpt-5.2-codex") == "GPT 5.2 Codex")
        #expect(BrainNames.prettify("claude-haiku-4-5-20251001") == "Claude Haiku 4.5 20251001")
    }
}
