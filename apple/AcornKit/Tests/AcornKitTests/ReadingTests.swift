import Foundation
import Testing
@testable import AcornKit
import AcornFixtures

@Suite("Copy a table")
struct TableTextTests {
    @Test func markdownKeepsMarksAndEscapesBars() {
        let t = TableText.markdown(header: ["A", "B|C"], alignments: [.leading, .trailing], rows: [["**x**", "1\n2"]])
        #expect(t == "| A | B\\|C |\n| --- | ---: |\n| **x** | 1<br>2 |")
    }

    @Test func csvQuotes() {
        #expect(TableText.csv(header: ["a", "b"], rows: [["x,y", "say \"hi\""], ["1\n2", "=SUM(A1)"]])
            == "a,b\r\n\"x,y\",\"say \"\"hi\"\"\"\r\n\"1\n2\",=SUM(A1)")
    }

    @Test func aSpreadsheetGetsNoFormula() {
        #expect(TableText.inert("=HYPERLINK(\"http://x\")").hasPrefix("'="))
        #expect(TableText.inert("@SUM(A1)") == "'@SUM(A1)")
        #expect(TableText.inert("+cmd|' /C calc'!A0").hasPrefix("'+"))
        #expect(TableText.inert("-12.5 %") == "-12.5 %")
        #expect(TableText.inert("+3") == "+3")
        #expect(TableText.inert("plain") == "plain")
        #expect(TableText.spreadsheet(header: ["a", "b"], rows: [["1", "x\ty"]]) == "a\tb\n1\t\"x\ty\"")
    }
}

@Suite("File paths in an answer")
struct FilePathTests {
    @Test func findsWhatMayBeAPath() {
        let text = """
        See `reports/rain.md`, `notes.txt:12` and [the plan](plans/a%20b.md) in /srv/bot/home/x.csv. Also ~/docs/a.md
        Not `npm install`, `a = b`, `https://x.y/z` or [web](https://example.com/a.md).
        ```sh
        cat /etc/passwd
        ```
        """
        #expect(FilePaths.candidates(in: text) == ["reports/rain.md", "notes.txt:12", "plans/a b.md", "/srv/bot/home/x.csv", "~/docs/a.md"])
    }

    @Test func linkTargets() {
        #expect(FilePaths.linkPath("file:///a/b.md") == "/a/b.md")
        #expect(FilePaths.linkPath("a.go:12") == "a.go:12")
        #expect(FilePaths.linkPath("javascript:alert(1)") == nil)
        #expect(FilePaths.linkPath("mailto:a@b.c") == nil)
        #expect(FilePaths.linkPath("//evil.example/x") == nil)
        #expect(FilePaths.linkPath("#top") == nil)
    }

    @Test func thereIsALimit() {
        let many = (0..<500).map { "`a/\($0).md`" }.joined(separator: " ")
        #expect(FilePaths.candidates(in: many).count == FilePaths.most)
    }
}

@Suite("Inline chart")
struct InlineChartTests {
    @Test func readsHeaderOptionsAndGaps() throws {
        let c = try #require(InlineChart("type: line\ntitle: Rain\nunit: mm\nMonth, Lisbon, Porto\nJan, 11, \nFeb, x, 13"))
        #expect(c.kind == .line && c.title == "Rain" && c.unit == "mm" && c.axis == "Month")
        #expect(c.labels == ["Jan", "Feb"])
        #expect(c.series.map(\.name) == ["Lisbon", "Porto"])
        #expect(c.series[0].values == [11, nil])
        #expect(c.series[1].values == [nil, 13])
        #expect(c.table.rows == [["Jan", "11", ""], ["Feb", "", "13"]])
    }

    @Test func otherForms() throws {
        let t = try #require(InlineChart("| City | People |\n|---|---:|\n| A | 1,200 |\n| B | 90 % |"))
        #expect(t.series[0].values == [1200, 90])
        let bare = try #require(InlineChart("title: X\nA; 1\nB; 2"))
        #expect(bare.series[0].name == "X" && bare.labels == ["A", "B"])
        let quoted = try #require(InlineChart("Who, N\n\"Smith, J\", 3"))
        #expect(quoted.labels == ["Smith, J"])
    }

