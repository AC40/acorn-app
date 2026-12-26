#if os(macOS)
import Foundation

/// Reads the Mail app's index and message files; sends with AppleScript.
public struct MailDatabase: MailSource {
    /// "~/Library/Mail/V10"
    let folder: URL
    /// The Mac's list of internet accounts, for their names.
    let accounts: URL
    let scripts: any ScriptRunner

    /// The newest "V…" folder: its number changes with macOS versions.
    public static var standardFolder: URL {
        let base = FileManager.default.homeDirectoryForCurrentUser.appending(path: "Library/Mail")
        let versions = (try? FileManager.default.contentsOfDirectory(atPath: base.path))?.compactMap { $0.hasPrefix("V") ? Int($0.dropFirst()) : nil } ?? []
        return base.appending(path: "V\(versions.max() ?? 10)")
    }

    public static var standardAccounts: URL { FileManager.default.homeDirectoryForCurrentUser.appending(path: "Library/Accounts/Accounts4.sqlite") }

    public init(folder: URL = MailDatabase.standardFolder, accounts: URL = MailDatabase.standardAccounts, scripts: any ScriptRunner = OSAScript()) {
        self.folder = folder
        self.accounts = accounts
        self.scripts = scripts
    }

    private func open() throws -> Database {
        let index = folder.appending(path: "MailData/Envelope Index")
        if !FileManager.default.fileExists(atPath: index.path), FileManager.default.isReadableFile(atPath: folder.deletingLastPathComponent().path) {
            throw AppleDataError(.failed, "The Mail app is not set up on this Mac.")
        }
        return try Database(index)
    }

    // MARK: Mailboxes

    struct Box {
        var row: Int64
        var url: String
        var account: String
        var path: [String]
        var total = 0, unread = 0
        var name: String { path.joined(separator: "/") }

        init?(row: Int64, url: String) {
            guard let c = URLComponents(string: url), let host = c.percentEncodedHost?.removingPercentEncoding else { return nil }
            (self.row, self.url, account) = (row, url, host)
            path = c.percentEncodedPath.split(separator: "/").map { String($0).removingPercentEncoding ?? String($0) }
            guard !path.isEmpty else { return nil }
        }

        /// Where the files of this mailbox are.
        func directory(in folder: URL) -> URL { path.reduce(folder.appending(path: account)) { $0.appending(path: $1 + ".mbox") } }

        /// Junk and trash are left out of a search in all mailboxes.
        var isTrash: Bool {
            let last = Words.fold(path.last ?? "")
            return ["junk", "spam", "trash", "deleted messages", "deleted items", "papierkorb", "geloschte elemente", "werbung", "corbeille", "indesirables", "papelera", "cestino"].contains { last.hasPrefix($0) }
        }
    }

    private func boxes(_ db: Database) throws -> [Int64: Box] {
        var out: [Int64: Box] = [:]
        try db.rows("SELECT ROWID, url, total_count, unread_count FROM mailboxes") { r in
            if var b = Box(row: r.int(0), url: r.text(1)) {
                (b.total, b.unread) = (Int(r.int(2)), Int(r.int(3)))
                out[b.row] = b
            }
            return true
        }
        return out
    }

    /// Account ids to names ("Work"), with the address when there is no name.
    private func accountNames() -> [String: String] {
        guard let db = try? Database(accounts) else { return [:] }
        let rows = try? db.all("""
        SELECT a.ZIDENTIFIER, coalesce(nullif(a.ZACCOUNTDESCRIPTION, ''), nullif(p.ZACCOUNTDESCRIPTION, ''), nullif(a.ZUSERNAME, ''), p.ZUSERNAME)
        FROM ZACCOUNT a LEFT JOIN ZACCOUNT p ON p.Z_PK = a.ZPARENTACCOUNT WHERE a.ZIDENTIFIER IS NOT NULL
        """) { ($0.text(0), $0.text(1)) }
        return Dictionary(rows ?? [], uniquingKeysWith: { a, _ in a })
    }

