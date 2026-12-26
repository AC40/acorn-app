import AcornFixtures
import AcornKit
import Foundation
import Testing
@testable import AcornUI

/// What happens to what the user typed into the tables of a page.
@Suite("Editing a page's table")
@MainActor
struct PageEditingTests {
    static let name = PageColumn(id: "cname", name: "Idea", type: .text), votes = PageColumn(id: "cvotes", name: "Votes", type: .number)

    /// One table with two rows. Each change gets an id: ch1, ch2, …
    actor Server: HTTPTransport {
        var undone: [String] = []
        private var rev = 1

        func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
            let path = request.url!.path
            if request.httpMethod != "GET" { rev += 1 }
            let table = #"{"id":"col1","pageId":"p1","name":"ideas","title":"Ideas","rev":\#(rev),"columns":[{"id":"cname","name":"Idea","type":"text"},{"id":"cvotes","name":"Votes","type":"number"}]}"#
            let rows = (1...2).map { #"{"id":"row\#($0)","version":\#(rev),"cells":{"cname":"Idea \#($0)","cvotes":3},"position":\#($0)}"# }.joined(separator: ",")
            let change = #"{"id":"ch\#(rev - 1)","rev":\#(rev),"kind":"update","summary":"x","createdAt":"2026-12-22T10:00:00Z"}"#
            var body = #"{"pageId":"p1","collection":\#(table),"change":\#(change),"rows":[]}"#
            if path.hasSuffix("/data") { body = #"{"collections":[\#(table)],"actions":[]}"# }
            if path.hasSuffix("/col1") { body = #"{"collection":\#(table),"rows":[\#(rows)]}"# }
            if path.hasSuffix("/undo") {
                let sent = try JSONSerialization.jsonObject(with: request.httpBody ?? Data()) as? [String: Any]
                undone.append(sent?["changeId"] as? String ?? "")
                try await Task.sleep(for: .milliseconds(60))
            }
            return (Data(body.utf8), HTTPURLResponse(url: request.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!)
        }
    }

    private func open(_ server: Server = Server()) async throws -> (PageDataContext, PageTableStore) {
        let context = PageDataContext(pageId: "p1", store: AcornStore(account: Fixtures.account, transport: server))
        await context.data.start()
        let table = try #require(context.data.table("ideas"))
        await table.load()
        return (context, table)
    }

    // MARK: A new row

    @Test func aRowIsChangedOnlyByTheUser() {
        var draft = DataRowDraft(preset: ["cvotes": 1])
        #expect(!draft.isChanged, "an untouched new row closes with a swipe")
        draft.type(Self.name, "", in: nil)
        #expect(!draft.isChanged, "the field got the keyboard, nothing more")
        draft.type(Self.name, "Tandem", in: nil)
        #expect(draft.isChanged && draft.cells([Self.name, Self.votes]) == ["cname": "Tandem", "cvotes": 1])
        var other = DataRowDraft(preset: [:])
        other.pick(Self.votes, 2, in: nil)
        #expect(other.isChanged)
    }

    @Test func aRowSavesOnlyWhatFits() {
        let row = PageDataRow(id: "r1", version: 1, cells: ["cname": "Tandem", "cvotes": 3], position: 1)
        var draft = DataRowDraft(preset: [:])
        #expect(draft.text(Self.votes, in: row) == "3")
        draft.type(Self.votes, "many", in: row)
        #expect(draft.cells([Self.name, Self.votes]) == nil && draft.problems["cvotes"] != nil)
        #expect(draft.text(Self.votes, in: row) == "many", "it stays to be corrected")
        draft.type(Self.votes, "4", in: row)
        #expect(draft.problems.isEmpty && draft.cells([Self.name, Self.votes]) == ["cvotes": 4])
        #expect(draft.seen == ["cvotes": 3])
    }

    // MARK: A cell

    @Test func textThatDoesNotFitKeepsItsCell() async throws {
        let (_, table) = try await open()
        let model = DataGridModel()
        #expect(model.commit(to: table), "nothing is typed: another cell may open")
        model.editing = .init(cell: .init(row: "row1", column: "cvotes"), text: "abc", seen: 3)
        #expect(!model.commit(to: table))
        #expect(model.editing?.text == "abc" && model.editing?.problem?.isEmpty == false)
        model.editing?.text = "7"
        #expect(model.commit(to: table))
        #expect(model.editing == nil && table.row("row1")?.cells["cvotes"] == 7)
    }

    @Test func theSelectionStopsAtTheEdge() {
        let model = DataGridModel(), rows = ["a", "b"], columns = ["x", "y"]
        #expect(model.move(.down, rows: rows, columns: columns) && model.selected == .init(row: "a", column: "x"))
        #expect(!model.move(.left, rows: rows, columns: columns))
        #expect(model.move(.right, rows: rows, columns: columns) && model.selected == .init(row: "a", column: "y"))
        #expect(!model.move(.right, rows: rows, columns: columns) && model.selected == .init(row: "a", column: "y"), "Tab goes on to what comes after the table")
        #expect(!DataGridModel().move(.down, rows: [], columns: columns))
    }

    // MARK: Undo

    @Test func aRedoAtOnceWaitsForTheUndo() async throws {
        let server = Server(), manager = UndoManager()
        let (context, table) = try await open(server)
        context.undoManager = manager
        table.edit("row1", ["cvotes": 9])
        await table.flush()
        manager.undo()
        manager.redo()
        for _ in 0..<100 where await server.undone.count < 2 { try await Task.sleep(for: .milliseconds(20)) }
        #expect(await server.undone == ["ch1", "ch2"], "the redo takes back the undo")
    }

    @Test func aClosedPageLeavesNothingToUndo() async throws {
        let manager = UndoManager()
        var page: (context: PageDataContext, table: PageTableStore)? = try await open()
        page?.context.undoManager = manager
        page?.table.edit("row1", ["cvotes": 9])
        await page?.table.flush()
        #expect(manager.canUndo)
        page?.context.data.stop()
        page = nil
        #expect(!manager.canUndo, "a command that does nothing would stand before the user's own")
    }
}

#if os(macOS)
@Suite("Saving a file")
struct FileSaveTests {
    @Test func theOldFileStaysWhenTheNewOneCannotBeWritten() async throws {
        let folder = FileManager.default.temporaryDirectory.appending(path: "acorn-save-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: folder) }
        let new = folder.appending(path: "new.txt"), place = folder.appending(path: "report.txt")
        try Data("new".utf8).write(to: new)
        try Data("old".utf8).write(to: place)
        await #expect(throws: (any Error).self) { try await FileExport.put(folder.appending(path: "gone.txt"), at: place) }
        #expect(try String(contentsOf: place, encoding: .utf8) == "old")
        try await FileExport.put(new, at: place)
        #expect(try String(contentsOf: place, encoding: .utf8) == "new")
        await #expect(throws: (any Error).self) { try await FileExport.put(new, at: folder.appending(path: "no/such/folder.txt")) }
    }
}
#endif
