#if os(macOS)
import Foundation

/// Reads the Notes app's database and adds notes with AppleScript.
///
/// Why not only AppleScript: it needs the Notes app to run, takes seconds
/// for a few hundred notes, and gives HTML. The database answers at once.
public struct NotesDatabase: NoteSource {
    let file: URL
    let scripts: any ScriptRunner

    public static var standardFile: URL {
        FileManager.default.homeDirectoryForCurrentUser.appending(path: "Library/Group Containers/group.com.apple.notes/NoteStore.sqlite")
    }

    public init(file: URL = NotesDatabase.standardFile, scripts: any ScriptRunner = OSAScript()) {
        self.file = file
        self.scripts = scripts
    }

    private struct Entry { var pk: Int64; var changed: Double; var note: NoteRecord; var body: Data? }

    private func select(_ db: Database, where condition: String, _ values: [Database.Value], each: (Entry) throws -> Bool) throws {
        let have = try db.columns("ZICCLOUDSYNCINGOBJECT")
        // Apple renames these from version to version.
        let created = ["ZCREATIONDATE3", "ZCREATIONDATE1", "ZCREATIONDATE2"].filter(have.contains).map { "n.\($0)" }
        let sql = """
        SELECT n.Z_PK, n.ZIDENTIFIER, n.ZTITLE1, n.ZSNIPPET, n.ZMODIFICATIONDATE1, coalesce(\((created + ["NULL", "NULL"]).joined(separator: ", "))),
          \(have.contains("ZISPASSWORDPROTECTED") ? "n.ZISPASSWORDPROTECTED" : "0"), \(have.contains("ZISPINNED") ? "n.ZISPINNED" : "0"),
          f.ZTITLE2, a.ZNAME, d.ZDATA,
          EXISTS (SELECT 1 FROM ZICCLOUDSYNCINGOBJECT x WHERE x.ZNOTE = n.Z_PK AND x.Z_ENT = (SELECT Z_ENT FROM Z_PRIMARYKEY WHERE Z_NAME = 'ICAttachment'))
        FROM ZICCLOUDSYNCINGOBJECT n
        LEFT JOIN ZICCLOUDSYNCINGOBJECT f ON f.Z_PK = n.ZFOLDER
        LEFT JOIN ZICCLOUDSYNCINGOBJECT a ON a.Z_PK = f.\(["ZACCOUNT8", "ZACCOUNT7", "ZACCOUNT4", "ZOWNER"].first(where: have.contains) ?? "ZOWNER")
        LEFT JOIN ZICNOTEDATA d ON d.ZNOTE = n.Z_PK
        WHERE n.Z_ENT = (SELECT Z_ENT FROM Z_PRIMARYKEY WHERE Z_NAME = 'ICNote')
          AND coalesce(n.ZMARKEDFORDELETION, 0) = 0 AND n.ZMODIFICATIONDATE1 IS NOT NULL
          AND coalesce(f.\(have.contains("ZFOLDERTYPE") ? "ZFOLDERTYPE" : "Z_OPT * 0"), 0) != 1
          AND \(condition)
        """
        try db.rows(sql, values) { r in
            var n = NoteRecord(id: r.text(1), title: r.text(2), changed: Date(timeIntervalSinceReferenceDate: r.double(4)))
            n.snippet = r.text(3)
            n.created = r.isNull(5) ? nil : Date(timeIntervalSinceReferenceDate: r.double(5))
            n.locked = r.int(6) != 0
            n.pinned = r.int(7) != 0
            n.folder = r.text(8)
            n.account = r.text(9)
            n.hasAttachments = r.int(11) != 0
            return try each(Entry(pk: r.int(0), changed: r.double(4), note: n, body: n.locked ? nil : r.data(10)))
        }
    }

