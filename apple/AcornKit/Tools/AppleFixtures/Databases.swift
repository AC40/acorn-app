#if os(macOS)
import AcornApple
import Foundation
import SQLite3

/// Writes databases with the same tables as macOS 26, with made-up content.
public enum FixtureDatabases {
    static func run(_ file: URL, _ statements: [(String, [Any?])]) {
        var db: OpaquePointer?
        precondition(sqlite3_open(file.path, &db) == SQLITE_OK)
        defer { sqlite3_close(db) }
        sqlite3_exec(db, "BEGIN", nil, nil, nil)
        for (sql, values) in statements {
            var s: OpaquePointer?
            precondition(sqlite3_prepare_v2(db, sql, -1, &s, nil) == SQLITE_OK, "\(String(cString: sqlite3_errmsg(db))): \(sql)")
            let transient = unsafeBitCast(-1, to: sqlite3_destructor_type.self)
            for (i, v) in values.enumerated() {
                let n = Int32(i + 1)
                switch v {
                case let x as Int: sqlite3_bind_int64(s, n, Int64(x))
                case let x as Double: sqlite3_bind_double(s, n, x)
                case let x as String: sqlite3_bind_text(s, n, x, -1, transient)
                case let x as Data: _ = x.withUnsafeBytes { sqlite3_bind_blob(s, n, $0.baseAddress, Int32(x.count), transient) }
                default: sqlite3_bind_null(s, n)
                }
            }
            precondition(sqlite3_step(s) == SQLITE_DONE, "\(String(cString: sqlite3_errmsg(db))): \(sql)")
            sqlite3_finalize(s)
        }
        sqlite3_exec(db, "COMMIT", nil, nil, nil)
    }

    // MARK: Notes

    public struct Note {
        public var id: String, title: String, text: String, folder: Int, changed: Date, locked = false, deleted = false
        public init(id: String, title: String, text: String, folder: Int = 20, changed: Date, locked: Bool = false, deleted: Bool = false) {
            (self.id, self.title, self.text, self.folder, self.changed, self.locked, self.deleted) = (id, title, text, folder, changed, locked, deleted)
        }
    }

    static func varint(_ n: Int) -> Data {
        var n = UInt64(n), out = Data()
        while n >= 0x80 { out.append(UInt8(n & 0x7f) | 0x80); n >>= 7 }
        out.append(UInt8(n))
        return out
    }

    static func field(_ number: Int, _ d: Data) -> Data { varint(number << 3 | 2) + varint(d.count) + d }

    /// The body of a note as Notes stores it.
    public static func noteData(_ text: String) -> Data {
        let document = Data([0x10, 0x00]) + field(3, field(2, Data(text.utf8)) + field(5, Data([1, 2, 3])))
        let raw = Data([0x08, 0x00]) + field(2, document)
        let deflated = try! (raw as NSData).compressed(using: .zlib) as Data
        return Data([0x1f, 0x8b, 8, 0, 0, 0, 0, 0, 0, 0x13]) + deflated + Data(count: 8)
    }

