import AcornKit
import Foundation
import Testing
import WebKit
@testable import AcornUI

@MainActor
@Suite("Reading a thread")
struct ReadingUITests {
    private func item(_ id: String, _ seq: Int, _ kind: ItemKind) -> Item {
        Item(id: id, threadId: "t", seq: seq, kind: kind, author: Author(type: kind == .userMessage ? .user : .bot),
             createdAt: Date(timeIntervalSince1970: 1_800_000_000 + Double(seq)), status: .done, text: id)
    }

    private var talk: [Item] {
        [item("q1", 1, .userMessage), item("a1", 2, .assistantMessage), item("q2", 3, .userMessage), item("a2", 4, .assistantMessage), item("a3", 5, .assistantMessage)]
    }

    @Test func theLineStandsBeforeTheFirstNewMessage() {
        let ids = ThreadLayout.rows(for: talk, newAfter: 3).map(\.id)
        #expect(ids == ["q1", "a1", "q2", ThreadRow.newMessagesId, "a2", "a3"])
        #expect(!ThreadLayout.rows(for: talk, newAfter: 5).contains(.newMessages))
        #expect(!ThreadLayout.rows(for: talk).contains(.newMessages))
        #expect(!ThreadLayout.rows(for: Array(talk.dropFirst()), newAfter: 0).contains(.newMessages))
    }

    @Test func questionsBeforeAndAfter() {
        let rows = ThreadLayout.rows(for: talk)
        let place = ThreadPlace()
        #expect(place.next(-1, in: rows) == 2)
        place.question = "q2"
        #expect(place.next(1, in: rows) == nil)
        #expect(ThreadPlace().next(1, in: []) == nil)
    }

    @Test func mentionsAndFilesBecomeLinks() {
        let file = FoundFile(path: "a/b.md", root: "bot:x", file: FileEntry(name: "b.md", path: "a/b.md"))
        let abs = FoundFile(path: "/srv/c.txt", root: "shared", file: FileEntry(name: "c.txt", path: "c.txt"))
        let links = TextLinks(bots: ["ada": "id1"], files: ["a/b.md": file, "/srv/c.txt": abs])
        func linked(_ s: String) -> [String] {
            let a = links.apply(to: MarkdownCache.shared.attributed(s))
            return a.runs.filter { $0.link != nil }.map { String(a[$0.range].characters) }
        }
        #expect(linked("Ask @Ada, not x.y@ada or @adam") == ["@Ada"])
        #expect(linked("`a/b.md` and `a/c.md`") == ["a/b.md"])
        #expect(linked("in /srv/c.txt, not /srv/c.txt2") == ["/srv/c.txt"])
        #expect(linked("`@ada`") == [])
        func at(_ path: String) -> FoundFile { FoundFile(path: path, root: "shared", file: FileEntry(name: path, path: path)) }
        let alike = TextLinks(files: Dictionary(uniqueKeysWithValues: ["/srv/report", "/srv/report.md", "/a/b.md", "~/a/b.md"].map { ($0, at($0)) }))
        let text = alike.apply(to: MarkdownCache.shared.attributed("See /srv/report.md, /srv/report. Then ~/a/b.md and /a/b.md"))
        let opened = text.runs.compactMap { run in run.link.flatMap(FileLink.source).map { (String(text[run.range].characters), $0.source.path) } }
        #expect(opened.map(\.0) == ["/srv/report.md", "/srv/report", "~/a/b.md", "/a/b.md"])
        #expect(opened.allSatisfy { $0.0 == $0.1 })
        let back = FileLink.source(FileLink.url(file))
        #expect(back?.source == file.source && back?.isDir == false)
        #expect(FileLink.source(URL(string: "https://open?root=a&path=b")!) == nil)
        #expect(back?.line == nil)
        #expect(FileLink.source(FileLink.url(FoundFile(path: "a.go:7", root: file.root, file: file.file, line: 7)))?.line == 7)
    }

    @Test func mathAndTablesParse() {
        #expect(MarkdownParser.parse("a\n\n$$\nx\n$$\n\nb") == [.paragraph("a"), .math("x"), .paragraph("b")])
        #expect(MarkdownParser.parse("```math\ny\n```") == [.math("y")])
        guard case .table(_, _, let rows) = MarkdownParser.parse("|a|b|\n|-|-|\n|x\\|y|\\*z|").first else { Issue.record("no table"); return }
        #expect(rows == [["x|y", "\\*z"]])
    }

    @Test func aResultIsClosedOff() {
        let page = PageSandbox.wrap("<head></head><script>1</script>")
        #expect(page.contains("Content-Security-Policy"))
        #expect(page.contains("default-src 'none'"))
    }

