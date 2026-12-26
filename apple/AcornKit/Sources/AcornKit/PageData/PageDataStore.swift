import Foundation
import Observation

/// The live data of one open page: its tables and buttons. It follows the
/// `page.data` and `page.action` events, so a change on any device or by the
/// bot shows at once.
@MainActor @Observable
public final class PageDataStore {
    public enum Phase: Equatable {
        case loading, ready
        case failed(AcornError)
    }

    public let pageId: String
    public private(set) var phase = Phase.loading
    /// Deleted tables come last.
    public private(set) var tables: [PageTableStore] = []
    public private(set) var actions: [PageAction] = []
    /// Why the page's list of buttons cannot be read.
    public private(set) var problem: String?
    /// When the data changed last while the page was open.
    public private(set) var changedAt: Date?
    /// Something to tell the user now.
    public var notice: PageDataNotice?

    @ObservationIgnored let api: APIClient
    @ObservationIgnored private weak var store: AcornStore?
    @ObservationIgnored private var listener: UUID?
    /// Those who wait in `ended`: each looks again when a run may be over.
    @ObservationIgnored private var waiters: [CheckedContinuation<Void, Never>] = []
    /// Called after a change made here (not an undo), so ⌘Z can take it back.
    @ObservationIgnored public var onOwnChange: ((PageTableStore, PageDataChange) -> Void)?
    /// Called after every change of a table, wherever it came from.
    @ObservationIgnored public var onTableChange: ((PageTableStore) -> Void)?

    public init(pageId: String, store: AcornStore) {
        self.pageId = pageId
        self.store = store
        api = store.api
    }

    /// Loads the page's data and follows it until `stop()`.
    public func start() async {
        if listener == nil { listener = store?.addEventListener { [weak self] e in self?.apply(e) } }
        await refresh()
    }

    public func stop() {
        if let listener { store?.removeEventListener(listener) }
        listener = nil
        wake()
    }

    public var liveTables: [PageTableStore] { tables.filter { !$0.info.deleted } }

    /// The table a block names; without a name, the page's only one.
    public func table(_ name: String?) -> PageTableStore? {
        guard let name else { return liveTables.count == 1 ? liveTables[0] : nil }
        return tables.first { $0.info.name == name && !$0.info.deleted } ?? tables.first { $0.id == name } ?? tables.first { $0.info.name == name }
    }

    public func action(label: String, kind: String, target: String) -> PageAction? {
        actions.first { $0.label == label && $0.kind == kind && $0.target == target } ?? actions.first { $0.label == label }
    }

    // MARK: Loading and events

    /// Reads the list of tables and the buttons again; tables that fell
    /// behind read their rows again.
    public func refresh() async {
        do {
            let o = try await api.pageData(pageId)
            tables = o.collections.map { c in
                guard let t = tables.first(where: { $0.id == c.id }) else { return PageTableStore(c, self) }
                t.sync(c)
                return t
            }
            actions = o.actions
            problem = o.problem
            phase = .ready
            wake()
        } catch {
            if phase != .ready { phase = .failed(AcornError.from(error)) }
        }
    }

    func apply(_ event: ServerEvent) {
        switch event {
        case .pageData(let e) where e.pageId == pageId:
            changedAt = .now
            if let t = tables.first(where: { $0.id == e.collection.id }) {
                t.apply(e)
            } else {
                tables.append(PageTableStore(e.collection, self))
            }
        case .pageAction(let run) where run.pageId == pageId:
            settle(run)
        case .pageUpdated(let p) where p.id == pageId && p.updatedBy != "data":
            Task { await refresh() } // the buttons may be others now
        case .routineUpdated, .routineDeleted:
            if !actions.isEmpty { Task { await refresh() } } // a button may work now, or no more
        case .hello, .resync:
            Task { await refresh() }
        default:
            break
        }
    }

    private func settle(_ run: PageActionRun) {
        guard let i = actions.firstIndex(where: { $0.key == run.key }) else { return }
        // The answer to a press can come after the event that says it is done.
        if let old = actions[i].run, old.id == run.id, old.state != .running, run.state == .running { return }
        actions[i].run = run
        actions[i].confirmed = true
        wake()
    }

    /// The history of a table, newest first, a part at a time.
    public func changes(_ table: PageTableStore, before: Int? = nil) async throws -> (items: [PageDataChange], hasMore: Bool) {
        let most = 50
        let items = try await api.pageDataChanges(pageId, table.id, before: before, limit: most)
        return (items, items.count == most)
    }

    // MARK: Buttons

    /// Presses a button. `confirm`: the user has just agreed to what it does.
    public func press(_ action: PageAction, confirm: Bool) async throws {
        settle(try await api.runPageAction(pageId, action.key, confirm: confirm))
    }

