import AcornFixtures
import Foundation
import SwiftUI
import Testing
@testable import AcornKit
@testable import AcornUI

/// Selecting, renaming and moving files.
@MainActor
@Suite("Files in order")
struct FileTidyTests {
    private func file(_ path: String, dir: Bool = false) -> FileEntry {
        try! AcornJSON.decoder.decode(FileEntry.self, from: Data(#"{"name":"\#((path as NSString).lastPathComponent)","path":"\#(path)","isDir":\#(dir),"size":1}"#.utf8))
    }

    @Test func whatCanGoWhere() throws {
        let a = file("/a.txt"), docs = file("/docs", dir: true), inside = file("/docs/b.txt"), link = file("/shared", dir: true)
        let bot = FileRoot.bot("b1")
        #expect(FileTidy.movable([a, docs, inside, link], from: bot, to: "/docs", in: bot) == [a])
        #expect(FileTidy.movable([docs], from: bot, to: "/docs/deep", in: bot).isEmpty, "A folder does not go into itself")
        #expect(FileTidy.movable([docs, inside], from: bot, to: "/", in: .shared) == [docs, inside])
        #expect(try FileTidy.usable("  Plans 2027 ") == "Plans 2027")
        for bad in ["", " ", ".", "..", "a/b", "a\\b"] { #expect(throws: AcornError.self) { try FileTidy.usable(bad) } }
        #expect(FileTidy.zipName([a]) == "a" && FileTidy.zipName([docs]) == "docs" && FileTidy.zipName([a, docs]) == "Files")
    }

    @Test func selection() {
        let shown = ["/a", "/b", "/c", "/d"].map { file($0) }
        let tidy = FileTidy()
        tidy.isSelecting = true
        tidy.toggle(shown[1])
        tidy.extend(to: shown[3], in: shown)
        #expect(tidy.selected == ["/b", "/c", "/d"])
        #expect(tidy.targets(shown[2], in: shown).count == 3, "A row of the selection stands for all of it")
        #expect(tidy.targets(shown[0], in: shown) == [shown[0]])
        tidy.isSelecting = false
        #expect(tidy.selected.isEmpty)
    }

    @Test func asksBeforeItReplacesAndCanUndo() async throws {
        let server = ScriptedServer()
        server.on("POST /api/files/move", 409, #"{"error":{"code":"file_exists","message":"“a.txt” is already there."}}"#)
        server.on("POST /api/files/move", 200, #"{"moved":[{"from":"/a.txt","to":"/docs/a 2.txt"}]}"#)
        func asked() throws -> [String: Any] { try #require(try server.bodies.last.flatMap { try JSONSerialization.jsonObject(with: $0) as? [String: Any] }) }
        let store = AcornStore(account: Fixtures.account, transport: server)
        let app = AppModel(store: store)
        let tidy = FileTidy()
        let place = FileTidy.Place(root: .shared, path: "/", api: store.api, store: store, app: app) {}
        await tidy.move([file("/a.txt")], to: "/docs", place)
        let clash = try #require(tidy.clash)
        #expect(clash.what.moves == [FileMove(from: "/a.txt", to: "/docs/a.txt")])
        await tidy.answer(clash, .keep)
        #expect(try asked()["onTaken"] as? String == "keep")
        try await app.root.undo?.run?()
        #expect((try asked()["moves"] as? [[String: String]]) == [["from": "/docs/a 2.txt", "to": "/a.txt"]])
    }
}