    /// Folders: 20 Notes, 21 Work, 22 Recently Deleted.
    public static func notes(_ file: URL, _ notes: [Note]) {
        var s: [(String, [Any?])] = [
            ("CREATE TABLE Z_PRIMARYKEY (Z_ENT INTEGER PRIMARY KEY, Z_NAME VARCHAR, Z_SUPER INTEGER, Z_MAX INTEGER)", []),
            ("INSERT INTO Z_PRIMARYKEY VALUES (5,'ICAttachment',3,0),(12,'ICNote',3,0),(14,'ICAccount',13,0),(15,'ICFolder',13,0)", []),
            ("""
            CREATE TABLE ZICCLOUDSYNCINGOBJECT (Z_PK INTEGER PRIMARY KEY, Z_ENT INTEGER, Z_OPT INTEGER, ZMARKEDFORDELETION INTEGER, ZISPASSWORDPROTECTED INTEGER, ZISPINNED INTEGER,
              ZFOLDER INTEGER, ZACCOUNT8 INTEGER, ZOWNER INTEGER, ZNOTE INTEGER, ZFOLDERTYPE INTEGER, ZCREATIONDATE1 TIMESTAMP, ZCREATIONDATE3 TIMESTAMP, ZMODIFICATIONDATE1 TIMESTAMP,
              ZTITLE1 VARCHAR, ZTITLE2 VARCHAR, ZSNIPPET VARCHAR, ZIDENTIFIER VARCHAR, ZNAME VARCHAR)
            """, []),
            ("CREATE TABLE ZICNOTEDATA (Z_PK INTEGER PRIMARY KEY, Z_ENT INTEGER, ZNOTE INTEGER, ZDATA BLOB)", []),
            ("INSERT INTO ZICCLOUDSYNCINGOBJECT (Z_PK, Z_ENT, ZNAME) VALUES (10, 14, 'iCloud')", []),
            ("INSERT INTO ZICCLOUDSYNCINGOBJECT (Z_PK, Z_ENT, ZTITLE2, ZACCOUNT8, ZFOLDERTYPE) VALUES (20,15,'Notes',10,0),(21,15,'Work',10,0),(22,15,'Recently Deleted',10,1)", []),
        ]
        for (i, n) in notes.enumerated() {
            let pk = 100 + i
            let line = n.text.split(separator: "\n").dropFirst().first.map(String.init) ?? ""
            s.append(("INSERT INTO ZICCLOUDSYNCINGOBJECT (Z_PK, Z_ENT, ZTITLE1, ZSNIPPET, ZIDENTIFIER, ZFOLDER, ZMODIFICATIONDATE1, ZCREATIONDATE3, ZISPASSWORDPROTECTED, ZMARKEDFORDELETION) VALUES (?,12,?,?,?,?,?,?,?,?)",
                      [pk, n.title, n.locked ? nil : line, n.id, n.folder, n.changed.timeIntervalSinceReferenceDate, n.changed.timeIntervalSinceReferenceDate - 3600, n.locked ? 1 : 0, n.deleted ? 1 : 0]))
            s.append(("INSERT INTO ZICNOTEDATA (Z_ENT, ZNOTE, ZDATA) VALUES (19, ?, ?)", [pk, n.locked ? Data([1, 2, 3]) : noteData(n.text)]))
            if n.text.contains("\u{FFFC}") { s.append(("INSERT INTO ZICCLOUDSYNCINGOBJECT (Z_PK, Z_ENT, ZNOTE) VALUES (?, 5, ?)", [pk + 100_000, pk])) }
        }
        run(file, s)
    }

    // MARK: Mail

    public struct Mail {
        public var row: Int, subject: String, from: (String, String), to: [(String, String)], date: Date, box: Int, read = true, flagged = false, snippet = "", attachments: [String] = []
        public var global: Int?, deleted = false
        /// The file; nil: only the index knows the mail.
        public var source: String?, partial = false
        public init(row: Int, subject: String, from: (String, String), to: [(String, String)] = [("", "me@example.org")], date: Date, box: Int = 1, read: Bool = true, flagged: Bool = false, snippet: String = "", attachments: [String] = [], global: Int? = nil, deleted: Bool = false, source: String? = nil, partial: Bool = false) {
            (self.row, self.subject, self.from, self.to, self.date, self.box, self.read, self.flagged, self.snippet, self.attachments, self.global, self.deleted, self.source, self.partial) = (row, subject, from, to, date, box, read, flagged, snippet, attachments, global, deleted, source, partial)
        }
    }

    public static let account = "0A1B2C3D-0000-4000-8000-000000000001"