    /// The run of a button when it is over; as it is then, when the page
    /// closes or `limit` is up first.
    func ended(_ key: String, within limit: Duration) async -> PageActionRun? {
        let end = ContinuousClock.now + limit
        let clock = Task { try? await Task.sleep(until: end); wake() }
        defer { clock.cancel() }
        while true {
            let run = actions.first { $0.key == key }?.run
            guard run?.state == .running, listener != nil, ContinuousClock.now < end else { return run }
            await withCheckedContinuation { waiters.append($0) }
        }
    }

    private func wake() {
        let all = waiters
        waiters = []
        for w in all { w.resume() }
    }
}

/// A short message about the data, with what the user can do about it.
public struct PageDataNotice: Identifiable, Equatable {
    public enum Kind: Equatable { case info, undoable, conflict, failed }
    public let id = UUID()
    public var kind: Kind
    public var text: String
    public var actionTitle: String?
    public var action: (@MainActor () -> Void)?

    public init(_ kind: Kind, _ text: String, actionTitle: String? = nil, action: (@MainActor () -> Void)? = nil) {
        self.kind = kind
        self.text = text
        self.actionTitle = actionTitle
        self.action = action
    }

    public static func == (a: Self, b: Self) -> Bool { a.id == b.id }
}

/// One table of a page. `rows` shows the user's own changes at once; they go
/// to the server one after the other.
@MainActor @Observable
public final class PageTableStore: Identifiable {
    public nonisolated let id: String
    public private(set) var info: PageCollection
    /// In the table's own order.
    public private(set) var rows: [PageDataRow] = []
    public private(set) var isLoaded = false
    /// The first rows of a long table are here, the others on their way.
    public private(set) var isPartial = false
    public private(set) var error: AcornError?
    /// How many rows the table has, also before all are here.
    public var count: Int { isLoaded ? rows.count : max(rows.count, info.rowCount) }
    /// A table longer than this shows its first rows before the others are read.
    static let long = 500, firstRows = 200
    /// Goes up when the rows or columns change (for caches).
    public private(set) var stamp = 0

    @ObservationIgnored private weak var page: PageDataStore?
    // Of its own, so that a change is still saved when the page is closed right after it.
    @ObservationIgnored private let api: APIClient
    @ObservationIgnored private let pageId: String
    /// As the server has it.
    @ObservationIgnored private var base: [PageDataRow] = []
    @ObservationIgnored private var pending: [(id: Int, op: Op)] = []
    @ObservationIgnored private var nextOp = 0
    @ObservationIgnored private var tail: Task<Void, Never>?
    @ObservationIgnored private var loading: Task<Void, Never>?
    @ObservationIgnored private var waiting: [PageDataEvent] = []

    public struct Move: Equatable, Sendable {
        public var after: String?
        public var before: String?
        public init(after: String) { self.after = after }
        public init(before: String) { self.before = before }
    }

    enum Op {
        /// `seen`: what the user saw in these cells when they changed them.
        case edit(row: String, cells: PageCells, seen: PageCells, move: Move?)
        case add(PageDataRow, after: String?)
        case delete(Set<String>)
    }

    init(_ info: PageCollection, _ page: PageDataStore) {
        id = info.id
        self.info = info
        self.page = page
        api = page.api
        pageId = page.pageId
    }

    public func row(_ id: String?) -> PageDataRow? { id.flatMap { id in rows.first { $0.id == id } } }

    // MARK: Loading

    /// Reads the rows, once.
    public func load() async {
        if !isLoaded && !info.deleted { await reload() }
    }

    public func reload() async {
        if let loading { return await loading.value }
        let t = Task {
            // Again after a gap in what came meanwhile. A read that failed is
            // not repeated: the next event reads, or "Try Again".
            while await read(), waiting.contains(where: { $0.collection.rev > info.rev }) {}
            waiting = []
            loading = nil
        }
        loading = t
        await t.value
    }

    /// False when the server could not be asked.
    private func read() async -> Bool {
        do {
            if !isLoaded, !isPartial, info.rowCount > Self.long, let c = try? await api.pageTable(pageId, id, limit: Self.firstRows) {
                info = c.collection
                base = c.rows
                isPartial = true
                rebuild()
            }
            let c = try await api.pageTable(pageId, id)
            guard c.collection.rev >= info.rev || !isLoaded else { return true }
            info = c.collection
            base = c.rows
            isLoaded = true
            isPartial = false
            error = nil
            let later = waiting.sorted { $0.collection.rev < $1.collection.rev }
            for e in later where e.collection.rev == info.rev + 1 && !e.reload { merge(e) }
            rebuild()
            return true
        } catch {
            self.error = AcornError.from(error)
            return false
        }
    }

