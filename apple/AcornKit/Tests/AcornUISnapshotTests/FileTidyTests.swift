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

    /// Remembers what was asked, and says that a name is taken once.
    final class Server: HTTPTransport, @unchecked Sendable {
        var asked: [String] = []
        func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
            let url = request.url!
            func answer(_ s: String, _ status: Int = 200) -> (Data, HTTPURLResponse) {
                (Data(s.utf8), HTTPURLResponse(url: url, statusCode: status, httpVersion: nil, headerFields: nil)!)
            }
            switch url.path {
            case "/api/files/move":
                let body = String(decoding: request.httpBody ?? Data(), as: UTF8.self)
                asked.append(body)
                if asked.count == 1 {
                    return answer(#"{"error":{"code":"file_exists","message":"“a.txt” is already there."}}"#, 409)
                }
                return answer(#"{"moved":[{"from":"/a.txt","to":"/docs/a 2.txt"}]}"#)
            default: return try await FixtureTransport().send(request)
            }
        }
    }

    @Test func whatCanGoWhere() {
        let a = file("/a.txt"), docs = file("/docs", dir: true), inside = file("/docs/b.txt"), link = file("/shared", dir: true)
        let bot = FileRoot.bot("b1")
        #expect(FileTidy.movable([a, docs, inside, link], from: bot, to: "/docs", in: bot) == [a])
        #expect(FileTidy.movable([docs], from: bot, to: "/docs/deep", in: bot).isEmpty, "A folder does not go into itself")
        #expect(FileTidy.movable([docs, inside], from: bot, to: "/", in: .shared) == [docs, inside])
        #expect(FileTidy.usable("  Plans 2027 ") == "Plans 2027")
        for bad in ["", " ", ".", "..", "a/b", "a\\b"] { #expect(FileTidy.usable(bad) == nil) }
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
        let server = Server()
        let store = AcornStore(account: Fixtures.account, transport: server)
        let app = AppModel(store: store)
        let tidy = FileTidy()
        let place = FileTidy.Place(root: .shared, path: "/", api: store.api, store: store, app: app) {}
        tidy.move([file("/a.txt")], to: "/docs", place)
        for _ in 0..<200 where tidy.clash == nil { try await Task.sleep(for: .milliseconds(5)) }
        let clash = try #require(tidy.clash)
        #expect(clash.moves == [FileMove(from: "/a.txt", to: "/docs/a.txt")])
        tidy.answer(clash, .keep, place)
        for _ in 0..<200 where app.root.undo == nil { try await Task.sleep(for: .milliseconds(5)) }
        #expect(server.asked.last?.contains(#""onTaken":"keep""#) == true)
        try await app.root.undo?.run?()
        #expect(server.asked.last?.contains(#""from":"\/docs\/a 2.txt""#) == true || server.asked.last?.contains(#""from":"/docs/a 2.txt""#) == true)
    }
}
