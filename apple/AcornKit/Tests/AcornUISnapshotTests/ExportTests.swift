import AcornFixtures
import Foundation
import PDFKit
import SwiftUI
import Testing
@testable import AcornKit
@testable import AcornUI

/// A chat as a file.
@MainActor
@Suite("Export of a chat")
struct ExportTests {
    private func chat(_ messages: Int) -> String {
        "# Chat with Pip\n\nWednesday, 23 December 2026\n" + (0..<messages).map { i in
            "\n**\(i % 2 == 0 ? "You" : "Pip")** · 15:04\n\nMessage number \(i).\n\nIt has a second paragraph.\n"
        }.joined()
    }

    @Test func partsKeepTheWriterWithTheWords() {
        let parts = ChatPDF.split(chat(3))
        #expect(parts.count == 4)
        #expect(parts[1] == "**You** · 15:04\n\nMessage number 0.\n\nIt has a second paragraph.")
        let long = "**Pip** · 15:05\n\n" + String(repeating: "word ", count: 400) + "\n\nEnd"
        #expect(ChatPDF.split(long).count == 2 && ChatPDF.split(long)[0].hasPrefix("**Pip** · 15:05\n\nword"))
        // Empty lines in code end nothing; long code gets pieces that are code.
        #expect(ChatPDF.split("```go\na\n\nb\n```\n\nx") == ["```go\na\n\nb\n```\n\nx"])
        let code = ChatPDF.split("```go\n" + (0..<100).map { "line \($0) " + String(repeating: "x", count: 20) }.joined(separator: "\n") + "\n```")
        #expect(code.count >= 2)
        for c in code { #expect(c.hasPrefix("```go\n") && c.hasSuffix("\n```")) }
        #expect(ChatPDF.split("1. one\n\n   more\n\n2. two") == ["1. one\n\n   more\n\n2. two"])
    }

    @Test func pdfHasPagesAndAllWords() async throws {
        let file = FileManager.default.temporaryDirectory.appendingPathComponent("acorn-export-\(UUID().uuidString).pdf")
        defer { try? FileManager.default.removeItem(at: file) }
        try await ChatPDF.write(chat(60), to: file, paper: CGSize(width: 612, height: 792))
        let pdf = try #require(PDFDocument(url: file))
        #expect(pdf.pageCount > 2 && pdf.pageCount < 15)
        #expect(pdf.page(at: 0)?.bounds(for: .mediaBox).size == CGSize(width: 612, height: 792))
        let text = pdf.string ?? ""
        for i in 0..<60 { #expect(text.contains("Message number \(i)."), "message \(i) is missing") }
    }

    /// What scrolls on the screen: a table, code with a long line, a wide table, a formula.
    static let everything: String = {
        let wide = "| " + (1...9).map { "Head\($0)" }.joined(separator: " | ") + " |\n|" + String(repeating: "---|", count: 9) + "\n| " + (1...9).map { "cell\($0)" }.joined(separator: " | ") + " |"
        return "Start\n\n| Fruit | Pieces |\n|---|---|\n| Cherry | 4711 |\n\n```sh\necho harbor " + (0..<30).map { "word\($0)" }.joined(separator: " ") + "\n```\n\n\(wide)\n\n$$\na^2 + b^2\n$$"
    }()

    /// `everything` on paper, also with a formula that a chat has drawn already.
    static func paper() async throws -> PDFDocument {
        _ = await Drawings.shared.draw(.math("a^2 + b^2", block: true, size: MarkdownText.message.points * 1.06, color: AcornColor.ink.hex(dark: false)), Drawings.Look(.light))
        let file = FileManager.default.temporaryDirectory.appendingPathComponent("acorn-export-\(UUID().uuidString).pdf")
        defer { try? FileManager.default.removeItem(at: file) }
        try await ChatPDF.write(everything, to: file, paper: CGSize(width: 595, height: 842))
        return try #require(PDFDocument(data: Data(contentsOf: file)))
    }

    /// What scrolls on the screen draws nothing in a PDF.
    @Test func paperHasTablesCodeAndFormulas() async throws {
        for pdf in [try await Self.paper(), try #require(PDFDocument(data: try PagePDF.markdown(Self.everything)))] {
            let words = pdf.string ?? ""
            for w in ["Fruit", "Pieces", "Cherry", "4711", "echo harbor", "word0", "word29", "Head1", "Head9", "cell9"] { #expect(words.contains(w), "\(w) is missing") }
            #expect(!words.contains("Copy"), "a button is on the paper")
        }
    }

    @Test func wholeDays() throws {
        var c = Calendar(identifier: .gregorian)
        c.timeZone = try #require(TimeZone(identifier: "Europe/Berlin"))
        let now = try Date("2026-12-24T15:00:00Z", strategy: .iso8601)
        let week = ExportChatSheet.options(.week, first: now, last: now, thinking: false, now: now, calendar: c)
        #expect(week.from == (try Date("2026-12-17T23:00:00Z", strategy: .iso8601)) && week.to == nil)
        let day = ExportChatSheet.options(.days, first: now, last: now, thinking: true, now: now, calendar: c)
        #expect(day.to?.timeIntervalSince(try #require(day.from)) == 86_400 && day.thinking)
        #expect(day.query.map(\.name) == ["from", "to", "thinking"])
        #expect(ExportChatSheet.options(.all, first: now, last: now, thinking: false).query.isEmpty)
    }

    @Test func theMenuOpensTheSheet() async {
        let app = await Stage.app()
        app.open(bot: "bot_pip")
        #expect(app.canPerform(.exportChat))
        #expect(app.perform(.exportChat, on: app.currentChat!) && app.exportingChat?.id == "bot_pip")
    }
}

@Suite("Pictures of the export", .pictures)
struct ExportPictures {
    @Test func sheet() async {
        let app = await Stage.app()
        await Snapshot.record("\(Snapshot.platform)-export-chat", size: Stage.sheet) {
            ExportChatSheet(chat: .bot(app.store!.bots[0])).environment(app.store!)
        }
    }

    @Test func paper() async throws {
        let page = try #require(try await ExportTests.paper().page(at: 0))
        let picture = page.thumbnail(of: CGSize(width: 1190, height: 1684), for: .mediaBox)
        #if os(macOS)
        let image = picture.cgImage(forProposedRect: nil, context: nil, hints: nil)
        #else
        let image = picture.cgImage
        #endif
        try Snapshot.save(try #require(image), as: "\(Snapshot.platform)-export-paper")
    }
}