    /// The table as a fresh list has it.
    func sync(_ fresh: PageCollection) {
        guard fresh.rev > info.rev else { return }
        if isLoaded { Task { await reload() } } else { info = fresh }
    }

    /// Applies an event once, in order; after a gap it reads the table again.
    func apply(_ e: PageDataEvent) {
        if loading != nil { waiting.append(e); return }
        guard e.collection.rev > info.rev else { return }
        guard isLoaded else {
            info = e.collection
            stamp += 1
            return
        }
        if e.collection.rev == info.rev + 1, !e.reload {
            merge(e)
            rebuild()
        } else {
            Task { await reload() }
        }
    }

    private func merge(_ e: PageDataEvent) {
        info = e.collection
        let removed = Set(e.removed)
        if !removed.isEmpty { base.removeAll { removed.contains($0.id) } }
        guard !e.rows.isEmpty else { return }
        var at = Dictionary(uniqueKeysWithValues: base.enumerated().map { ($1.id, $0) })
        var moved = false
        for r in e.rows {
            if let i = at[r.id] {
                moved = moved || base[i].position != r.position
                base[i] = r
            } else {
                at[r.id] = base.count
                base.append(r)
                moved = true
            }
        }
        if moved { base.sort { ($0.position, $0.id) < ($1.position, $1.id) } }
    }

    /// The server's rows with the user's changes that are still on their way.
    private func rebuild() {
        var out = base
        for (_, op) in pending {
            switch op {
            case .edit(let id, let cells, _, let move):
                guard let i = out.firstIndex(where: { $0.id == id }) else { continue }
                for (k, v) in cells { out[i].cells[k] = v.orNil }
                if let move, let ref = move.after ?? move.before, ref != id {
                    let r = out.remove(at: i)
                    let at = out.firstIndex { $0.id == ref }.map { move.after == nil ? $0 : $0 + 1 } ?? min(i, out.count)
                    out.insert(r, at: at)
                }
            case .add(let row, let after):
                guard !out.contains(where: { $0.id == row.id }) else { continue }
                out.insert(row, at: after.flatMap { a in out.firstIndex { $0.id == a } }.map { $0 + 1 } ?? out.count)
            case .delete(let ids):
                out.removeAll { ids.contains($0.id) }
            }
        }
        rows = info.deleted ? [] : out
        stamp += 1
        page?.onTableChange?(self)
    }

    // MARK: Changes

    /// Changes cells of a row, and moves it. `seen` holds what the user saw in
    /// the cells when they began (default: what is shown now); if somebody
    /// else changed one of them since then, nothing is saved and the user is asked.
    public func edit(_ rowId: String, _ cells: PageCells, seen: PageCells? = nil, move: Move? = nil) {
        let now = row(rowId)?.cells ?? [:]
        let seen = seen ?? cells.reduce(into: [:]) { $0[$1.key] = now[$1.key] ?? .null }
        let changed = cells.filter { $0.value.orNil != now[$0.key] }
        guard !changed.isEmpty || move != nil else { return }
        enqueue(.edit(row: rowId, cells: changed, seen: seen, move: move))
    }

    @discardableResult
    public func add(_ cells: PageCells, after: String? = nil) -> String {
        let row = PageDataRow(id: Self.newRowID(), version: 0, cells: cells.filter { !$0.value.isNull })
        enqueue(.add(row, after: after))
        return row.id
    }

    public func delete(_ ids: Set<String>) {
        guard !ids.isEmpty else { return }
        enqueue(.delete(ids))
    }

    /// Takes a change back; nil: the user's last one.
    public func undo(_ changeId: String?) async throws -> PageDataEvent {
        await tail?.value
        let e = try await api.undoPageData(pageId, id, change: changeId)
        await settle(e)
        return e
    }

    /// A row id made here, so that a repeated request adds the row once.
    static func newRowID() -> String {
        let letters = Array("0123456789abcdefghjkmnpqrstvwxyz")
        return "r" + String((0..<12).map { _ in letters.randomElement()! })
    }

    /// Waits until every change made here is saved or refused.
    public func flush() async { await tail?.value }

    private func enqueue(_ op: Op) {
        nextOp += 1
        let id = nextOp, before = tail
        pending.append((id, op))
        rebuild()
        tail = Task {
            await before?.value
            do {
                let e = try await send(op, via: nil)
                await settle(e, dropping: id)
                if let change = e.change { saved(change, op) }
            } catch {
                await refused(op, id, error)
            }
        }
    }

    private func drop(_ id: Int?) { if let id { pending.removeAll { $0.id == id } } }