    @Test func yearsAsHeader() throws {
        let c = try #require(InlineChart("Quarter,2025,2026\nQ1,14,18\nQ2,2010,21"))
        #expect(c.axis == "Quarter" && c.labels == ["Q1", "Q2"])
        #expect(c.series.map(\.name) == ["2025", "2026"])
        #expect(InlineChart("Country,2025\nA,14\nB,9")?.labels == ["A", "B"])
        #expect(InlineChart("Jan,2000\nFeb,1500")?.labels == ["Jan", "Feb"])
        #expect(InlineChart("A,1990,2004,2005\nB,1991,2003,2009")?.labels == ["A", "B"])
    }

    @Test func whatIsNoChart() {
        #expect(InlineChart("") == nil)
        #expect(InlineChart("just words") == nil)
        #expect(InlineChart("A, B\nx, y") == nil)
        #expect(InlineChart("H, " + (0..<9).map { "s\($0)" }.joined(separator: ",") + "\na," + (0..<9).map(String.init).joined(separator: ",")) == nil)
        #expect(InlineChart((0..<300).map { "r\($0), 1" }.joined(separator: "\n")) == nil)
        #expect(InlineChart("A, nan\nB, inf") == nil)
    }

    @Test func pieNeedsParts() {
        #expect(InlineChart("type: pie\nA, 1\nB, 2")?.kind == .pie)
        #expect(InlineChart("type: pie\nA, 1\nB, -2")?.kind == .bar)
        #expect(InlineChart("type: pie\nn, x, y\nA, 1, 2")?.kind == .bar)
    }
}

@Suite("Math in text")
struct MathTextTests {
    private func tex(_ s: String) -> [String] { MathText.split(s).formulas.map(\.tex) }

    @Test func finds() {
        #expect(tex(#"For \(a^2\) and $x$ and $$y_1$$ and $\alpha + 1$."#) == ["a^2", "x", "y_1", #"\alpha + 1"#])
        #expect(MathText.split("a $x$ b").text == "a \(MathText.mark) b")
        #expect(MathText.split("a $x$ b").formulas[0].source == "$x$")
    }

    @Test func pricesAndCodeStay() {
        for s in ["It costs $5 and $10.", "$5-$10", "`$x$` and ``\\(a\\)``", "$HOME/$USER", "a \\$x\\$ b", "US$5 or US$6", "$ x $", "\\(open", "100$"] {
            #expect(tex(s) == [], "\(s)")
            #expect(MathText.split(s).text == s)
        }
    }

    @Test func blocks() {
        let one = ["$$x = 1$$", "after"]
        #expect(MathText.block(one[...], from: 0)?.tex == "x = 1")
        #expect(MathText.block(one[...], from: 0)?.next == 1)
        let more = ["\\[", "a", "b", "\\]"]
        #expect(MathText.block(more[...], from: 0)?.tex == "a\nb")
        #expect(MathText.block(["$$", "a"][...], from: 0) == nil)
        #expect(MathText.block(["$$a$$ is it"][...], from: 0) == nil)
    }
}

@Suite("Folded messages")
struct FoldedTextTests {
    private let limit = FoldedText.Limit(characters: 200, lines: 10)

    @Test func shortTextStays() {
        #expect(FoldedText.head("Hello", limit) == nil)
        #expect(FoldedText.head((1...12).map(String.init).joined(separator: "\n"), limit) == nil)
    }

    @Test func cutsAtALine() throws {
        let text = (1...40).map { "line \($0)" }.joined(separator: "\n")
        #expect(try #require(FoldedText.head(text, limit)).split(separator: "\n").count == 10)
    }

    @Test func aCodeBlockIsClosed() throws {
        let text = "Intro\n```\n" + (1...40).map(String.init).joined(separator: "\n") + "\n```"
        let head = try #require(FoldedText.head(text, limit))
        #expect(head.hasSuffix("\n```"))
        #expect(head.components(separatedBy: "```").count == 3)
    }

    @Test func aMessageFoldsAboveTwentyLinesAndShowsFourteen() throws {
        func text(_ lines: Int) -> String { (1...lines).map { "line \($0)" }.joined(separator: "\n") }
        #expect(FoldedText.head(text(20), .message) == nil)
        #expect(try #require(FoldedText.head(text(21), .message)) == text(14))
    }

    @Test func aLongParagraphCountsAsTheLinesItFills() throws {
        let length = try #require(FoldedText.Limit.message.lineLength), word = "word "
        #expect(FoldedText.head(String(repeating: word, count: 19 * length / 5), .message) == nil)
        let head = try #require(FoldedText.head(String(repeating: word, count: 30 * length / 5), .message))
        #expect(head.hasSuffix("word…") && head.count <= 14 * length + 1 && head.count > 13 * length)
    }