    @Test func aDrawingIsMade() async throws {
        let drawings = Drawings(), look = Drawings.Look(.light)
        drawings.patience = .seconds(120)
        let math = try await drawings.draw(.math(#"\frac{1}{2}"#, block: true, size: 14, color: "#000000"), look).get()
        #expect(math.size.width > 4 && math.size.height > 10)
        for (name, text) in ["flow": "flowchart LR\n A-->B", "state": "stateDiagram-v2\n [*] --> On\n On --> [*]", "class": "classDiagram\n A <|-- B", "er": "erDiagram\n A ||--o{ B : has",
                             "gantt": "gantt\n dateFormat YYYY-MM-DD\n section S\n A :a1, 2026-01-01, 3d", "git": "gitGraph\n commit\n branch x\n commit", "time": "timeline\n 2026 : one : two",
                             "pie": "pie\n \"a\" : 1\n \"b\" : 2"] {
            let d = try? await drawings.draw(.mermaid(text), look).get()
            #expect((d?.size.width ?? 0) > 20, "\(name)")
        }
        await #expect(throws: (any Error).self) { try await drawings.draw(.mermaid("flowchart LR\n A[["), look).get() }
    }

    @Test func aHungPageDoesNotBlockTheNextOne() async {
        let look = Drawings.Look(.light)
        let hung = await Drawings.shared.draw(.html("<script>while(true){}</script>", width: 300), look)
        #expect((try? hung.get()) == nil)
        let next = await Drawings.shared.draw(.math("y^2", block: false, size: 14, color: "#000000"), look)
        #expect((try? next.get()) != nil)
    }

    @Test func anInterruptedDrawingIsNotKept() async {
        let drawings = Drawings(), look = Drawings.Look(.light)
        drawings.patience = .seconds(120)
        let job = Drawings.Job.html("<p>Hello</p>", width: 300)
        var result: Result<Drawing, DrawingError>?
        let work = Task { result = await drawings.draw(job, look) }
        while result == nil {
            drawings.drop()
            await Task.yield()
        }
        await work.value
        #expect(result == .failure(.interrupted) && drawings.cached(job, look) == nil)
        #expect((try? await drawings.draw(job, look).get()) != nil)
    }

    @Test func onlyAPassingFaultIsTriedAgain() {
        #expect(DrawingError(WKError(.javaScriptExceptionOccurred)) != .interrupted)
        #expect(DrawingError(WKError(.webContentProcessTerminated)) == .interrupted)
        #expect(DrawingError(DrawingError.source("Too long.")) == .source("Too long."))
    }

    @Test func aListOfThePanelShowsThreeThenTenThenLeadsOnAndNeverHidesOneRowAlone() {
        #expect(PanelListPlan(count: 3, isOpen: false).shown == 3 && !PanelListPlan(count: 3, isOpen: false).folds)
        #expect(PanelListPlan(count: 4, isOpen: false).shown == 4 && !PanelListPlan(count: 4, isOpen: false).folds)
        #expect(PanelListPlan(count: 5, isOpen: false).shown == 3 && PanelListPlan(count: 5, isOpen: false).more == 2)
        let seven = PanelListPlan(count: 7, isOpen: false)
        #expect(seven.shown == 3 && seven.folds && seven.more == 4 && !seven.leadsOn)
        #expect(PanelListPlan(count: 7, isOpen: true).shown == 7 && !PanelListPlan(count: 7, isOpen: true).leadsOn)
        let hundred = PanelListPlan(count: 100, isOpen: false)
        #expect(hundred.shown == 3 && hundred.more == 7 && !hundred.leadsOn)
        #expect(PanelListPlan(count: 100, isOpen: true).shown == 10 && PanelListPlan(count: 100, isOpen: true).leadsOn)
    }

    #if os(macOS)
    @Test func theRimOfTheSystemPaneIsCutOnTheSideOfThePage() {
        let pane = CGRect(x: 0, y: 0, width: 300, height: 700)
        #expect(SystemPaneRim.Probe.kept(of: pane, paneIsTrailing: true) == CGRect(x: 2, y: 0, width: 298, height: 700))
        #expect(SystemPaneRim.Probe.kept(of: pane, paneIsTrailing: false) == CGRect(x: 0, y: 0, width: 298, height: 700))
    }

    @Test func onlyAHandClosesThePanel() {
        #expect(!PanelEcho.isByHand(pressed: false, afterMouse: false, sinceChange: 60))
        #expect(!PanelEcho.isByHand(pressed: false, afterMouse: true, sinceChange: 0.1))
        #expect(PanelEcho.isByHand(pressed: true, afterMouse: false, sinceChange: 60))
        #expect(PanelEcho.isByHand(pressed: false, afterMouse: true, sinceChange: 60))
    }

    @Test func theSidebarFitsBesideThePageInANarrowWindow() {
        for window in stride(from: CGFloat(640), through: 1400, by: 10) {
            let widest = MacMainView.sidebarMaxWidth(window: window)
            #expect(widest >= MacMainView.sidebarMinWidth && widest <= 340)
            #expect(widest + MacMainView.sidebarMargin + MacMainView.pageMinWidth <= window)
        }
        #expect(MacMainView.sidebarMaxWidth(window: 1240) == 340)
    }
    #endif

    @Test func aCardOfRequestsDoesNotReadPastItsFirst() {
        #expect(ThreadRow.approvals([item("p1", 4, .approval), item("p2", 9, .approval)]).lastSeq == 4)
    }

    @Test func anAddressUnderALineIsACard() throws {
        let link = MarkdownBlock.link(try #require(LinkLine("https://go.dev")))
        #expect(MarkdownParser.parse("The site:\nhttps://go.dev\nMore words.") == [.paragraph("The site:"), link, .paragraph("More words.")])
        #expect(MarkdownParser.parse("- [ ] https://go.dev") == [.list(ordered: false, start: 0, items: [MarkdownListItem(checked: false, blocks: [link])])])
        #expect(MarkdownParser.parse("See https://go.dev\nMore.") == [.paragraph("See https://go.dev\nMore.")])
    }
}
