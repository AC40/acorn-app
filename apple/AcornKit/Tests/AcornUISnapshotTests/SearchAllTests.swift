import AcornFixtures
import Foundation
import Testing
@testable import AcornKit
@testable import AcornUI

/// The search of ⌘K and of the iPhone's list.
@MainActor
@Suite("Search over everything")
struct SearchAllTests {
    /// Fixtures, with a server that finds things, or does not answer.
    struct Server: HTTPTransport {
        var offline = false
        var pages = 0
        /// As server 0.3.0: no search over memories, and none over the files of all bots.
        var isOlder = false
        func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
            let url = request.url!
            func answer(_ s: String) -> (Data, HTTPURLResponse) { (Data(s.utf8), HTTPURLResponse(url: url, statusCode: 200, httpVersion: nil, headerFields: nil)!) }
            let isSearch = url.path.hasSuffix("/search") || url.query()?.contains("q=") == true
            if offline, isSearch { throw URLError(.notConnectedToInternet) }
            switch url.path {
            case "/api/files/search" where isOlder:
                return (Data(#"{"error":{"code":"invalid_input","message":"Root must be \"shared\" or \"bot:<id>\"."}}"#.utf8), HTTPURLResponse(url: url, statusCode: 400, httpVersion: nil, headerFields: nil)!)
            case "/api/files/search":
                return answer(#"{"hits":[{"root":"shared","name":"budget.csv","path":"/money/budget.csv","isDir":false,"size":3,"modifiedAt":"2026-12-01T10:00:00Z","mimeType":"text/csv"}],"truncated":true}"#)
            case "/api/memories/search" where isOlder:
                return (Data(#"{"error":{"code":"not_found","message":"There is no such API endpoint."}}"#.utf8), HTTPURLResponse(url: url, statusCode: 404, httpVersion: nil, headerFields: nil)!)
            case "/api/memories/search":
                return answer(#"{"memories":[{"id":"mem_1","botId":"bot_pip","kind":"fact","content":"The budget is 40 €","pinned":false,"source":"bot","createdAt":"2026-12-01T10:00:00Z","updatedAt":"2026-12-01T10:00:00Z"}],"hasMore":false}"#)
            case "/api/search":
                return answer(#"{"hits":[{"botId":"bot_pip","threadId":"thr_pip","itemId":"it_9","seq":9,"kind":"user_message","author":{"type":"user"},"snippet":"the budget","ranges":[],"createdAt":"2026-12-01T10:00:00Z"}],"hasMore":false}"#)
            case "/api/pages":
                let list = (0..<pages).map { i in
                    #"{"id":"pg_\#(i)","botId":"bot_pip","name":"page-\#(i)","title":"\#(i == 7 ? "Budget 2027" : "Report number \(i) of the week")","format":"markdown","version":1,"createdAt":"2026-12-01T10:00:00Z","updatedAt":"2026-12-01T10:00:00Z"}"#
                }
                return answer("[" + list.joined(separator: ",") + "]")
            default: return try await FixtureTransport().send(request)
            }
        }
    }

    private func setUp(_ server: Server) async -> (AppModel, AcornStore, AppSearch) {
        let store = AcornStore(account: Fixtures.account, transport: server)
        await Fixtures.load(store, threadsFor: [])
        await store.meetings.load()
        return (AppModel(store: store), store, AppSearch())
    }

    private func palette(_ app: AppModel) -> [PaletteCommand] {
        [PaletteCommand(id: "files", title: "Files", icon: .symbol("folder", .red)) {},
         PaletteCommand(id: "usage", title: "Usage", icon: .symbol("chart.bar", .red), keywords: "cost budget") {}]
    }

    @Test func localFirstThenTheServerBelow() async {
        let (app, store, search) = await setUp(Server(pages: 20))
        search.find("budget", app: app, store: store, commands: palette(app))
        // The page is called that; the command only has it among its other words.
        #expect(search.groups.prefix(2).map(\.kind) == [.pages, .top])
        #expect(search.groups.first?.rows.map(\.title) == ["Budget 2027"])
        let before = search.groups.flatMap { $0.rows.map(\.id) }
        await search.ask(app: app, store: store) { palette(app) }
        let after = search.groups.flatMap { $0.rows.map(\.id) }
        #expect(Array(after.prefix(before.count)) == before, "What the server finds must not push the rows down")
        #expect(search.groups.suffix(3).map(\.kind) == [.files, .memories, .messages])
        #expect(search.groups.first { $0.kind == .files }?.hasMore == true)
        #expect(!search.searching && !search.isOffline)
    }

    @Test func showMoreShowsOneKind() async {
        let (app, store, search) = await setUp(Server(pages: 60))
        search.find("report", app: app, store: store, commands: palette(app))
        #expect(search.groups.first?.rows.count == 5 && search.groups.first?.hasMore == true)
        search.show(only: .pages)
        search.find("report", app: app, store: store, commands: palette(app))
        #expect(search.groups.map(\.kind) == [.pages])
        #expect(search.groups.first?.rows.count == 50)
        search.find("", app: app, store: store, commands: palette(app))
        #expect(search.groups.isEmpty)
        search.show(only: nil)
        search.find("", app: app, store: store, commands: palette(app))
        #expect(search.groups.first?.rows.count == 2)
    }

    @Test func whatIsOffIsNotFound() async throws {
        let (app, store, search) = await setUp(Server(pages: 20))
        let routine = try #require(store.routines.first), skill = try #require(store.skills.first)
        let meeting = try #require(store.meetings.meetings.first { !$0.title.isEmpty })
        func kinds(_ q: String) -> [SearchKind] {
            search.find("", app: app, store: store, commands: nil)
            search.find(q, app: app, store: store, commands: nil)
            return search.groups.map(\.kind)
        }
        #expect(kinds(routine.name).contains(.routines) && kinds(skill.name).contains(.skills) && kinds(meeting.title).contains(.meetings))
        store.featureStates = FeatureStates(off: ["pages", "routines", "skills", "meetings"])
        #expect(!kinds("Budget 2027").contains(.pages))
        #expect(!kinds(routine.name).contains(.routines) && !kinds(skill.name).contains(.skills) && !kinds(meeting.title).contains(.meetings))
    }

    @Test func offlineSaysSo() async {
        let (app, store, search) = await setUp(Server(offline: true, pages: 20))
        search.find("budget", app: app, store: store, commands: nil)
        await search.ask(app: app, store: store) { nil }
        #expect(search.isOffline && search.groups.map(\.kind).contains(.pages))
    }

    /// Nothing found and not asked are two things.
    @Test func whatTheServerCannotSearchIsSaidBesideWhatWasFound() async {
        let (app, store, search) = await setUp(Server(pages: 20, isOlder: true))
        search.find("budget", app: app, store: store, commands: nil)
        await search.ask(app: app, store: store) { nil }
        #expect(search.error == .olderServer && !search.isOffline)
        #expect(Set(search.groups.map(\.kind)).isSuperset(of: [.pages, .messages]))
    }

    @Test func aFoundFileOpensInItsFolder() async throws {
        let (app, store, search) = await setUp(Server())
        search.find("budget", app: app, store: store, commands: nil)
        await search.ask(app: app, store: store) { nil }
        let row = try #require(search.groups.first { $0.kind == .files }?.rows.first)
        #expect(row.subtitle == "Shared/money")
        row.run()
        #expect(app.filesTarget?.root == .shared && app.filesTarget?.path == "/money" && app.filesTarget?.open?.name == "budget.csv")
    }

    @Test func namesAreScored() {
        let index = NameIndex([("Quarterly budget", ""), ("Budget", ""), ("Überblick", ""), ("Rebudgeting", ""), ("Costs", "budget")])
        #expect(index.find("budget").map(\.at) == [1, 0, 3, 4])
        #expect(index.find("uber").map(\.at) == [2])
        #expect(index.find("budget quarterly").map(\.at) == [0])
        #expect(index.find("  ").isEmpty)
    }

    /// Each key press looks through all names again.
    @Test func eachKeyPressCostsNoMoreForEachName() {
        let names = (0..<1000).map { ("Weekly report number \($0) about sales in the north", "weekly-report-\($0)") }
        let few = NameIndex(Array(names.prefix(125))), many = NameIndex(names)
        func type(in index: NameIndex) { for q in ["s", "sa", "sal", "sale", "sales", "sales n", "sales no", "sales nor", "sales nort", "sales north"] { _ = index.find(q) } }
        #expect(many.find("sales north").count > 1)
        let short = fastest { type(in: few) }, long = fastest { type(in: many) }
        // 8 times the names. A step that looks at every other name takes 64 times as long.
        #expect(long < short * 24, "\(short) for 125 names, \(long) for 1000")
    }
}
