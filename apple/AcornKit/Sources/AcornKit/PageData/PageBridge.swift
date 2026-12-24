import Foundation

/// What a script of an HTML page can ask of the app: read and write the
/// tables of its own page, and press the page's buttons. The page is not
/// trusted. Every message is checked here, and again by the server; the page
/// id never comes from the script.
public enum PageBridge {
    /// The message handler's name in WebKit.
    public static let handler = "acorn"
    /// The handler that hears of real clicks, in a script world of its own.
    public static let gestureHandler = "acornGesture"
    /// How long after a click a script may press a button.
    public static let gestureTime: TimeInterval = 2
    /// Writes a page may make in ten seconds.
    public static let writesPerWindow = 40

    public enum Request: Equatable, Sendable {
        case list
        case rows(table: String?)
        case add(table: String?, cells: PageCells)
        case update(table: String?, id: String, cells: PageCells, version: Int?)
        case remove(table: String?, id: String)
        case action(name: String)

        var isWrite: Bool {
            switch self {
            case .list, .rows: false
            default: true
            }
        }
    }

    public struct Refused: Error, Equatable, Sendable {
        public var message: String
        public init(_ message: String) { self.message = message }
    }

    /// Reads a message of a page script. Anything unknown is refused, not ignored.
    public static func parse(_ body: Any) throws(Refused) -> Request {
        guard let d = body as? [String: Any], let op = d["op"] as? String else { throw Refused("This is not a request.") }
        func only(_ keys: Set<String>) throws(Refused) {
            if let k = d.keys.first(where: { $0 != "op" && !keys.contains($0) }) { throw Refused("Unknown field “\(k.prefix(40))”.") }
        }
        func table() throws(Refused) -> String? {
            guard let v = d["table"], !(v is NSNull) else { return nil }
            guard let s = v as? String, s.range(of: #"^[a-z0-9][a-z0-9-]{0,63}$"#, options: .regularExpression) != nil else {
                throw Refused("The name of the table is not valid.")
            }
            return s
        }
        func id() throws(Refused) -> String {
            guard let s = d["id"] as? String, s.range(of: #"^[a-z0-9]{6,32}$"#, options: .regularExpression) != nil else { throw Refused("The row id is not valid.") }
            return s
        }
        func cells() throws(Refused) -> PageCells {
            guard let c = d["cells"] as? [String: Any], c.count <= 40 else { throw Refused("Give the values as {column: value}.") }
            var out: PageCells = [:]
            for (k, v) in c {
                guard !k.isEmpty, k.count <= 60 else { throw Refused("A column name is not valid.") }
                switch v {
                case is NSNull: out[k] = .null
                case let s as String:
                    guard s.count <= 10_000 else { throw Refused("The value for “\(k)” is too long.") }
                    out[k] = .string(s)
                case let n as NSNumber:
                    if CFGetTypeID(n) == CFBooleanGetTypeID() { out[k] = .bool(n.boolValue) } else {
                        guard n.doubleValue.isFinite else { throw Refused("The value for “\(k)” is not a number.") }
                        out[k] = .number(n.doubleValue)
                    }
                default: throw Refused("The value for “\(k)” must be text, a number, true, false or null.")
                }
            }
            return out
        }
        switch op {
        case "list":
            try only([])
            return .list
        case "rows":
            try only(["table"])
            return .rows(table: try table())
        case "add":
            try only(["table", "cells"])
            return .add(table: try table(), cells: try cells())
        case "update":
            try only(["table", "id", "cells", "version"])
            var version: Int?
            if let v = d["version"], !(v is NSNull) {
                guard let n = v as? NSNumber, CFGetTypeID(n) != CFBooleanGetTypeID(), n.doubleValue >= 1, n.doubleValue < 1e15 else { throw Refused("The version is not valid.") }
                version = n.intValue
            }
            return .update(table: try table(), id: try id(), cells: try cells(), version: version)
        case "remove":
            try only(["table", "id"])
            return .remove(table: try table(), id: try id())
        case "action":
            try only(["name"])
            guard let s = d["name"] as? String, !s.isEmpty, s.count <= 100 else { throw Refused("The name of the button is not valid.") }
            return .action(name: s)
        default:
            throw Refused("Unknown request.")
        }
    }

    // MARK: Values for the script

    /// A row as scripts see it: `{id, version, <column name>: value}`, choices by name.
    public static func row(_ r: PageDataRow, _ columns: [PageColumn]) -> JSONValue {
        var o: [String: JSONValue] = [:]
        for c in columns where !c.deleted {
            guard let v = r.cells[c.id], !v.isNull else { o[c.name] = c.type == .checkbox ? false : .null; continue }
            o[c.name] = c.type == .choice ? .string(DataCells.text(c, v)) : v
        }
        o["id"] = .string(r.id)
        o["version"] = .number(Double(r.version))
        return .object(o)
    }

    static func describe(_ t: PageCollection) -> JSONValue {
        .object([
            "name": .string(t.name), "title": .string(t.title),
            "columns": .array(t.liveColumns.map { c in
                var o: [String: JSONValue] = ["name": .string(c.name), "type": .string(c.type.rawValue)]
                if let u = c.unit { o["unit"] = .string(u) }
                if c.type == .choice { o["options"] = .array(c.liveOptions.map { .string($0.name) }) }
                return .object(o)
            }),
        ])
    }

    /// JSON that is safe inside a <script> element.
    static func scriptJSON(_ v: JSONValue) -> String {
        v.compactJSON.replacingOccurrences(of: "<", with: "\\u003c").replacingOccurrences(of: "\u{2028}", with: "\\u2028")
            .replacingOccurrences(of: "\u{2029}", with: "\\u2029")
    }

    // MARK: Scripts

    /// Gives the page its `acorn` object. Runs before the page's own scripts.
    public static let script = """
    (() => {
      const port = window.webkit.messageHandlers.\(handler);
      const ask = (m) => port.postMessage(m);
      const heard = new Set();
      const data = Object.freeze({
        list: () => ask({op: 'list'}),
        rows: (table) => ask({op: 'rows', table: table ?? null}),
        add: (table, cells) => ask({op: 'add', table: table ?? null, cells}),
        update: (table, id, cells, version) => ask({op: 'update', table: table ?? null, id, cells, version: version ?? null}),
        remove: (table, id) => ask({op: 'remove', table: table ?? null, id}),
        onChange: (fn) => { if (typeof fn === 'function') heard.add(fn); return () => heard.delete(fn); },
      });
      Object.defineProperty(window, 'acorn', {value: Object.freeze({data, action: (name) => ask({op: 'action', name})})});
      Object.defineProperty(window, '__acornChanged', {value: (name) => { for (const fn of heard) { try { fn(name); } catch (e) { console.error(e); } } }});
    })();
    """

    /// Runs in a world the page cannot reach: only a click or key press of
    /// the user (`isTrusted`) counts, never one made by a script.
    public static let gestureScript = """
    for (const type of ['click', 'keydown']) {
      window.addEventListener(type, (e) => {
        if (e.isTrusted && (type === 'click' || e.key === 'Enter' || e.key === ' ')) window.webkit.messageHandlers.\(gestureHandler).postMessage(true);
      }, true);
    }
    """

    /// The same object for an exported file: the data as it was, read only.
    public static func snapshotScript(_ tables: [(PageCollection, [PageDataRow])]) -> String {
        let list = JSONValue.array(tables.map { describe($0.0) })
        let rows = JSONValue.object(Dictionary(uniqueKeysWithValues: tables.map { t, r in (t.name, .array(r.map { row($0, t.columns) })) }))
        return """
        <script>(() => {
          const list = \(scriptJSON(list)), rows = \(scriptJSON(rows));
          const copy = (v) => Promise.resolve(JSON.parse(JSON.stringify(v)));
          const no = () => Promise.reject(new Error('This is a saved copy of the page. Change the data in Acorn.'));
          const find = (t) => t ?? (list.length === 1 ? list[0].name : '');
          const data = {list: () => copy(list), rows: (t) => rows[find(t)] ? copy(rows[find(t)]) : Promise.reject(new Error('There is no such table.')), add: no, update: no, remove: no, onChange: () => () => {}};
          window.acorn = {data, action: no};
        })();</script>
        """
    }
}

/// Answers the scripts of one open HTML page. It knows only that page.
@MainActor
public final class PageBridgeSession {
    private let data: PageDataStore
    /// Asks the user before the first press of a button; true: go on.
    private let confirm: (PageAction) async -> Bool
    private var lastGesture: Date?
    private var writes: [Date] = []
    private var asking = false
    /// How long `acorn.action` waits for the end of a run.
    var patience: TimeInterval = 600