    @Test func aCutNeverShowsHalfALink() throws {
        let length = try #require(FoldedText.Limit.message.lineLength)
        let text = String(repeating: "word ", count: (14 * length - 20) / 5) + "[a long name of a link](https://example.com/page) " + String(repeating: "word ", count: 20 * length / 5)
        #expect(try #require(FoldedText.head(text, .message)).contains("[") == false)
    }

    @Test func aListMarkerWaitsForItsWords() {
        #expect(MarkdownEdge.whole("Text\n\n- ") == "Text\n\n")
        #expect(MarkdownEdge.whole("Text\n\n12. ") == "Text\n\n")
        #expect(MarkdownEdge.whole("Text\n- a") == "Text\n- a")
        #expect(MarkdownEdge.whole("In 2027") == "In 2027")
        #expect(MarkdownEdge.whole("list[3] = 4") == "list[3] = 4")
        #expect(MarkdownEdge.whole("`a[3` and more") == "`a[3` and more")
    }

    @Test func oneEndlessLine() throws {
        let head = try #require(FoldedText.head(String(repeating: "word ", count: 200), limit))
        #expect(head.hasSuffix("word…") && head.count <= 201)
    }

    @Test func aTextWithFewSpacesIsCutWhereTheRoomEnds() throws {
        let length = try #require(FoldedText.Limit.message.lineLength)
        let head = try #require(FoldedText.head("你好 " + String(repeating: "港の古い壁", count: 30 * length / 5), .message))
        #expect(head.count == 3 + (14 * length - 5) / 2 + 1)
    }

    @Test func wideCharactersFillALineTwiceAsFast() throws {
        let length = try #require(FoldedText.Limit.message.lineLength)
        #expect(FoldedText.head(String(repeating: "港", count: 20 * length / 2), .message) == nil)
        #expect(FoldedText.head(String(repeating: "港", count: 21 * length / 2), .message) != nil)
    }

    @Test func aLineOfCodeTakesOneLineHoweverLongItIs() throws {
        let code = "```\n" + String(repeating: "x", count: 5000) + "\n```"
        #expect(FoldedText.head("Look:\n" + code, .message) == nil)
        #expect(FoldedText.head("Look:\n" + code, .note) == nil)
        let more = (1...30).map { "line \($0)" }.joined(separator: "\n")
        #expect(try #require(FoldedText.head("Look:\n" + code + "\n" + more, .message)).contains(code))
    }

    @Test func aFoldNeverEndsWithAnEmptyCodeBlock() throws {
        let length = try #require(FoldedText.Limit.message.lineLength)
        let intro = String(repeating: "word ", count: 13 * length / 5)
        let head = try #require(FoldedText.head(intro + "\n```\n" + String(repeating: "code\n", count: 30) + "```", .message))
        #expect(!head.contains("```") && head.contains("word"))
    }

    @Test func aCutInsideTheNameOfALinkLeavesTheLinkOut() throws {
        let length = try #require(FoldedText.Limit.message.lineLength), link = "[the old archive](https://example.com/a)"
        let text = String(repeating: "x", count: 14 * length - link.count - 1) + " " + link + String(repeating: "y", count: 20 * length)
        #expect(try #require(FoldedText.head(text, .message)).hasSuffix("x…"))
        let spaced = String(repeating: "x", count: 14 * length - link.count - 1) + " " + link + " " + String(repeating: "word ", count: 4 * length)
        #expect(try #require(FoldedText.head(spaced, .message)).hasSuffix(link + "…"))
    }

    @Test func aPlainTextGetsNoMarkdown() throws {
        let mail = "Hello\n```\n" + (1...40).map { "line \($0)" }.joined(separator: "\n")
        #expect(try #require(FoldedText.head(mail, .message, isMarkdown: false)).hasSuffix("line 12"))
        #expect(try #require(FoldedText.head(mail, .message)).hasSuffix("\n```"))
    }

    @Test func aBracketThatNeverClosesHoldsBackLittle() {
        let start = "The interval [0, 1) "
        #expect(MarkdownEdge.whole(Substring(start)) == "The interval ")
        let more = start + String(repeating: "holds ", count: 12)
        #expect(MarkdownEdge.whole(Substring(more)) == more)
        #expect(MarkdownEdge.whole(Substring(more + "and [a name](https://exa")) == more + "and ")
    }
}

