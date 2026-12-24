#if os(macOS)
import Foundation
import SQLite3

/// A database that belongs to another app: only ever opened for reading.
final class Database {
    private var db: OpaquePointer?

    init(_ url: URL) throws {
        // A plain read-only connection also sees what the other app wrote but
        // did not yet move into the main file (WAL).
        let code = sqlite3_open_v2(url.path, &db, SQLITE_OPEN_READONLY | SQLITE_OPEN_NOMUTEX, nil)
        guard code == SQLITE_OK else {
            sqlite3_close(db)
            db = nil
            throw AppleDataError(FileManager.default.isReadableFile(atPath: url.path) ? .failed : .permissionDenied, "")
        }
        sqlite3_busy_timeout(db, 3000)
    }

    deinit { sqlite3_close_v2(db) }

    enum Value { case int(Int64), text(String), null }

    struct Row {
        fileprivate let statement: OpaquePointer
        func int(_ i: Int32) -> Int64 { sqlite3_column_int64(statement, i) }
        func double(_ i: Int32) -> Double { sqlite3_column_double(statement, i) }
        func text(_ i: Int32) -> String { sqlite3_column_text(statement, i).map { String(cString: $0) } ?? "" }
        func isNull(_ i: Int32) -> Bool { sqlite3_column_type(statement, i) == SQLITE_NULL }
        func data(_ i: Int32) -> Data? {
            guard let p = sqlite3_column_blob(statement, i) else { return nil }
            return Data(bytes: p, count: Int(sqlite3_column_bytes(statement, i)))
        }
    }

    /// Runs a query. `each` returns false to stop.
    func rows(_ sql: String, _ values: [Value] = [], each: (Row) throws -> Bool) throws {
        var s: OpaquePointer?
        guard sqlite3_prepare_v2(db, sql, -1, &s, nil) == SQLITE_OK, let s else { throw error() }
        defer { sqlite3_finalize(s) }
        let transient = unsafeBitCast(-1, to: sqlite3_destructor_type.self)
        for (i, v) in values.enumerated() {
            let n = Int32(i + 1)
            switch v {
            case .int(let x): sqlite3_bind_int64(s, n, x)
            case .text(let x): sqlite3_bind_text(s, n, x, -1, transient)
            case .null: sqlite3_bind_null(s, n)
            }
        }
        while true {
            switch sqlite3_step(s) {
            case SQLITE_ROW:
                try Task.checkCancellation()
                if try !each(Row(statement: s)) { return }
            case SQLITE_DONE: return
            default: throw error()
            }
        }
    }

    func all<T>(_ sql: String, _ values: [Value] = [], _ map: (Row) throws -> T) throws -> [T] {
        var out: [T] = []
        try rows(sql, values) { out.append(try map($0)); return true }
        return out
    }

    /// The names of a table's columns: they change with macOS versions.
    func columns(_ table: String) throws -> Set<String> { Set(try all("SELECT name FROM pragma_table_info(?)", [.text(table)]) { $0.text(0) }) }

    private func error() -> AppleDataError {
        switch sqlite3_errcode(db) {
        case SQLITE_AUTH, SQLITE_PERM, SQLITE_CANTOPEN: AppleDataError(.permissionDenied)
        case SQLITE_BUSY: AppleDataError(.failed, "The other app is writing at the moment. Try again in a few seconds.")
        default: AppleDataError(.failed, "This version of macOS stores the data in a way Acorn does not know yet (\(String(cString: sqlite3_errmsg(db)))).")
        }
    }
}
#endif