    public init(data: PageDataStore, confirm: @escaping (PageAction) async -> Bool) {
        self.data = data
        self.confirm = confirm
    }

    /// The user clicked or pressed a key in the page.
    public func gesture(at now: Date = .now) { lastGesture = now }

    public func handle(_ body: Any, now: Date = .now) async throws(PageBridge.Refused) -> JSONValue {
        let request = try PageBridge.parse(body)
        if request.isWrite {
            writes.removeAll { now.timeIntervalSince($0) > 10 }
            guard writes.count < PageBridge.writesPerWindow else { throw .init("Too many changes at once. Wait a moment.") }
            writes.append(now)
        }
        do {
            return try await answer(request, now)
        } catch let e as PageBridge.Refused {
            throw e
        } catch is PageTableStore.Changed {
            throw .init("This value changed in the meantime. Read the rows again.")
        } catch {
            throw .init(AcornError.from(error).message)
        }
    }

    private func table(_ name: String?) async throws -> PageTableStore {
        if data.phase == .loading { await data.refresh() }
        guard let t = data.table(name), !t.info.deleted, name == nil || t.info.name == name else {
            throw PageBridge.Refused(name.map { "This page has no table “\($0)”." } ?? "Name one of the page's tables.")
        }
        await t.load()
        if let e = t.error, !t.isLoaded { throw e }
        return t
    }