@Suite("Starter prompts")
struct StarterTests {
    @Test func fitTheRole() {
        #expect(Starters.prompts(name: "W", role: "Travel planner")[0].contains("trip"))
        #expect(Starters.prompts(name: "K", role: "Software developer")[0].contains("project"))
        #expect(Starters.prompts(name: "X", role: "").count == 3)
        #expect(Starters.prompts(name: "X", role: "Builds things") == Starters.prompts(name: "X", role: ""))
        for role in ["Writer and cook", "Data analyst", "Coach", "家庭"] { #expect(Set(Starters.prompts(name: "", role: role)).count == 3) }
    }
}

@Suite("Read position")
@MainActor
struct ReadPositionTests {
    private func item(_ seq: Int, _ kind: ItemKind, _ status: ItemStatus = .done) -> Item {
        Item(id: "r\(seq)", threadId: "tr", seq: seq, kind: kind, author: Author(type: kind == .userMessage ? .user : .bot), createdAt: Date(), status: status, text: "x")
    }

    @Test func theEndLeavesOutAnAnswerInTheMaking() {
        let store = Fixtures.store()
        let thread = ThreadStore(threadId: "tr", botId: "none", store: store)
        for i in [item(1, .userMessage), item(2, .assistantMessage), item(3, .userMessage)] { thread.upsert(i) }
        #expect(thread.endSeq == 3)
        thread.upsert(item(4, .assistantMessage, .streaming))
        #expect(thread.endSeq == 3)
        thread.upsert(item(4, .assistantMessage))
        #expect(thread.endSeq == 4)
    }
}

@Suite("One line for the bot list")
struct PreviewTextTests {
    @Test func drawnBlocksAreNamed() {
        #expect(PlainText.fromMarkdown("Here it is:\n```chart\ntype: bar\ntitle: Visitors\nJan, 3\n```\nBye") == "Here it is: Chart: Visitors Bye")
        #expect(PlainText.fromMarkdown("```mermaid\ngraph TD\nA-->B") == "Diagram")
        #expect(PlainText.fromMarkdown("~~~md\n```\n# x\n```\n~~~\n# Bye") == "# x Bye")
    }

    private struct FenceCases: Decodable {
        struct Opening: Decodable { var line, marks, info: String }
        struct Inside: Decodable { var open, line: String, closes: Bool }
        var opens: [Opening], text: [String], inside: [Inside]
    }

    @Test func codeFencesAreTheSameAsOnTheServer() throws {
        let cases = try ContractTests.file("code-fences", as: FenceCases.self)
        for c in cases.opens {
            let fence = CodeFence(c.line)
            #expect(fence?.marks == c.marks && fence?.info == c.info, "\(c.line)")
        }
        for line in cases.text { #expect(CodeFence(line) == nil, "\(line)") }
        for c in cases.inside { #expect(CodeFence(c.open)?.closes(c.line) == c.closes, "\(c.open) then \(c.line)") }
    }

    @Test func codeInOneLineOpensNoBlock() {
        #expect(PlainText.fromMarkdown("```ls -la```\n# Bye") == "ls -la Bye")
        #expect(FilePaths.candidates(in: "```ls -la```\nSee `notes/a.md`").contains("notes/a.md"))
        let text = "```ls -la```\n" + String(repeating: "word \n", count: 60)
        #expect(FoldedText.head(text, .message)?.hasSuffix("```") == false)
        #expect(PlainText.fromMarkdown("```html\n<b>x</b>\n```") == "HTML")
        #expect(PlainText.fromMarkdown("Run\n```sh\nls -l\n```") == "Run ls -l")
    }

    @Test func formulasReadAsText() {
        #expect(PlainText.fromMarkdown("So \\(a^2 + b^2 = c^2\\) holds") == "So a² + b² = c² holds")
        #expect(PlainText.fromMarkdown("$$x = \\frac{1}{2} \\pi$$") == "x = 1/2 π")
        #expect(PlainText.fromMarkdown("It costs $5 or $6") == "It costs $5 or $6")
    }
}

@Suite("The best match in a long text")
struct BestMatchTests {
    @Test func theLineWithAllWords() throws {
        let text = (1...230).map { "Point \($0) of the long report." }.joined(separator: "\n")
        let best = try #require(SearchQuery("Point 120 of").best(in: text))
        #expect(best.score == 3 && text[best.range.lowerBound...].hasPrefix("Point 120 of"))
        #expect(SearchQuery("report").best(in: text)?.score == 1)
        #expect(SearchQuery("absent").best(in: text) == nil)
    }
}