    public func search(_ query: String, folder: String, limit: Int, cursor: String) throws -> (items: [NoteRecord], next: String, missing: Int) {
        let db = try Database(file), words = Words(query), folder = Words.fold(folder)
        if !folder.isEmpty {
            let folders = try db.all("SELECT DISTINCT ZTITLE2 FROM ZICCLOUDSYNCINGOBJECT WHERE ZTITLE2 IS NOT NULL AND Z_ENT = (SELECT Z_ENT FROM Z_PRIMARYKEY WHERE Z_NAME = 'ICFolder') AND coalesce(ZMARKEDFORDELETION, 0) = 0 ORDER BY 1") { $0.text(0) }
            guard folders.contains(where: { Words.fold($0) == folder }) else { throw AppleDataError(.invalid, "There is no such folder. Folders: \(folders.joined(separator: ", ")).") }
        }
        // The cursor is the last note of the page before: "<row>".
        let last = Int64(cursor) ?? -1
        let after = "(? < 0 OR (n.ZMODIFICATIONDATE1, n.Z_PK) < (SELECT ZMODIFICATIONDATE1, Z_PK FROM ZICCLOUDSYNCINGOBJECT WHERE Z_PK = ?))"
        var found: [Entry] = []
        try select(db, where: after + " ORDER BY n.ZMODIFICATIONDATE1 DESC, n.Z_PK DESC", [.int(last), .int(last)]) { e in
            if !folder.isEmpty, Words.fold(e.note.folder) != folder { return true }
            if !words.match([e.note.title, e.note.snippet]) {
                guard let body = e.body.flatMap(NoteBody.text), words.match([e.note.title, body]) else { return true }
            }
            var e = e
            e.body = nil
            found.append(e)
            return found.count <= limit
        }
        let more = found.count > limit
        found = Array(found.prefix(limit))
        // Notes that iCloud has and this Mac has not loaded yet: an empty row.
        let missing = try db.all("SELECT count(*) FROM ZICCLOUDSYNCINGOBJECT WHERE Z_ENT = (SELECT Z_ENT FROM Z_PRIMARYKEY WHERE Z_NAME = 'ICNote') AND coalesce(ZMARKEDFORDELETION, 0) = 0 AND ZMODIFICATIONDATE1 IS NULL") { Int($0.int(0)) }.first ?? 0
        return (found.map(\.note), more ? found.last.map { "\($0.pk)" } ?? "" : "", missing)
    }

    public func note(_ id: String) throws -> NoteRecord? {
        var out: NoteRecord?
        try select(Database(file), where: "n.ZIDENTIFIER = ?", [.text(id)]) { e in
            out = e.note
            if !e.note.locked {
                guard let text = e.body.flatMap(NoteBody.text) else { throw AppleDataError(.failed, "The text of this note could not be read. It may not be downloaded from iCloud yet: open it once in Notes.") }
                out?.text = text
            }
            return false
        }
        return out
    }

    public func create(title: String, text: String, folder: String) async throws {
        func html(_ s: String) -> String { s.replacingOccurrences(of: "&", with: "&amp;").replacingOccurrences(of: "<", with: "&lt;").replacingOccurrences(of: ">", with: "&gt;") }
        let lines = text.components(separatedBy: "\n").map { "<div>\($0.isEmpty ? "<br>" : html($0))</div>" }.joined()
        _ = try await scripts.run(AppleScripts.newNote, ["<div><h1>\(html(title))</h1></div>" + lines, folder], app: .notes)
    }
}

/// The text of a note: a gzipped protocol buffer. Field 2 is the document,
/// its field 3 the note, its field 2 the text. Images, tables and drawings
/// are one placeholder character in the text.
enum NoteBody {
    static func text(_ data: Data) -> String? {
        guard let raw = gunzip(data), let document = field(2, in: raw), let note = field(3, in: document), let text = field(2, in: note) else { return nil }
        return String(decoding: text, as: UTF8.self).replacingOccurrences(of: "\u{FFFC}", with: "[attachment]").replacingOccurrences(of: "\u{2028}", with: "\n")
    }

    static func gunzip(_ data: Data) -> Data? {
        let b = [UInt8](data)
        guard b.count > 18, b[0] == 0x1f, b[1] == 0x8b, b[2] == 8 else { return nil }
        var i = 10
        let flags = b[3]
        if flags & 4 != 0 { i += 2 + Int(b[10]) + Int(b[11]) << 8 }
        for flag: UInt8 in [8, 16] where flags & flag != 0 {
            while i < b.count, b[i] != 0 { i += 1 }
            i += 1
        }
        if flags & 2 != 0 { i += 2 }
        guard i < b.count - 8 else { return nil }
        return try? (Data(b[i..<(b.count - 8)]) as NSData).decompressed(using: .zlib) as Data
    }

    /// The first length-delimited field with this number.
    static func field(_ number: UInt64, in data: Data) -> Data? {
        var i = data.startIndex
        func varint() -> UInt64? {
            var v: UInt64 = 0, shift: UInt64 = 0
            while i < data.endIndex, shift < 64 {
                let b = data[i]
                i += 1
                v |= UInt64(b & 0x7f) << shift
                if b < 0x80 { return v }
                shift += 7
            }
            return nil
        }
        while i < data.endIndex {
            guard let tag = varint() else { return nil }
            switch tag & 7 {
            case 0: guard varint() != nil else { return nil }
            case 1: i += 8
            case 5: i += 4
            case 2:
                guard let n = varint(), n <= UInt64(data.endIndex - i) else { return nil }
                let end = i + Int(n)
                if tag >> 3 == number { return data[i..<end] }
                i = end
            default: return nil
            }
        }
        return nil
    }
}
#endif