    private func name(_ box: Box, _ names: [String: String]) -> String {
        box.url.hasPrefix("local:") ? "On My Mac" : names[box.account].flatMap { $0.isEmpty ? nil : $0 } ?? "Account \(box.account.prefix(4))"
    }

    public func mailboxes() throws -> [MailboxInfo] {
        let names = accountNames()
        return try boxes(open()).values.map { MailboxInfo(name: $0.name, account: name($0, names), total: $0.total, unread: $0.unread) }
            .sorted { ($0.account, $0.name) < ($1.account, $1.name) }
    }

    // MARK: Searching

    /// The id is the one Mail gives a mail in all mailboxes, so it stays when
    /// the mail is moved.
    private static let columns = """
    m.ROWID, m.global_message_id, m.subject_prefix, s.subject, a.address, a.comment, m.date_received, m.mailbox, m.read, m.flagged, y.summary
    FROM messages m
    LEFT JOIN subjects s ON s.ROWID = m.subject
    LEFT JOIN addresses a ON a.ROWID = m.sender
    LEFT JOIN summaries y ON y.ROWID = m.summary
    """

    private func record(_ r: Database.Row, _ boxes: [Int64: Box], _ names: [String: String]) -> MailRecord {
        var m = MailRecord(id: String(r.int(1)), date: Date(timeIntervalSince1970: r.double(6)))
        m.subject = r.text(2) + r.text(3)
        m.from = Person(name: r.text(5), address: r.text(4))
        if let b = boxes[r.int(7)] { (m.mailbox, m.account) = (b.name, name(b, names)) }
        m.unread = r.int(8) == 0
        m.flagged = r.int(9) != 0
        m.snippet = r.text(10)
        return m
    }

    public func search(_ q: MailQuery) throws -> (items: [MailRecord], next: String) {
        let db = try open(), boxes = try boxes(db), names = accountNames()
        let mailbox = Words.fold(q.mailbox), account = Words.fold(q.account)
        var wanted = boxes.values.filter { b in
            if !mailbox.isEmpty, Words.fold(b.name) != mailbox, Words.fold(b.path.last ?? "") != mailbox { return false }
            return account.isEmpty || Words.fold(name(b, names)) == account
        }
        guard !wanted.isEmpty || (mailbox.isEmpty && account.isEmpty) else {
            throw AppleDataError(.invalid, "There is no such mailbox. Use mail_mailboxes for the names.")
        }
        if mailbox.isEmpty { wanted.removeAll(where: \.isTrash) }
        let list = wanted.map { String($0.row) }.joined(separator: ",")
        // "+" keeps SQLite from an index that finds rows fast but then has to
        // sort all of them: 12 s instead of 10 ms with 19 000 mails.
        var conditions = ["+m.deleted = 0", "+m.mailbox IN (\(list))"]
        var values: [Database.Value] = []
        if q.unread { conditions.append("m.read = 0") }
        if q.flagged { conditions.append("m.flagged = 1") }
        if let d = q.since { conditions.append("m.date_received >= ?"); values.append(.int(Int64(d.timeIntervalSince1970))) }
        if let d = q.before { conditions.append("m.date_received < ?"); values.append(.int(Int64(d.timeIntervalSince1970))) }
        let key = q.cursor.split(separator: "-").compactMap { Int64($0) }
        if key.count == 2 { conditions.append("(m.date_received, m.ROWID) < (?, ?)"); values += key.map { .int($0) } }

        let words = Words(q.words), from = Words(q.from), to = Words(q.to)
        var found: [(row: Int64, date: Int64, mail: MailRecord)] = []
        try db.rows("SELECT \(Self.columns) WHERE \(conditions.joined(separator: " AND ")) ORDER BY m.date_received DESC, m.ROWID DESC", values) { r in
            if !from.isEmpty, !from.match([r.text(4), r.text(5)]) { return true }
            if !words.isEmpty, !words.match([r.text(2), r.text(3), r.text(4), r.text(5), r.text(10)]) { return true }
            if !to.isEmpty {
                let people = try recipients(db, r.int(0))
                guard to.match((people.to + people.cc).flatMap { [$0.name, $0.address] }) else { return true }
            }
            // A label such as "All Mail" holds a mail a second time: take the first.
            let first = try db.all("SELECT min(ROWID) FROM messages WHERE global_message_id = ? AND +deleted = 0 AND +mailbox IN (\(list))", [.int(r.int(1))]) { $0.int(0) }.first
            guard first == r.int(0) else { return true }
            found.append((r.int(0), r.int(6), record(r, boxes, names)))
            return found.count <= q.limit
        }
        let more = found.count > q.limit
        found = Array(found.prefix(q.limit))
        for i in found.indices { found[i].mail.attachments = try attachments(db, found[i].row) }
        return (found.map(\.mail), more ? found.last.map { "\($0.date)-\($0.row)" } ?? "" : "")
    }

