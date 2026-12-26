import AcornFixtures
import Foundation
import Testing
@testable import AcornKit
@testable import AcornUI

/// The folder, the search and the uploads of the Files page.
@MainActor
@Suite("Files page", .timeLimit(.minutes(1)))
struct FilesModelTests {
    /// Holds each answer until the test gives it, so that answers can come in any order.
    @MainActor final class HeldServer: HTTPTransport {
        private var waiting: [(call: String, answer: CheckedContinuation<String, Never>)] = []

        nonisolated func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
            let url = request.url!, query = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems ?? []
            let body = await hold(query.first { $0.name == "q" }?.value ?? query.first { $0.name == "path" }?.value ?? "")
            return (Data(body.utf8), HTTPURLResponse(url: url, statusCode: 200, httpVersion: nil, headerFields: nil)!)
        }

        private func hold(_ call: String) async -> String { await withCheckedContinuation { waiting.append((call, $0)) } }

        func asked(_ call: String) async throws { try await until("asked for \(call)") { waiting.contains { $0.call == call } } }

        func answer(_ call: String, _ body: String) {
            guard let i = waiting.firstIndex(where: { $0.call == call }) else { Issue.record("nobody asked for \(call)"); return }
            waiting.remove(at: i).answer.resume(returning: body)
        }
    }

    private static func json(_ paths: [String], dirs: Set<String> = []) -> String {
        "[" + paths.map { #"{"name":"\#(($0 as NSString).lastPathComponent)","path":"\#($0)","isDir":\#(dirs.contains($0)),"size":1}"# }.joined(separator: ",") + "]"
    }
    private static func hits(_ paths: [String]) -> String { #"{"hits":\#(json(paths))}"# }

    private func store(_ server: any HTTPTransport) -> AcornStore {
        AcornStore(account: ServerAccount(serverURL: URL(string: "http://files.example:7777")!, token: "t", deviceId: "d", serverName: "box"), transport: server)
    }

    @Test func anAnswerForTheFolderBeforeIsNotShown() async throws {
        let server = HeldServer(), api = store(server).api
        let files = FilesModel(.init(root: .shared, path: "/a"))
        let first = Task { await files.load(api) }
        try await server.asked("/a")
        files.folder.path = "/b"
        let second = Task { await files.load(api) }
        try await server.asked("/b")
        server.answer("/b", Self.json(["/b/new.txt", "/b/.hidden"]))
        await second.value
        server.answer("/a", Self.json(["/a/old.txt"]))
        await first.value
        #expect(files.files?.map(\.path) == ["/b/new.txt"])
        // Before the next folder has answered, the files of this one are not its files.
        files.folder.path = "/c"
        #expect(files.files == nil && files.isEmpty)
    }

    @Test func aFailedRefreshKeepsTheFiles() async {
        let server = ScriptedServer()
        server.on("GET /api/files", 200, Self.json(["/a.txt"]))
        server.on("GET /api/files", 500, #"{"error":{"code":"internal","message":"No."}}"#)
        server.on("GET /api/files", 200, "[]")
        let api = store(server).api, files = FilesModel(.init(root: .shared, path: "/"))
        await files.load(api)
        await files.load(api)
        #expect(files.files?.count == 1 && files.error?.message == "No.")
        await files.load(api)
        #expect(files.files == [] && files.error == nil, "An empty folder is not one that loads")
    }

    @Test func filesStandInTheChosenOrder() async {
        let server = ScriptedServer()
        server.on("GET /api/files", 200, Self.json(["/b.txt", "/a.png", "/z"], dirs: ["/z"]))
        let files = FilesModel(.init(root: .shared, path: "/"))
        await files.load(store(server).api)
        var listing = FileListing()
        #expect(files.shown(listing, nil).map(\.path) == ["/z", "/a.png", "/b.txt"])
        #expect(files.shown(listing, .images).map(\.path) == ["/z", "/a.png"])
        listing.reversed = true
        #expect(files.shown(listing, nil).map(\.path) == ["/z", "/b.txt", "/a.png"])
    }

    @Test func onlyTheLastSearchCounts() async throws {
        let server = HeldServer(), api = store(server).api
        let files = FilesModel(.init(root: .shared, path: "/"))
        let plan = FilesModel.Search(folder: files.folder, words: "plan", readsText: true)
        let trip = FilesModel.Search(folder: files.folder, words: "trip", readsText: true)
        let first = Task { await files.find(plan, api) }
        try await server.asked("plan")
        let second = Task { await files.find(trip, api) }
        try await server.asked("trip")
        server.answer("trip", Self.hits(["/trip.md"]))
        await second.value
        server.answer("plan", Self.hits(["/plan.md"]))
        await first.value
        let found = try #require(files.found(for: trip))
        #expect(found.search == trip)
        #expect(try found.answer.get().hits.map(\.id) == ["/trip.md"])
    }

    /// Choosing the place that is open already starts no search, so the results have to stay.
    @Test func resultsStayInTheirPlaceAndNotInAnother() async {
        let server = ScriptedServer()
        server.on("GET /api/files/search", 200, Self.hits(["/plan.md"]))
        let api = store(server).api, files = FilesModel(.init(root: .shared, path: "/"))
        var search = FilesModel.Search(folder: files.folder, words: "plan", readsText: true)
        await files.find(search, api)
        files.folder = .init(root: .shared, path: "/")
        #expect(files.found(for: search) != nil)
        search.words = "plans"
        #expect(files.found(for: search)?.search.words == "plan", "The last results stay while the next word is searched")
        search.folder.root = .bot("b1")
        #expect(files.found(for: search) == nil)
    }

    private func temporaryFiles(_ names: [String]) throws -> (URL, [URL]) {
        let folder = FileManager.default.temporaryDirectory.appendingPathComponent("acorn-files-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        let urls = names.map { folder.appendingPathComponent($0) }
        for u in urls { try Data("x".utf8).write(to: u) }
        return (folder, urls)
    }

    @Test func anUploadAsksBeforeItReplaces() async throws {
        let server = ScriptedServer(), store = store(server), files = FilesModel(.init(root: .shared, path: "/"))
        server.on("GET /api/files", 200, Self.json(["/A.txt"]))
        server.on("PUT /api/files/content", 200, "{}")
        let (folder, urls) = try temporaryFiles(["a.txt", "b.txt"])
        defer { try? FileManager.default.removeItem(at: folder) }
        await files.add(urls, store)
        let asking = try #require(files.asking)
        #expect(asking.taken == ["a.txt"] && !server.calls.contains("PUT /api/files/content"))
        files.dropQuestion()
        #expect(files.transfer == nil)
        await files.send(asking.withoutTaken, store)
        #expect(server.calls.filter { $0.hasPrefix("PUT") }.count == 1 && files.transfer == nil && store.lastError == nil)
    }

    @Test func someOfSeveralUploadsCanFail() async throws {
        let server = ScriptedServer(), store = store(server), files = FilesModel(.init(root: .shared, path: "/"))
        server.on("GET /api/files", 200, "[]")
        server.on("PUT /api/files/content", 500, #"{"error":{"code":"internal","message":"The disk is full."}}"#)
        server.on("PUT /api/files/content", 200, "{}")
        let (folder, urls) = try temporaryFiles(["a.txt", "b.txt"])
        defer { try? FileManager.default.removeItem(at: folder) }
        await files.add(urls, store)
        #expect(store.lastError?.code == "upload_failed" && store.lastError?.hint == "The disk is full.")
        #expect(server.calls.filter { $0.hasPrefix("PUT") }.count == 2, "The one after the failure goes, too")
    }

    // MARK: Putting in order

    private func entry(_ path: String, dir: Bool = false) throws -> FileEntry {
        try #require(AcornJSON.decoder.decode([FileEntry].self, from: Data(Self.json([path], dirs: dir ? [path] : []).utf8)).first)
    }

    @Test func aDeleteStopsAtTheFirstFailure() async throws {
        let server = ScriptedServer(), store = store(server), tidy = FileTidy()
        server.on("DELETE /api/files", 200, "{}")
        server.on("DELETE /api/files", 500, #"{"error":{"code":"internal","message":"No."}}"#)
        var reloads = 0
        let place = FileTidy.Place(root: .shared, path: "/", api: store.api, store: store) { reloads += 1 }
        let list = try ["/a", "/b", "/c"].map { try entry($0) }
        tidy.selectAll(list)
        await tidy.delete(list, place)
        #expect(server.calls.count == 2 && store.lastError?.message == "No.")
        #expect(tidy.isSelecting && reloads == 1, "What is left stays selected, and the list is read again")
    }

    @Test func aFolderIsDeletedOnlyWithAWarning() throws {
        let file = try entry("/a.txt"), folder = try entry("/docs", dir: true), link = try entry("/shared", dir: true)
        func warning(_ list: [FileEntry]) -> String { FileTidy.Deletion(files: list).warning }
        #expect(warning([file]) == "This can't be undone.")
        #expect(warning([folder]).contains("this folder") && warning([file, folder]).contains("the folders"))
        #expect(FileTidy.changeable([file, link], in: .bot("b1")) == [file], "The link to the shared folder stays")
        #expect(FileTidy.changeable([link], in: .shared) == [link])
    }

    @Test func aQuestionHangsOnTheRowItWasAskedAt() throws {
        let store = store(ScriptedServer()), tidy = FileTidy(), a = try entry("/a"), b = try entry("/b")
        let place = FileTidy.Place(root: .shared, path: "/", api: store.api, store: store) {}
        tidy.askDelete([a], at: a, place)
        #expect(tidy.asksDelete(at: a).wrappedValue && !tidy.asksDelete(at: b).wrappedValue && !tidy.asksDelete(at: nil).wrappedValue)
        tidy.askName(b, place)
        // The dialog of before closes late: the new question stays.
        tidy.asksDelete(at: a).wrappedValue = false
        #expect(tidy.naming?.what == .rename(b) && tidy.deleting == nil && tidy.name == "b")
        tidy.asks { $0.naming }.wrappedValue = false
        #expect(tidy.naming == nil)
    }

    @Test func aNameThatDoesNotWorkIsSaidAndNothingIsSent() async throws {
        let server = ScriptedServer(), store = store(server), tidy = FileTidy()
        let place = FileTidy.Place(root: .shared, path: "/docs", api: store.api, store: store) {}
        tidy.askFolder(place)
        tidy.name = "a/b"
        await tidy.saveName(try #require(tidy.naming))
        #expect(store.lastError?.message == "This name does not work." && server.calls.isEmpty)
        // The old name again is no change.
        tidy.askName(try entry("/docs/a"), place)
        await tidy.saveName(try #require(tidy.naming))
        #expect(server.calls.isEmpty)
        server.on("POST /api/files/folder", 200, #"{"name":"new","path":"/docs/new","isDir":true}"#)
        tidy.askFolder(place)
        tidy.name = " new "
        await tidy.saveName(try #require(tidy.naming))
        #expect(String(decoding: server.bodies.last ?? Data(), as: UTF8.self).replacing("\\/", with: "/") == #"{"path":"/docs/new"}"#)
    }

    /// The answer goes to the place the move was asked in, and Undo brings the files back there.
    @Test func aMoveToAnotherPlaceCanBeUndone() async throws {
        let server = ScriptedServer(), store = store(server), app = AppModel(store: store), tidy = FileTidy()
        server.on("POST /api/files/move", 409, #"{"error":{"code":"file_exists","message":"“a” is already there."}}"#)
        server.on("POST /api/files/move", 200, #"{"moved":[{"from":"/a","to":"/a 2"}]}"#)
        let place = FileTidy.Place(root: .bot("b1"), path: "/", api: store.api, store: store, app: app) {}
        await tidy.move([try entry("/a")], to: "/", in: .shared, place)
        await tidy.answer(try #require(tidy.clash), .keep)
        #expect(app.root.undo?.text == "Moved “a” to Shared")
        try await app.root.undo?.run?()
        let roots = server.requests.map { URLComponents(url: $0.url!, resolvingAgainstBaseURL: false)?.queryItems?.first { $0.name == "root" }?.value }
        #expect(roots == ["bot:b1", "bot:b1", "shared"])
        let last = String(decoding: server.bodies.last ?? Data(), as: UTF8.self)
        #expect(last.contains(#""toRoot":"bot:b1""#) && last.contains("a 2"))
    }

    #if os(macOS)
    @Test func draggedRowsBelongToTheirPlace() throws {
        let shown = [try entry("/AGENTS.md"), try entry("/b")]
        let dragged = DraggedFiles(root: FileRoot.bot("a").queryValue, paths: ["/AGENTS.md"])
        #expect(dragged.rows(in: shown, of: .bot("a")) == [shown[0]])
        #expect(dragged.rows(in: shown, of: .bot("b")).isEmpty, "Another bot has a file with the same name")
        #expect(dragged.text == "/AGENTS.md")
    }
    #endif
}
