import Foundation
import Testing
@testable import AcornKit
import AcornFixtures

actor FakeDataServer: HTTPTransport {
    var tables: [PageCollection]
    var rows: [String: [PageDataRow]]
    var cellVersions: [String: Int] = [:]
    var paths: [String] = []
    var sent: [String] = []
    var delay: Duration = .zero
    var offline = false
    var changes = 0
    var actions = "[]"

    init(tables: [PageCollection], rows: [String: [PageDataRow]]) {
        self.tables = tables
        self.rows = rows
    }

    func set(delay: Duration = .zero, offline: Bool = false) { (self.delay, self.offline) = (delay, offline) }
    func set(actions: String) { self.actions = actions }

    private var isHeld = false
    private var held: [CheckedContinuation<Void, Never>] = []

    func hold() { isHeld = true }

    func letGo() {
        isHeld = false
        held.forEach { $0.resume() }
        held = []
    }

    func bot(_ table: String, _ row: String, _ column: String, _ value: JSONValue?) -> PageDataEvent {
        let t = tables.firstIndex { $0.name == table }!
        let r = rows[tables[t].id]!.firstIndex { $0.id == row }!
        rows[tables[t].id]![r].cells[column] = value
        rows[tables[t].id]![r].updatedBy = Author(type: .bot, id: "b1", name: "Ada")
        return bump(t, [r])
    }

    private func bump(_ t: Int, _ changed: [Int], removed: [String] = []) -> PageDataEvent {
        tables[t].rev += 1
        changes += 1
        let id = tables[t].id
        for i in changed { rows[id]![i].version += 1 }
        let change = try! AcornJSON.decoder.decode(PageDataChange.self, from: Data(#"{"id":"ch\#(changes)","rev":\#(tables[t].rev),"kind":"update","summary":"x","createdAt":"2026-12-22T10:00:00Z"}"#.utf8))
        return PageDataEvent(pageId: "p1", collection: tables[t], change: change, rows: changed.map { rows[id]![$0] }, removed: removed)
    }

    private func fail(_ code: String, _ status: Int) -> (Data, Int) { (Data(#"{"error":{"code":"\#(code)","message":"\#(code)"}}"#.utf8), status) }

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        let path = request.url!.path, method = request.httpMethod!
        paths.append(method + " " + path)
        if let b = request.httpBody { sent.append(String(decoding: b, as: UTF8.self)) }
        if isHeld { await withCheckedContinuation { held.append($0) } }
        if delay != .zero { try await Task.sleep(for: delay) }
        if offline { throw URLError(.notConnectedToInternet) }
        let (data, status) = try answer(path.split(separator: "/").map(String.init), method, request.httpBody ?? Data())
        return (data, HTTPURLResponse(url: request.url!, statusCode: status, httpVersion: nil, headerFields: nil)!)
    }

    private func answer(_ p: [String], _ method: String, _ body: Data) throws -> (Data, Int) {
        func json(_ v: some Encodable) throws -> (Data, Int) { (try AcornJSON.encoder.encode(v), 200) }
        guard p.count >= 4, p[1] == "pages", p[2] == "p1" else { return fail("not_found", 404) }
        if p[3] == "actions" {
            return (Data(#"{"id":"run1","pageId":"p1","key":"\#(p[4])","kind":"routine","state":"running","startedAt":"2026-12-22T10:00:00Z"}"#.utf8), 200)
        }
        if p.count == 4 {
            let cs = String(decoding: try AcornJSON.encoder.encode(tables), as: UTF8.self)
            return (Data(#"{"collections":\#(cs),"actions":\#(actions)}"#.utf8), 200)
        }
        guard let t = tables.firstIndex(where: { $0.id == p[4] || $0.name == p[4] }) else { return fail("no_data", 404) }
        let id = tables[t].id
        struct In: Decodable {
            struct R: Decodable { var id: String; var version: Int?; var cells: [String: JSONValue]?; var after: String?; var before: String? }
            var rows: [R]?
            var ids: [String]?
        }
        let input = body.isEmpty ? In() : try AcornJSON.decoder.decode(In.self, from: body)
        switch (method, p.dropFirst(5).joined(separator: "/")) {
        case ("GET", ""):
            struct Out: Encodable { var collection: PageCollection; var rows: [PageDataRow] }
            return try json(Out(collection: tables[t], rows: rows[id]!))
        case ("PATCH", "rows"):
            var changed: [Int] = []
            for r in input.rows ?? [] {
                guard let i = rows[id]!.firstIndex(where: { $0.id == r.id }) else { return fail("row_gone", 409) }
                for (k, v) in r.cells ?? [:] where rows[id]![i].cells[k] != v.orNil {
                    if let mine = r.version, mine < rows[id]![i].version { return fail("edit_conflict", 409) }
                    rows[id]![i].cells[k] = v.orNil
                }
                if let ref = r.after ?? r.before, let at = rows[id]!.firstIndex(where: { $0.id == ref }) {
                    rows[id]![i].position = rows[id]![at].position + (r.after != nil ? 0.5 : -0.5)
                }
                rows[id]![i].updatedBy = Author(type: .user)
                changed.append(i)
            }
            let e = bump(t, changed)
            rows[id]!.sort { $0.position < $1.position }
            return try json(e)
        case ("POST", "rows"):
            for r in input.rows ?? [] {
                rows[id]!.append(PageDataRow(id: r.id, version: 0, cells: r.cells ?? [:], position: (rows[id]!.map(\.position).max() ?? 0) + 1))
            }
            return try json(bump(t, [rows[id]!.count - 1]))
        case ("POST", "rows/delete"):
            rows[id]!.removeAll { input.ids!.contains($0.id) }
            return try json(bump(t, [], removed: input.ids!))
        default: return fail("not_found", 404)
        }
    }
}

@Suite("Page data")
@MainActor
struct PageDataTests {
    static let stage = PageColumn(id: "c_stage", name: "Stage", type: .choice, options: [
        .init(id: "o_open", name: "Open", color: "blue"), .init(id: "o_talks", name: "In talks", color: "yellow"), .init(id: "o_won", name: "Won", color: "green"),
    ])
    static let columns = [
        PageColumn(id: "c_name", name: "Name", type: .text), stage,
        PageColumn(id: "c_value", name: "Value", type: .number, unit: "€", was: ["Amount"]),
        PageColumn(id: "c_due", name: "Due", type: .date), PageColumn(id: "c_paid", name: "Paid", type: .checkbox),
        PageColumn(id: "c_site", name: "Site", type: .link), PageColumn(id: "c_old", name: "Region", type: .text, deleted: true),
    ]
    static let deals = PageCollection(id: "col1", pageId: "p1", name: "deals", title: "Deals", columns: columns, rev: 5)

    static func makeRows(_ n: Int = 3) -> [PageDataRow] {
        let stages = ["o_open", "o_talks", "o_won"]
        return (0..<n).map { i -> PageDataRow in
            var cells: PageCells = ["c_old": "North"]
            cells["c_name"] = .string("Deal \(i)")
            cells["c_stage"] = .string(stages[i % 3])
            cells["c_value"] = .number(Double((i * 37) % 1000))
            cells["c_due"] = i % 2 == 0 ? "2026-12-22" : "2026-12-24T15:30"
            return PageDataRow(id: "r\(100000 + i)", version: 1, cells: cells, position: Double(i + 1))
        }
    }

    static var open: [PageDataStore] = []

    func open(_ n: Int = 3) async throws -> (FakeDataServer, AcornStore, PageDataStore, PageTableStore) {
        let server = FakeDataServer(tables: [Self.deals], rows: ["col1": Self.makeRows(n)])
        let store = AcornStore(account: Fixtures.account, transport: server)
        let data = PageDataStore(pageId: "p1", store: store)
        await data.start()
        let t = try #require(data.table("deals"))
        await t.load()
        #expect(t.rows.count == n)
        Self.open.append(data)
        return (server, store, data, t)
    }

    @Test func typedText() throws {
        let value = Self.columns[2], en = Locale(identifier: "en_US"), de = Locale(identifier: "de_DE")
        func n(_ s: String, _ l: Locale) -> Double? { (try? DataCells.parse(value, s, locale: l))?.doubleValue }
        #expect(n("1,250.50", en) == 1250.5 && n("€1250", en) == 1250 && n("1.250,50 €", de) == 1250.5 && n("1.250", de) == 1250 && n("1250.5", de) == 1250.5)
        #expect(n("-3", en) == -3 && n("−3", en) == -3)
        #expect(n("abc", en) == nil && n("12 apples", en) == nil && n("nan", en) == nil && n("inf", en) == nil)
        #expect(try DataCells.parse(Self.stage, "in  TALKS") == "o_talks")
        #expect(throws: DataCells.Invalid.self) { try DataCells.parse(Self.stage, "Lost") }
        #expect(try DataCells.parse(Self.columns[3], "2026-12-22") == "2026-12-22")
        #expect(throws: DataCells.Invalid.self) { try DataCells.parse(Self.columns[3], "2026-02-30") }
        #expect(try DataCells.parse(value, "  ") == nil)
        for (n, l) in [(1250.5, en), (1250.5, de), (0.001, de), (-7, en)] {
            #expect(try DataCells.parse(value, DataCells.editText(value, .number(n), locale: l), locale: l) == .number(n))
        }
    }

    @Test func linksOpenOnlyTheWebAndMail() {
        #expect(DataCells.cleanLink("acme.com/a") == "https://acme.com/a" && DataCells.cleanLink("a@b.co") == "mailto:a@b.co")
        for bad in ["javascript:alert(1)", "file:///etc/passwd", "acorn://action?text=x", "https://", "http://a b", "data:text/html,x"] {
            #expect(DataCells.cleanLink(bad) == nil, "\(bad)")
            #expect(DataCells.url(.string(bad)) == nil)
        }
    }

    @Test func filterLines() throws {
        let rows = Self.makeRows(6)
        let today = try #require(DataCells.parseDate("2026-12-22")?.date)
        func ids(_ line: String) throws -> [Int] {
            let f = try DataQuery.filter(Self.columns, line, today: today)
            return rows.enumerated().filter { f.matches($1) }.map(\.offset)
        }
        #expect(try ids("Stage is Open | Won") == [0, 2, 3, 5])
        #expect(try ids("Stage is not Open") == [1, 2, 4, 5])
        #expect(try ids("value >= 111") == [3, 4, 5])
        #expect(try ids("Amount < 74") == [0, 1])
        #expect(try ids("Due is today") == [0, 2, 4])
        #expect(try ids("Due after today") == [1, 3, 5])
        #expect(try ids("Due on or before today + 2") == [0, 1, 2, 3, 4, 5])
        #expect(try ids("Due before 2026-12-24") == [0, 2, 4])
        for written in ["2026-12-22T09:30", "2026-12-22 9:30", "2026-12-22 09:30", "2026-12-22T09:30:15", "\"2026-12-22T9:30\""] {
            #expect(try DataQuery.filter(Self.columns, "Due before \(written)").values == ["2026-12-22T09:30"], "\(written)")
        }
        let moment = Date(timeIntervalSince1970: 1_798_000_200)
        for written in [moment.ISO8601Format(), "2026-12-23T13:30:00.5+09:00"] {
            #expect(try DataQuery.filter(Self.columns, "Due is \(written)").values == [DataCells.dayTime(moment)], "\(written)")
        }
        #expect(try ids("Paid is not checked").count == 6)
        #expect(try ids("Site is empty").count == 6)
        #expect(try ids("Name contains EAL 3") == [3])
        for bad in ["Region is North", "Nope is 1", "Name > 3", "Value > x", "Due before soon", "Due is 2026-02-30", "Due is 2026-12-22T25:00", "Due is 2026-12-22T09", "Due is 2026-12-22 ٩:٣٠", "Stage", "Paid is checked now"] {
            #expect(throws: DataProblem.self, "\(bad)") { try DataQuery.filter(Self.columns, bad) }
        }
    }

    @Test func theAppAndTheServerReadTablesTheSame() throws {
        struct Query: Decodable { var `where`: [String]?; var sort: String?; var rows: [String]? }
        struct Cell: Decodable { var column: String; var typed: String; var stored: JSONValue? }
        struct Shared: Decodable {
            var today: String
            var columns: [PageColumn]
            var rows: [PageDataRow]
            var queries: [Query], refusedQueries: [Query]
            var cells: [Cell], refusedCells: [Cell]
        }
        let url = URL(filePath: #filePath).deletingLastPathComponent().deletingLastPathComponent().appending(path: "Contract/page-data.json")
        let shared = try AcornJSON.decoder.decode(Shared.self, from: Data(contentsOf: url))
        let today = try #require(DataCells.parseDate(shared.today)?.date), en = Locale(identifier: "en_US")
        func run(_ q: Query) throws -> [String] {
            let filters = try (q.where ?? []).map { try DataQuery.filter(shared.columns, $0, today: today) }
            return DataQuery.run(shared.rows, columns: shared.columns, filters: filters, sort: try DataQuery.sort(shared.columns, q.sort ?? "")).map(\.id)
        }
        func parse(_ c: Cell) throws -> JSONValue? {
            try DataCells.parse(try #require(DataQuery.column(shared.columns, c.column)), c.typed, locale: en)
        }
        for q in shared.queries { #expect(try run(q) == q.rows, "\(q)") }
        for q in shared.refusedQueries { #expect(throws: DataProblem.self, "\(q)") { try run(q) } }
        for c in shared.cells { #expect(try parse(c) == c.stored, "\(c)") }
        for c in shared.refusedCells { #expect(throws: DataCells.Invalid.self, "\(c)") { try parse(c) } }
    }

    @Test func anEmptiedCellHasNoValue() {
        #expect(JSONValue.null.orNil == Optional<JSONValue>.none)
        #expect(JSONValue.string("").orNil == .some(.string("")))
    }

    @Test func tryAgainAddsTheSameRow() async throws {
        let (server, _, data, t) = try await open()
        await server.set(offline: true)
        let id = t.add(["c_name": "New"])
        let fitsTheServer = id.wholeMatch(of: /[a-z0-9]{6,32}/) != nil
        #expect(fitsTheServer, "\(id)")
        await t.flush()
        let again = try #require(data.notice?.action)
        await server.set()
        again()
        await t.flush()
        #expect(await server.sent.filter { $0.contains(id) }.count == 2)
        #expect(await server.rows["col1"]!.map(\.id).last == id && t.rows.last?.id == id)
    }

    @Test func filteringAndSortingTwoThousandRows() throws {
        var rows = Self.makeRows(2000)
        rows[7].cells["c_value"] = nil
        let sort = try DataQuery.sort(Self.columns, "Stage, Value desc")
        let filters = [try DataQuery.filter(Self.columns, "Stage is not Won")]
        let out = DataQuery.run(rows, columns: Self.columns, filters: filters, search: "deal", sort: sort)
        #expect(out.count == rows.filter { $0.cells["c_stage"] != "o_won" }.count)
        let open = out.prefix { $0.cells["c_stage"] == "o_open" }.compactMap { $0.cells["c_value"]?.doubleValue }
        #expect(open.count == 667 && open == open.sorted(by: >))
        #expect(out.last?.id == rows[7].id)
    }

    @Test func blocks() {
        guard case .view(let v) = PageBlock.parse("view: board\ndata: deals\ngroup: Stage\nfilter: Value >= 10\nfilter: Paid is not checked\nsort: Due\nlimit: 5") else { Issue.record("view"); return }
        #expect(v.kind == .board && v.data == "deals" && v.group == "Stage" && v.filters.count == 2 && v.limit == 5)
        guard case .buttons(let b) = PageBlock.parse("button: Refresh now\nroutine: Daily: refresh\nstyle: primary\nbutton: Ask\nmessage: What is new?") else { Issue.record("buttons"); return }
        #expect(b == [.init(label: "Refresh now", kind: "routine", target: "Daily: refresh"), .init(label: "Ask", kind: "message", target: "What is new?")])
        guard case .invalid = PageBlock.parse("view: gantt") else { Issue.record("unknown view"); return }
    }

    @Test func aDeletedColumnInUseDoesNotBreakAView() {
        var spec = DataViewSpec(kind: .table, data: "deals")
        spec.columns = ["Name", "Region"]
        spec.filters = ["Region is North", "Stage is Open"]
        spec.sort = "Region"
        let plan = DataViewPlan(spec, Self.deals)
        #expect(plan.columns.map(\.name) == ["Name"] && plan.filters.count == 1 && plan.sort.isEmpty && plan.blocked == nil)
        #expect(plan.problems.contains("The column “Region” was deleted.") && plan.problems.count == 3)
        var board = DataViewSpec(kind: .board)
        board.group = "Region"
        #expect(DataViewPlan(board, Self.deals).group?.name == "Stage")
        var bare = Self.deals
        bare.columns = [Self.columns[0]]
        #expect(DataViewPlan(board, bare).blocked != nil)
    }

    @Test func ownEditShowsAtOnceAndIsSentOnce() async throws {
        let (server, _, _, t) = try await open()
        await server.set(delay: .milliseconds(80))
        t.edit("r100000", ["c_value": 7])
        t.edit("r100000", ["c_value": 8])
        #expect(t.rows[0].cells["c_value"] == 8)
        await t.flush()
        #expect(t.rows[0].cells["c_value"] == 8 && t.info.rev == 7)
        #expect(await server.rows["col1"]![0].cells["c_value"] == 8)
    }

    @Test func otherChangesArriveInOrderAndGapsReload() async throws {
        let (server, store, _, t) = try await open()
        let one = await server.bot("deals", "r100001", "c_stage", "o_won")
        let two = await server.bot("deals", "r100001", "c_name", "Renamed")
        let three = await server.bot("deals", "r100002", "c_name", "Third")
        store.apply(.pageData(one))
        #expect(t.rows[1].cells["c_stage"] == "o_won" && t.info.rev == 6)
        store.apply(.pageData(one))
        #expect(t.info.rev == 6)
        store.apply(.pageData(three))
        try await until("loaded again") { t.info.rev == 8 }
        #expect(t.rows[1].cells["c_name"] == "Renamed" && t.rows[2].cells["c_name"] == "Third" && t.info.rev == 8)
        store.apply(.pageData(two))
        #expect(t.info.rev == 8)
        var other = three
        other.pageId = "p2"
        other.collection.rev = 9
        store.apply(.pageData(other))
        #expect(t.info.rev == 8)
    }

    @Test func aChangeOfTheSameCellIsNotLost() async throws {
        let (server, store, data, t) = try await open()
        store.apply(.pageData(await server.bot("deals", "r100000", "c_value", 500)))
        t.edit("r100000", ["c_value": 9], seen: ["c_value": 0])
        await t.flush()
        #expect(t.rows[0].cells["c_value"] == 500)
        #expect(await server.rows["col1"]![0].cells["c_value"] == 500)
        let notice = try #require(data.notice)
        #expect(notice.kind == .conflict && notice.text.contains("Ada") && notice.text.contains("500"))
        notice.action?()
        await t.flush()
        #expect(await server.rows["col1"]![0].cells["c_value"] == 9)
    }

    @Test func aConflictTheServerFindsIsShownToo() async throws {
        let (server, _, data, t) = try await open()
        _ = await server.bot("deals", "r100000", "c_name", "From Ada")
        t.edit("r100000", ["c_name": "Mine"])
        await t.flush()
        #expect(t.rows[0].cells["c_name"] == "From Ada" && data.notice?.kind == .conflict)
    }

    @Test func changesOfOtherCellsAreNoConflict() async throws {
        let (server, store, data, t) = try await open()
        store.apply(.pageData(await server.bot("deals", "r100000", "c_value", 500)))
        t.edit("r100000", ["c_name": "Mine"], seen: ["c_name": "Deal 0"])
        await t.flush()
        #expect(t.rows[0].cells["c_name"] == "Mine" && t.rows[0].cells["c_value"] == 500 && data.notice == nil)
    }

    @Test func anEditIsSavedWhenThePageClosesRightAfter() async throws {
        let server = FakeDataServer(tables: [Self.deals], rows: ["col1": Self.makeRows()])
        let store = AcornStore(account: Fixtures.account, transport: server)
        var data: PageDataStore? = PageDataStore(pageId: "p1", store: store)
        await data?.start()
        let t = try #require(data?.table("deals"))
        await t.load()
        await server.set(delay: .milliseconds(30))
        t.edit("r100000", ["c_name": "Last words"])
        data?.stop()
        data = nil
        await t.flush()
        #expect(await server.rows["col1"]![0].cells["c_name"] == "Last words")
    }

    @Test func offlineKeepsWhatWasTyped() async throws {
        let (server, _, data, t) = try await open()
        await server.set(offline: true)
        t.edit("r100001", ["c_name": "Offline"])
        await t.flush()
        #expect(t.rows[1].cells["c_name"] == "Deal 1")
        let again = try #require(data.notice?.action)
        await server.set()
        again()
        await t.flush()
        #expect(await server.rows["col1"]![1].cells["c_name"] == "Offline")
    }

    @Test func addMoveDelete() async throws {
        let (server, _, data, t) = try await open()
        let id = t.add(["c_name": "New", "c_value": .null])
        #expect(t.rows.last?.id == id)
        t.edit(id, ["c_stage": "o_won"], move: .init(before: "r100000"))
        #expect(t.rows.first?.id == id)
        await t.flush()
        #expect(t.rows.map(\.id) == [id, "r100000", "r100001", "r100002"], "\(t.rows.map { ($0.id, $0.position) }) \(data.notice?.text ?? "")")
        #expect(t.rows[0].cells["c_stage"] == "o_won")
        t.delete(["r100000"])
        #expect(t.rows.count == 3)
        await t.flush()
        #expect(await server.rows["col1"]!.count == 3 && data.notice?.kind == .undoable)
        t.edit("r100000", ["c_name": "Ghost"])
        await t.flush()
        #expect(data.notice?.kind == .failed)
    }

    @Test(.enabled(if: ProcessInfo.processInfo.environment["ACORN_TIMING"] != nil)) func twoThousandRowsAreQuick() async throws {
        let filters = [try DataQuery.filter(Self.columns, "Stage is not Won")], sort = try DataQuery.sort(Self.columns, "Stage, Value desc")
        let query = ContinuousClock().measure { _ = DataQuery.run(Self.makeRows(2000), columns: Self.columns, filters: filters, search: "deal", sort: sort) }
        #expect(query < .milliseconds(400), "filter, search and sort")
        let (server, store, _, _) = try await open(2000)
        let change = await server.bot("deals", "r101500", "c_name", "Late")
        #expect(ContinuousClock().measure { store.apply(.pageData(change)) } < .milliseconds(100), "one change of a row")
    }

    @Test func aPageThatIsGoneSaysSo() async throws {
        let server = ScriptedServer()
        server.on("GET /api/pages/p1/data", 404, #"{"error":{"code":"not_found","message":"This page was deleted."}}"#)
        let store = AcornStore(account: Fixtures.account, transport: server)
        let data = PageDataStore(pageId: "p1", store: store)
        await data.start()
        guard case .failed(let e) = data.phase else { Issue.record("\(data.phase)"); return }
        #expect(e.message == "This page was deleted.")
    }

    private func holdTheRead(causedBy first: PageDataEvent, andApply second: PageDataEvent, to store: AcornStore, on server: FakeDataServer) async throws {
        await server.hold()
        let before = await server.paths.count
        store.apply(.pageData(first))
        while await server.paths.count == before { try Task.checkCancellation(); await Task.yield() }
        store.apply(.pageData(second))
    }

    @Test(.timeLimit(.minutes(1))) func aReadThatFailsIsNotRepeatedAtOnce() async throws {
        let (server, store, _, t) = try await open()
        _ = await server.bot("deals", "r100000", "c_name", "One")
        let second = await server.bot("deals", "r100000", "c_name", "Two")
        let third = await server.bot("deals", "r100000", "c_name", "Three")
        await server.set(offline: true)
        let before = await server.paths.count
        let online = Task {
            while !Task.isCancelled, await server.paths.count < before + 2 { await Task.yield() }
            await server.set()
        }
        try await holdTheRead(causedBy: second, andApply: third, to: store, on: server)
        var waits = false
        let read = Task { waits = true; await t.reload() }
        try await until("the test waits for the read") { waits }
        await server.letGo()
        await read.value
        #expect(await server.paths.count == before + 1 && t.error != nil)
        online.cancel()
        await online.value
        await t.reload()
        #expect(t.rows[0].cells["c_name"] == "Three" && t.error == nil)
    }

    @Test func theBridgeRefusesWhatItDoesNotKnow() {
        let bad: [Any] = [
            "rows", [1], ["op": "fetch"], ["op": 3], ["op": "rows", "page": "p2"], ["op": "rows", "pageId": "p2"], ["op": "rows", "table": "../../p2/data/x"],
            ["op": "rows", "table": "a/b"], ["op": "rows", "table": 5], ["op": "add", "cells": "x"], ["op": "add", "cells": ["Name": ["deep": 1]]],
            ["op": "add", "cells": ["Name": String(repeating: "x", count: 10_001)]], ["op": "update", "id": "../x", "cells": [:] as [String: Any]],
            ["op": "update", "id": "r100000", "cells": ["a": 1], "version": "1"], ["op": "update", "id": "r100000", "cells": ["a": Double.nan]],
            ["op": "remove"], ["op": "action"], ["op": "action", "name": ""], ["op": "add", "cells": Dictionary(uniqueKeysWithValues: (0..<41).map { ("c\($0)", 1) })],
        ]
        for b in bad { #expect(throws: PageBridge.Refused.self, "\(b)") { try PageBridge.parse(b) } }
        #expect((try? PageBridge.parse(["op": "add", "table": "deals", "cells": ["Paid": true, "Value": 3, "Name": NSNull()]]))
            == .add(table: "deals", cells: ["Paid": true, "Value": 3, "Name": .null]))
    }

    @Test func aScriptReachesOnlyItsOwnPage() async throws {
        let (server, _, data, t) = try await open()
        let bridge = PageBridgeSession(data: data) { _ in true }
        guard case .array(let rows) = try await bridge.handle(["op": "rows", "table": "deals"]) else { Issue.record("rows"); return }
        #expect(rows.count == 3 && rows[1]["Stage"] == "In talks" && rows[0]["Region"] == nil && rows[0]["id"] == "r100000")
        for name in ["secret", "p2", "col9"] {
            await #expect(throws: PageBridge.Refused.self) { try await bridge.handle(["op": "rows", "table": name]) }
        }
        await #expect(throws: PageBridge.Refused.self) { try await bridge.handle(["op": "rows", "table": "col1"]) }
        _ = try await bridge.handle(["op": "update", "table": "deals", "id": "r100000", "cells": ["Stage": "won", "Value": 12]])
        #expect(t.rows[0].cells["c_stage"] == "o_won" && t.rows[0].cells["c_value"] == 12)
        #expect(await server.sent.last!.contains(#""via":"page""#))
        await #expect(throws: PageBridge.Refused.self) { try await bridge.handle(["op": "update", "id": "r100000", "cells": ["Stage": "Lost"]]) }
        await #expect(throws: PageBridge.Refused.self) { try await bridge.handle(["op": "update", "id": "r100000", "cells": ["Region": "South"]]) }
        await #expect(throws: PageBridge.Refused.self) { try await bridge.handle(["op": "update", "id": "r100000", "cells": ["Value": 1], "version": 1]) }
        let calls = await server.paths
        #expect(calls.filter { $0.contains("/pages/") }.allSatisfy { $0.contains("/api/pages/p1/") } && !calls.contains { $0.contains("p2") })
    }

    @Test func aScriptCannotFloodTheServer() async throws {
        let (_, _, data, _) = try await open()
        let bridge = PageBridgeSession(data: data) { _ in true }
        let now = Date.now
        var refused = 0
        for i in 0..<60 {
            do { _ = try await bridge.handle(["op": "update", "id": "r100000", "cells": ["Value": i + 1000]], now: now) } catch { refused += 1 }
        }
        #expect(refused == 60 - PageBridge.writesPerWindow)
        _ = try await bridge.handle(["op": "update", "id": "r100000", "cells": ["Value": 1]], now: now.addingTimeInterval(11))
    }

    @Test(.timeLimit(.minutes(1))) func aScriptPressesAButtonOnlyAfterAClickAndConsent() async throws {
        let (server, _, data, _) = try await open()
        await server.set(actions: #"[{"key":"k1","name":"refresh","label":"Refresh","kind":"routine","target":"Daily","does":"Starts the routine “Daily”.","confirmed":false}]"#)
        await data.refresh()
        var asked = 0, answer = false
        let bridge = PageBridgeSession(data: data) { _ in asked += 1; return answer }
        let now = Date.now
        await #expect(throws: PageBridge.Refused.self) { try await bridge.handle(["op": "action", "name": "refresh"], now: now) }
        bridge.gesture(at: now.addingTimeInterval(-5))
        await #expect(throws: PageBridge.Refused.self) { try await bridge.handle(["op": "action", "name": "refresh"], now: now) }
        #expect(asked == 0)
        bridge.gesture(at: now)
        #expect(try await bridge.handle(["op": "action", "name": "refresh"], now: now)["state"] == "cancelled")
        let calls = await server.paths
        #expect(asked == 1 && !calls.contains { $0.contains("/actions/") })
        answer = true
        bridge.patience = .zero
        bridge.gesture(at: now)
        #expect(try await bridge.handle(["op": "action", "name": "refresh"], now: now)["state"] == "running")
        await #expect(throws: PageBridge.Refused.self) { try await bridge.handle(["op": "action", "name": "refresh"], now: now) }
        bridge.gesture(at: now)
        await #expect(throws: PageBridge.Refused.self) { try await bridge.handle(["op": "action", "name": "other"], now: now) }
        bridge.patience = .seconds(600)
        func refresh() throws -> PageActionRun { try #require(data.actions.first { $0.name == "refresh" }?.run) }
        func press() async throws -> Task<JSONValue, any Error> {
            var old = try refresh()
            old.id = "run0"
            old.state = .done
            data.apply(.pageAction(old))
            bridge.gesture(at: now)
            let end = Task { try await bridge.handle(["op": "action", "name": "refresh"], now: now) }
            while try refresh().state != .running { try Task.checkCancellation(); await Task.yield() }
            return end
        }
        var end = try await press()
        var run = try refresh()
        run.state = .done
        data.apply(.pageAction(run))
        #expect(try await end.value["state"] == "done")
        end = try await press()
        data.stop()
        #expect(try await end.value["state"] == "running")
    }

    @Test func exports() throws {
        var rows = Self.makeRows(2)
        rows[0].cells["c_name"] = "=SUM(A1)|x"
        let table: PageExport.Table = (Self.deals, rows)
        let text = "# Deals\n\n```acorn\nview: table\ndata: deals\ncolumns: Name, Value\nsort: Value desc\n```\n\n```swift\nlet a = 1\n```\n\n```acorn\nbutton: Go\nmessage: x\n```"
        let md = PageExport.markdown(text) { $0 == "deals" ? table : nil }
        #expect(md.contains("| Name | Value |\n| --- | ---: |\n| Deal 1 | \(DataCells.number(37, unit: "€")) |\n| =SUM(A1)\\|x | \(DataCells.number(0, unit: "€")) |"))
        #expect(md.contains("```swift\nlet a = 1\n```") && md.contains("*[Go]*") && !md.contains("```acorn"))
        #expect(PageExport.markdown("# Old\n\n| a |\n|---|\n| b |\n") { _ in nil } == "# Old\n\n| a |\n|---|\n| b |\n")
        let csv = PageExport.csv(Self.deals, rows)
        #expect(csv.hasPrefix("Name,Stage,Value,Due,Paid,Site\r\n'=SUM(A1)|x,Open,0,2026-12-22,,\r\n"))
        rows[0].cells["c_name"] = "</script><script>alert(1)</script>"
        let html = PageExport.html("<html><head><title>T</title></head></html>", tables: [(Self.deals, rows)])
        #expect(html.hasPrefix("<html><head><script>") && html.components(separatedBy: "</script>").count == 2 && html.contains("\\u003c/script>"))
        #expect(PageExport.html("<p>x</p>", tables: []) == "<p>x</p>")
    }
}
