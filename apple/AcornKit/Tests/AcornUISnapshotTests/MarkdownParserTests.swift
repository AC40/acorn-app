import AcornKit
import Testing
@testable import AcornUI

/// What the text of a message becomes on screen.
@Suite("Markdown blocks")
struct MarkdownParserTests {
    private nonisolated static func list(_ items: String..., ordered: Bool = false, start: Int = 0) -> MarkdownBlock {
        .list(ordered: ordered, start: start, items: items.map { MarkdownListItem(checked: nil, blocks: [.paragraph($0)]) })
    }

    @Test(arguments: [
        ("One\ntwo\n\nThree", [.paragraph("One\ntwo"), .paragraph("Three")]),
        ("One\r\n\r\nTwo", [.paragraph("One"), .paragraph("Two")]),
        ("Before\n---\nAfter", [.paragraph("Before"), .rule, .paragraph("After")]),
        // Headings.
        ("# One\n###### Six\n####### Seven\n#tag", [.heading(level: 1, text: "One"), .heading(level: 6, text: "Six"), .paragraph("####### Seven\n#tag")]),
        ("## Closed ##", [.heading(level: 2, text: "Closed")]),
        ("## Getting started with C#", [.heading(level: 2, text: "Getting started with C#")]),
        ("# F# and C# #", [.heading(level: 1, text: "F# and C#")]),
        // Code.
        ("```swift\nlet a = 1\n\n\nlet b = 2\n```\nAfter", [.code(language: "swift", code: "let a = 1\n\n\nlet b = 2", closed: true), .paragraph("After")]),
        ("~~~\n```\n~~~", [.code(language: nil, code: "```", closed: true)]),
        ("````\n```\n````", [.code(language: nil, code: "```", closed: true)]),
        ("```sh\nls", [.code(language: "sh", code: "ls", closed: false)]),
        ("  ```\n  a\n    b\n  ```", [.code(language: nil, code: "a\n  b", closed: true)]),
        ("Run\n```ls -la```\nand look.", [.paragraph("Run\n```ls -la```\nand look.")]),
        // Lists.
        ("- a\n- b", [list("a", "b")]),
        ("3. three\n4) four", [list("three", "four", ordered: true, start: 3)]),
        ("- a\nstill a\n- b", [list("a\nstill a", "b")]),
        ("- a\n1. b", [list("a"), list("b", ordered: true, start: 1)]),
        ("- a\n\n- b\n\n\nAfter", [list("a", "b"), .paragraph("After")]),
        ("- a\n# Title", [list("a"), .heading(level: 1, text: "Title")]),
        ("- a\n  - b\n    - c\n- d", [.list(ordered: false, start: 0, items: [
            MarkdownListItem(checked: nil, blocks: [.paragraph("a"), .list(ordered: false, start: 0, items: [
                MarkdownListItem(checked: nil, blocks: [.paragraph("b"), list("c")]),
            ])]),
            MarkdownListItem(checked: nil, blocks: [.paragraph("d")]),
        ])]),
        ("- [ ] open\n- [x] done\n- [X] also\n- [y] no", [.list(ordered: false, start: 0, items: [
            MarkdownListItem(checked: false, blocks: [.paragraph("open")]), MarkdownListItem(checked: true, blocks: [.paragraph("done")]),
            MarkdownListItem(checked: true, blocks: [.paragraph("also")]), MarkdownListItem(checked: nil, blocks: [.paragraph("[y] no")]),
        ])]),
        // Quotes.
        ("> one\n>two\n>\n> - a\n\nAfter", [.quote([.paragraph("one\ntwo"), list("a")]), .paragraph("After")]),
        ("> a\n>> b", [.quote([.paragraph("a"), .quote([.paragraph("b")])])]),
        ("- a\n  > said\n- b", [.list(ordered: false, start: 0, items: [
            MarkdownListItem(checked: nil, blocks: [.paragraph("a"), .quote([.paragraph("said")])]), MarkdownListItem(checked: nil, blocks: [.paragraph("b")]),
        ])]),
        // Tables.
        ("| a | b | c |\n|:--|:-:|--:|\n| 1 |\n| 1 | 2 | 3 | 4 |\nAfter",
         [.table(header: ["a", "b", "c"], alignments: [.leading, .center, .trailing], rows: [["1", "", ""], ["1", "2", "3"]]), .paragraph("After")]),
        ("a | b\n-|-\n`x|y` | z", [.table(header: ["a", "b"], alignments: [.leading, .leading], rows: [["`x|y`", "z"]])]),
        ("a | b\nno table", [.paragraph("a | b\nno table")]),
    ] as [(String, [MarkdownBlock])])
    func blocks(_ text: String, _ expected: [MarkdownBlock]) {
        #expect(MarkdownParser.parse(text) == expected)
    }