    private func recipients(_ db: Database, _ row: Int64) throws -> (to: [Person], cc: [Person]) {
        var to: [Person] = [], cc: [Person] = []
        try db.rows("SELECT r.type, a.address, a.comment FROM recipients r JOIN addresses a ON a.ROWID = r.address WHERE r.message = ? ORDER BY r.type, r.position", [.int(row)]) { r in
            let p = Person(name: r.text(2), address: r.text(1))
            switch r.int(0) { case 0: to.append(p); case 1: cc.append(p); default: break }
            return true
        }
        return (to, cc)
    }

    private func attachments(_ db: Database, _ row: Int64) throws -> [String] {
        try db.all("SELECT name FROM attachments WHERE message = ? AND name IS NOT NULL ORDER BY ROWID", [.int(row)]) { $0.text(0) }
    }

    // MARK: Reading

    public func mail(_ id: String) throws -> MailRecord? {
        guard let global = Int64(id) else { return nil }
        let db = try open(), boxes = try boxes(db), names = accountNames()
        var rows: [(Int64, Int64, MailRecord)] = []
        try db.rows("SELECT \(Self.columns) WHERE m.global_message_id = ? AND m.deleted = 0 ORDER BY m.ROWID", [.int(global)]) { r in
            rows.append((r.int(0), r.int(7), record(r, boxes, names)))
            return true
        }
        guard var out = rows.first?.2, let first = rows.first?.0 else { return nil }
        (out.to, out.cc) = try recipients(db, first)
        out.attachments = try attachments(db, first)
        out.partial = true
        // Any copy whose file is on this Mac will do; a whole one is best.
        for (row, box, _) in rows {
            guard let box = boxes[box], let file = Self.file(row, in: box.directory(in: folder)), let data = try? Data(contentsOf: file.url, options: .mappedIfSafe) else { continue }
            let mail = MIMEMessage(emlx: data)
            if out.text == nil || !file.partial { out.text = mail.text }
            if out.attachments.isEmpty { out.attachments = mail.attachments }
            if !file.partial || !mail.text.isEmpty { out.partial = false }
            if !file.partial { break }
        }
        if out.text == nil { out.text = out.snippet }
        return out
    }

    /// "<box>/<some id>/Data/<digits of row ÷ 1000, last first>/Messages/<row>.emlx"
    static func file(_ row: Int64, in box: URL) -> (url: URL, partial: Bool)? {
        let digits = row >= 1000 ? String(row / 1000).reversed().map { "\($0)/" }.joined() : ""
        let inner = ((try? FileManager.default.contentsOfDirectory(atPath: box.path)) ?? []).filter { !$0.hasSuffix(".mbox") && !$0.contains(".plist") }
        for dir in inner {
            for (suffix, partial) in [(".emlx", false), (".partial.emlx", true)] {
                let url = box.appending(path: "\(dir)/Data/\(digits)Messages/\(row)\(suffix)")
                if FileManager.default.fileExists(atPath: url.path) { return (url, partial) }
            }
        }
        return nil
    }

    // MARK: Sending

    public func send(_ d: MailDraft) async throws {
        let arguments = [d.from, d.subject, d.text, String(d.to.count), String(d.cc.count)] + d.to + d.cc + d.bcc
        _ = try await scripts.run(AppleScripts.sendMail, arguments, app: .mail)
    }
}
#endif