    /// Mailboxes: 1 INBOX, 2 Archive, 3 Junk, 4 [Gmail]/All Mail, 5 a local one.
    public static func mail(_ folder: URL, accounts: URL, _ mails: [Mail]) {
        try! FileManager.default.createDirectory(at: folder.appending(path: "MailData"), withIntermediateDirectories: true)
        let boxes = ["imap://\(account)/INBOX", "imap://\(account)/Archive", "imap://\(account)/Junk", "imap://\(account)/%5BGmail%5D/All%20Mail", "local://0A1B2C3D-0000-4000-8000-000000000002/Old%20Mail"]
        var s: [(String, [Any?])] = [
            ("CREATE TABLE messages (ROWID INTEGER PRIMARY KEY AUTOINCREMENT, message_id INTEGER NOT NULL DEFAULT 0, global_message_id INTEGER NOT NULL, sender INTEGER, subject_prefix TEXT, subject INTEGER NOT NULL, summary INTEGER, date_sent INTEGER, date_received INTEGER, mailbox INTEGER NOT NULL, read INTEGER NOT NULL DEFAULT 0, flagged INTEGER NOT NULL DEFAULT 0, deleted INTEGER NOT NULL DEFAULT 0)", []),
            ("CREATE TABLE subjects (ROWID INTEGER PRIMARY KEY, subject TEXT)", []),
            ("CREATE TABLE summaries (ROWID INTEGER PRIMARY KEY, summary TEXT)", []),
            ("CREATE TABLE addresses (ROWID INTEGER PRIMARY KEY, address TEXT COLLATE NOCASE, comment TEXT)", []),
            ("CREATE TABLE mailboxes (ROWID INTEGER PRIMARY KEY, url TEXT, total_count INTEGER DEFAULT 0, unread_count INTEGER DEFAULT 0)", []),
            ("CREATE TABLE recipients (ROWID INTEGER PRIMARY KEY, message INTEGER, address INTEGER, type INTEGER, position INTEGER)", []),
            ("CREATE TABLE attachments (ROWID INTEGER PRIMARY KEY, message INTEGER, attachment_id TEXT, name TEXT)", []),
        ]
        for (i, b) in boxes.enumerated() { s.append(("INSERT INTO mailboxes VALUES (?,?,?,?)", [i + 1, b, mails.filter { $0.box == i + 1 }.count, mails.filter { $0.box == i + 1 && !$0.read }.count])) }
        var next = 1
        func address(_ p: (String, String)) -> Int {
            s.append(("INSERT INTO addresses VALUES (?,?,?)", [next, p.1, p.0]))
            next += 1
            return next - 1
        }
        for m in mails {
            let prefix = m.subject.hasPrefix("Re: ") ? "Re: " : ""
            s.append(("INSERT INTO subjects VALUES (?,?)", [m.row, String(m.subject.dropFirst(prefix.count))]))
            s.append(("INSERT INTO summaries VALUES (?,?)", [m.row, m.snippet]))
            s.append(("INSERT INTO messages (ROWID, global_message_id, sender, subject_prefix, subject, summary, date_sent, date_received, mailbox, read, flagged, deleted) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)",
                      [m.row, m.global ?? m.row, address(m.from), prefix, m.row, m.row, Int(m.date.timeIntervalSince1970), Int(m.date.timeIntervalSince1970), m.box, m.read ? 1 : 0, m.flagged ? 1 : 0, m.deleted ? 1 : 0]))
            for (i, t) in m.to.enumerated() { s.append(("INSERT INTO recipients (message, address, type, position) VALUES (?,?,0,?)", [m.row, address(t), i])) }
            for a in m.attachments { s.append(("INSERT INTO attachments (message, name) VALUES (?,?)", [m.row, a])) }
            if let source = m.source {
                let url = URL(string: boxes[m.box - 1])!, digits = m.row >= 1000 ? String(m.row / 1000).reversed().map { "\($0)/" }.joined() : ""
                let dir = url.path(percentEncoded: false).split(separator: "/").reduce(folder.appending(path: url.host()!)) { $0.appending(path: $1 + ".mbox") }
                    .appending(path: "5E1F0000-0000-4000-8000-000000000009/Data/\(digits)Messages")
                try! FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
                let body = Data(source.replacingOccurrences(of: "\n", with: "\r\n").utf8)
                try! (Data("\(body.count)       \n".utf8) + body + Data("<?xml version=\"1.0\"?><plist><dict/></plist>".utf8)).write(to: dir.appending(path: "\(m.row)\(m.partial ? ".partial" : "").emlx"))
            }
        }
        run(folder.appending(path: "MailData/Envelope Index"), s)
        run(accounts, [
            ("CREATE TABLE ZACCOUNT (Z_PK INTEGER PRIMARY KEY, ZPARENTACCOUNT INTEGER, ZACCOUNTDESCRIPTION VARCHAR, ZIDENTIFIER VARCHAR, ZUSERNAME VARCHAR)", []),
            ("INSERT INTO ZACCOUNT VALUES (1, NULL, 'Home', 'PARENT', 'me@example.org'), (2, 1, '', ?, '')", [account]),
        ])
    }

    // MARK: Messages

    public struct Message {
        public var chat: Int, from: String?, text: String, date: Date, read = true, attributed = false, reaction = false, attachment: String?
        public init(chat: Int, from: String?, text: String, date: Date, read: Bool = true, attributed: Bool = false, reaction: Bool = false, attachment: String? = nil) {
            (self.chat, self.from, self.text, self.date, self.read, self.attributed, self.reaction, self.attachment) = (chat, from, text, date, read, attributed, reaction, attachment)
        }
    }

    @available(macOS, deprecated: 10.13)
    static func archive(_ text: String) -> Data { NSArchiver.archivedData(withRootObject: NSAttributedString(string: text, attributes: [.init("__kIMMessagePartAttributeName"): 0])) }