    /// Two empty lines between functions are the norm in Python. The code
    /// stays whole, and so does what comes after it.
    @Test(arguments: [
        ("1. Do this:\n   ```python\n   def a(): pass\n\n\n   def b(): pass\n   ```\n2. Done\n\nThen go on.", "def a(): pass\n\n\ndef b(): pass"),
        ("1. ```python\n   # one\n   - two\n   ```\n2. Done\n\nThen go on.", "# one\n- two"),
        ("1. Do this:\n   ```\nnot indented\n1. x\n```\n2. Done\n\nThen go on.", "not indented\n1. x"),
    ])
    func codeInAListStaysWhole(_ text: String, _ code: String) throws {
        let blocks = MarkdownParser.parse(text)
        guard blocks.count == 2, case .list(true, 1, let items) = blocks[0], items.count == 2, case .code(_, let found, true) = items[0].blocks.last else {
            Issue.record("\(blocks)")
            return
        }
        #expect(found == code)
        #expect(items[1].blocks == [.paragraph("Done")])
        #expect(blocks[1] == .paragraph("Then go on."))
    }

    /// Drawn only once it is closed: until then the bot is still writing it.
    @Test func fencedBlocksThatAreDrawn() throws {
        let numbers = "A, 1\nB, 2"
        func one(_ language: String, _ code: String = "x", closed: Bool = true) -> MarkdownBlock? {
            let blocks = MarkdownParser.parse("```\(language)\n\(code)\n" + (closed ? "```" : ""))
            return blocks.count == 1 ? blocks[0] : nil
        }
        #expect(one("Mermaid") == .mermaid("x"))
        #expect(one("chart", numbers) == .chart(try #require(InlineChart(numbers)), source: numbers))
        #expect(one("chart", "no numbers") == .code(language: "chart", code: "no numbers", closed: true))
        #expect(one("html show") == .html("x"))
        #expect(one("html") == .code(language: "html", code: "x", closed: true))
        #expect(one("acorn") == .pageBlock("x"))
        #expect(one("mermaid", closed: false) == .code(language: "mermaid", code: "x\n", closed: false))
        #expect(one("html show", closed: false) == .code(language: "html", code: "x\n", closed: false))
    }

    @Test func codeInANestedListStaysWhole() {
        #expect(MarkdownParser.parse("- a\n  - ```\n    1\n\n\n    2\n    ```\n- b") == [.list(ordered: false, start: 0, items: [
            MarkdownListItem(checked: nil, blocks: [.paragraph("a"), .list(ordered: false, start: 0, items: [
                MarkdownListItem(checked: nil, blocks: [.code(language: nil, code: "1\n\n\n2", closed: true)]),
            ])]),
            MarkdownListItem(checked: nil, blocks: [.paragraph("b")]),
        ])])
    }

    /// Each level is a view in a view: without a limit such a line ends the app.
    @Test(arguments: [String(repeating: ">", count: 20_000), String(repeating: "- ", count: 20_000) + "x", String(repeating: "> 1. ", count: 5_000) + "x"])
    func nestingHasALimit(_ text: String) {
        func depth(_ blocks: [MarkdownBlock]) -> Int {
            blocks.map { block in
                switch block {
                case .quote(let inner): 1 + depth(inner)
                case .list(_, _, let items): 1 + (items.map { depth($0.blocks) }.max() ?? 0)
                default: 0
                }
            }.max() ?? 0
        }
        #expect((1...20).contains(depth(MarkdownParser.parse(text))))
    }
}