    /// Applies the answer to a change of ours, before or after its event.
    private func settle(_ e: PageDataEvent, dropping id: Int? = nil) async {
        if let loading { await loading.value }
        if e.collection.rev > info.rev + 1 || e.collection.rev == info.rev + 1 && e.reload {
            await reload()
        } else if e.collection.rev == info.rev + 1 {
            merge(e)
        }
        drop(id)
        rebuild()
    }

    struct Changed: Error { var column: PageColumn?; var by: Author?; var now: JSONValue?; var mine: JSONValue }

    /// Sends one change. Used with `via` by the scripts of HTML pages.
    func send(_ op: Op, via: String?) async throws -> PageDataEvent {
        switch op {
        case .edit(let rowId, let cells, let seen, let move):
            guard let row = base.first(where: { $0.id == rowId }) else {
                throw AcornError(code: "row_gone", message: String(localized: "This row was deleted in the meantime."))
            }
            for (k, mine) in cells {
                let now = row.cells[k]
                guard let was = seen[k], now != was.orNil, now != mine.orNil else { continue }
                throw Changed(column: info.columns.first { $0.id == k }, by: row.updatedBy, now: now, mine: mine)
            }
            return try await api.editPageRows(pageId, id, [
                PageRowEdit(id: rowId, version: row.version, cells: cells, after: move?.after, before: move?.before),
            ], via: via)
        case .add(let row, let after):
            return try await api.addPageRows(pageId, id, [PageRowAdd(id: row.id, cells: row.cells, after: after)], via: via)
        case .delete(let ids):
            return try await api.deletePageRows(pageId, id, ids: ids.sorted(), via: via)
        }
    }

    /// For a script of an HTML page: throws instead of telling the user.
    func scripted(_ op: Op) async throws -> PageDataEvent {
        await tail?.value
        let e = try await send(op, via: "page")
        await settle(e)
        return e
    }

    private func saved(_ change: PageDataChange, _ op: Op) {
        page?.onOwnChange?(self, change)
        if case .delete(let ids) = op {
            page?.notice = PageDataNotice(.undoable, ids.count == 1 ? String(localized: "Row deleted") : String(localized: "\(ids.count) rows deleted"), actionTitle: String(localized: "Undo")) { [weak self] in
                self?.undoFromNotice(change.id)
            }
        }
    }

    public func undoFromNotice(_ changeId: String?) {
        Task {
            do {
                let e = try await undo(changeId)
                let kept = e.kept ?? 0
                page?.notice = kept == 0 ? nil
                    : PageDataNotice(.info, kept == 1 ? String(localized: "Undone. One value stays, because it changed again.") : String(localized: "Undone. \(kept) values stay, because they changed again."))
            } catch {
                page?.notice = PageDataNotice(.failed, AcornError.from(error).message)
            }
        }
    }

    private func refused(_ op: Op, _ opId: Int, _ error: any Error) async {
        var error = error
        if (error as? AcornError)?.code == "edit_conflict" {
            // Our copy was behind: read it again to say what is there now.
            await reload()
            if case .edit(let rowId, let cells, let seen, _) = op, let row = base.first(where: { $0.id == rowId }),
               let (k, mine) = cells.first(where: { row.cells[$0.key] != seen[$0.key]?.orNil }) {
                error = Changed(column: info.columns.first { $0.id == k }, by: row.updatedBy, now: row.cells[k], mine: mine)
            }
        }
        drop(opId)
        rebuild()
        if case .edit(let rowId, let cells, _, let move) = op, let c = error as? Changed {
            let name = c.column?.name ?? String(localized: "This value")
            let now = c.column.map { DataCells.display($0, c.now) } ?? ""
            let did = c.by?.type == .user ? String(localized: "“\(name)” changed on another device.")
                : String(localized: "\(c.by?.name ?? String(localized: "The bot")) changed “\(name)” while you did.")
            page?.notice = PageDataNotice(.conflict, did + " " + (now.isEmpty ? String(localized: "It is now empty.") : String(localized: "It is now “\(now)”.")),
                                          actionTitle: String(localized: "Use Mine")) { [weak self] in self?.edit(rowId, cells, move: move) }
            return
        }
        let e = AcornError.from(error)
        if e.code == "cancelled" { return }
        if e.code == "row_gone" || e.code == "no_data" {
            page?.notice = PageDataNotice(.failed, e.message)
            await reload()
            return
        }
        // Nothing typed is lost: the change can be sent again.
        page?.notice = PageDataNotice(.failed, String(localized: "Not saved. \(e.message)"), actionTitle: String(localized: "Try Again")) { [weak self] in self?.enqueue(op) }
    }
}