    /// Archives a text as Messages does (the class is old but still the format).
    private protocol Archiver { func make(_ s: String) -> Data }
    private struct Old: Archiver {
        @available(macOS, deprecated: 10.13)
        func make(_ s: String) -> Data { FixtureDatabases.archive(s) }
    }

    public static func attributedBody(_ text: String) -> Data { (Old() as any Archiver).make(text) }

    /// chats: guid, name, members (one: a direct chat).
    public static func messages(_ file: URL, chats: [(String, String, [String])], _ messages: [Message]) {
        var s: [(String, [Any?])] = [
            ("CREATE TABLE chat (ROWID INTEGER PRIMARY KEY AUTOINCREMENT, guid TEXT, style INTEGER, chat_identifier TEXT, service_name TEXT, display_name TEXT)", []),
            ("CREATE TABLE handle (ROWID INTEGER PRIMARY KEY AUTOINCREMENT, id TEXT UNIQUE, service TEXT)", []),
            ("CREATE TABLE message (ROWID INTEGER PRIMARY KEY AUTOINCREMENT, guid TEXT, text TEXT, attributedBody BLOB, handle_id INTEGER DEFAULT 0, date INTEGER, error INTEGER DEFAULT 0, is_from_me INTEGER DEFAULT 0, is_read INTEGER DEFAULT 0, is_sent INTEGER DEFAULT 0, item_type INTEGER DEFAULT 0, associated_message_type INTEGER DEFAULT 0, cache_has_attachments INTEGER DEFAULT 0, date_retracted INTEGER DEFAULT 0)", []),
            ("CREATE TABLE chat_message_join (chat_id INTEGER, message_id INTEGER, message_date INTEGER, PRIMARY KEY (chat_id, message_id))", []),
            ("CREATE TABLE chat_handle_join (chat_id INTEGER, handle_id INTEGER)", []),
            ("CREATE TABLE attachment (ROWID INTEGER PRIMARY KEY, transfer_name TEXT, mime_type TEXT, hide_attachment INTEGER DEFAULT 0)", []),
            ("CREATE TABLE message_attachment_join (message_id INTEGER, attachment_id INTEGER)", []),
        ]
        for (i, c) in chats.enumerated() {
            s.append(("INSERT INTO chat VALUES (?,?,?,?,'iMessage',?)", [i + 1, c.0, c.2.count > 1 ? 43 : 45, c.2.count > 1 ? "chat\(i)" : c.2[0], c.1]))
            for h in c.2 {
                s.append(("INSERT OR IGNORE INTO handle (id, service) VALUES (?, 'iMessage')", [h]))
                s.append(("INSERT INTO chat_handle_join SELECT ?, ROWID FROM handle WHERE id = ?", [i + 1, h]))
            }
        }
        for (i, m) in messages.enumerated() {
            let n = i + 1, date = Int(m.date.timeIntervalSinceReferenceDate * 1e9)
            s.append(("INSERT INTO message (ROWID, guid, text, attributedBody, handle_id, date, is_from_me, is_read, is_sent, associated_message_type, cache_has_attachments) VALUES (?,?,?,?,coalesce((SELECT ROWID FROM handle WHERE id = ?), 0),?,?,?,1,?,?)",
                      [n, "M-\(n)", m.attributed ? nil : m.text, m.attributed ? attributedBody(m.text) : nil, m.from, date, m.from == nil ? 1 : 0, m.read ? 1 : 0, m.reaction ? 2000 : 0, m.attachment == nil ? 0 : 1]))
            s.append(("INSERT INTO chat_message_join VALUES (?,?,?)", [m.chat, n, date]))
            if let a = m.attachment {
                s.append(("INSERT INTO attachment (ROWID, transfer_name) VALUES (?,?)", [n, a]))
                s.append(("INSERT INTO message_attachment_join VALUES (?,?)", [n, n]))
            }
        }
        run(file, s)
    }

    /// What Messages writes when a text goes out (or fails to).
    public static func addSent(_ file: URL, chat: String, text: String, error: Int = 0) {
        let date = Int(Date().timeIntervalSinceReferenceDate * 1e9)
        run(file, [
            ("INSERT INTO message (guid, text, date, is_from_me, is_sent, error) VALUES (?,?,?,1,?,?)", [UUID().uuidString, text, date, error == 0 ? 1 : 0, error]),
            ("INSERT INTO chat_message_join SELECT c.ROWID, (SELECT max(ROWID) FROM message), ? FROM chat c WHERE c.guid = ?", [date, chat]),
        ])
    }
}
#endif