    /// Cells by column id, from the names a script uses.
    private func cells(_ t: PageTableStore, _ byName: PageCells) throws -> PageCells {
        var out: PageCells = [:]
        for (name, v) in byName {
            guard let c = t.info.column(name) else { throw PageBridge.Refused("There is no column “\(name)”.") }
            if c.type == .choice, case .string(let s) = v, !s.isEmpty {
                guard let o = c.liveOptions.first(where: { DataCells.fold($0.name) == DataCells.fold(s) }) else {
                    throw PageBridge.Refused("“\(s.prefix(60))” is not a choice of “\(c.name)”.")
                }
                out[c.id] = .string(o.id)
            } else {
                out[c.id] = v
            }
        }
        return out
    }

    private func answer(_ request: PageBridge.Request, _ now: Date) async throws -> JSONValue {
        switch request {
        case .list:
            if data.phase == .loading { await data.refresh() }
            return .array(data.liveTables.map { PageBridge.describe($0.info) })
        case .rows(let name):
            let t = try await table(name)
            return .array(t.rows.map { PageBridge.row($0, t.info.columns) })
        case .add(let name, let values):
            let t = try await table(name)
            let row = PageDataRow(id: PageTableStore.newRowID(), cells: try cells(t, values))
            let e = try await t.scripted(.add(row, after: nil))
            return PageBridge.row(e.rows.first ?? t.row(row.id) ?? row, t.info.columns)
        case .update(let name, let id, let values, let version):
            let t = try await table(name)
            guard let old = t.row(id) else { throw PageBridge.Refused("This row does not exist any more.") }
            let new = try cells(t, values)
            // Without a version the script means the value it can see now.
            if let version, version < old.version, new.contains(where: { old.cells[$0.key] != $0.value.orNil }) {
                throw PageBridge.Refused("This row changed in the meantime. Read the rows again.")
            }
            _ = try await t.scripted(.edit(row: id, cells: new, seen: [:], move: nil))
            return PageBridge.row(t.row(id) ?? old, t.info.columns)
        case .remove(let name, let id):
            let t = try await table(name)
            guard t.row(id) != nil else { return true }
            _ = try await t.scripted(.delete([id]))
            return true
        case .action(let name):
            if data.phase == .loading { await data.refresh() }
            guard let a = data.actions.first(where: { $0.name == name }) else { throw PageBridge.Refused("This page has no button “\(name)”.") }
            if let p = a.problem { throw PageBridge.Refused(p) }
            guard let g = lastGesture, now.timeIntervalSince(g) < PageBridge.gestureTime, !asking else {
                throw PageBridge.Refused("A button works only when the user clicks it.")
            }
            lastGesture = nil // one click, one press
            if !a.confirmed {
                asking = true
                defer { asking = false }
                guard await confirm(a) else { return .object(["state": "cancelled"]) }
            }
            try await data.press(a, confirm: !a.confirmed)
            // The promise ends with the run, so that a page can show both.
            let end = Date.now.addingTimeInterval(patience)
            while Date.now < end, let run = data.actions.first(where: { $0.key == a.key })?.run, run.state == .running {
                try await Task.sleep(for: .milliseconds(250))
            }
            guard let run = data.actions.first(where: { $0.key == a.key })?.run else { return .object(["state": "running"]) }
            return .object(["state": .string(run.state.rawValue), "detail": run.detail.map(JSONValue.string) ?? .null])
        }
    }
}
