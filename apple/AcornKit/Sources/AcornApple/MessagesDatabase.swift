#if os(macOS)
import Foundation

/// Reads the Messages app's database (Messages has no script command to read);
/// sends with AppleScript and then looks in the database whether it went out.
public struct MessagesDatabase: MessageSource {
    let file: URL
    let scripts: any ScriptRunner
    /// The name of a number or address, when the user shares contacts too.
    let name: @Sendable (String) async -> String?
    /// How long to look for the result of a sent message.
    let watch: Duration

    public static var standardFile: URL { FileManager.default.homeDirectoryForCurrentUser.appending(path: "Library/Messages/chat.db") }

    public init(file: URL = MessagesDatabase.standardFile, scripts: any ScriptRunner = OSAScript(), watch: Duration = .seconds(6), name: @escaping @Sendable (String) async -> String? = { _ in nil }) {
        self.file = file
        self.scripts = scripts
        self.watch = watch
        self.name = name
    }

    /// Nanoseconds since 2001.
    private static func date(_ n: Int64) -> Date { Date(timeIntervalSinceReferenceDate: Double(n) / 1e9) }
    /// The time comes from the model: a far year does not fit in 64 bits.
    private static func stamp(_ d: Date) -> Int64 {
        let n = d.timeIntervalSinceReferenceDate * 1e9
        return Int64(exactly: n.rounded()) ?? (n < 0 ? .min : .max)
    }

    /// Real messages: no reactions, no "X named the group", nothing taken back.
    private static let real = "coalesce(m.item_type, 0) = 0 AND coalesce(m.associated_message_type, 0) NOT BETWEEN 1000 AND 3999 AND coalesce(m.date_retracted, 0) = 0"

    private static func body(_ r: Database.Row, text: Int32, attributed: Int32) -> String {
        let t = r.isNull(text) ? "" : r.text(text)
        return (t.isEmpty ? r.data(attributed).flatMap(TypedStream.string) ?? "" : t).replacingOccurrences(of: "\u{FFFC}", with: "").trimmingCharacters(in: .whitespacesAndNewlines)
    }

    // MARK: Chats

    private struct Chat { var row: Int64; var last: Int64; var record: ChatRecord }

    private func chats(_ db: Database, where condition: String, _ values: [Database.Value]) async throws -> [Chat] {
        var list = try db.all("""
        SELECT c.ROWID, c.guid, c.display_name, c.chat_identifier, c.style, c.service_name,
          (SELECT m.ROWID FROM chat_message_join j JOIN message m ON m.ROWID = j.message_id WHERE j.chat_id = c.ROWID AND \(Self.real) ORDER BY j.message_date DESC LIMIT 1),
          (SELECT count(*) FROM chat_message_join j JOIN message m ON m.ROWID = j.message_id WHERE j.chat_id = c.ROWID AND m.is_read = 0 AND m.is_from_me = 0 AND \(Self.real))
        FROM chat c WHERE \(condition)
        """, values) { r -> Chat in
            var c = ChatRecord(id: r.text(1))
            c.name = r.text(2)
            c.group = r.int(4) == 43
            c.service = r.text(5)
            c.unread = Int(r.int(7))
            if !c.group { c.people = [Person(address: r.text(3))] }
            return Chat(row: r.int(0), last: r.int(6), record: c)
        }
        for i in list.indices {
            try db.rows("SELECT m.date, m.text, m.attributedBody, m.is_from_me, m.cache_has_attachments FROM message m WHERE m.ROWID = ?", [.int(list[i].last)]) { r in
                list[i].last = r.int(0)
                list[i].record.lastDate = Self.date(r.int(0))
                let text = Self.body(r, text: 1, attributed: 2)
                list[i].record.lastText = text.isEmpty && r.int(4) != 0 ? "[attachment]" : String(text.prefix(200))
                list[i].record.lastFromUser = r.int(3) != 0
                return false
            }
            if list[i].record.group {
                list[i].record.people = try db.all("SELECT h.id FROM chat_handle_join j JOIN handle h ON h.ROWID = j.handle_id WHERE j.chat_id = ? ORDER BY h.id", [.int(list[i].row)]) { Person(address: $0.text(0)) }
            }
            for p in list[i].record.people.indices { list[i].record.people[p].name = await name(list[i].record.people[p].address) ?? "" }
            if list[i].record.name.isEmpty {
                list[i].record.name = list[i].record.people.map { $0.name.isEmpty ? $0.address : $0.name }.joined(separator: ", ")
            }
        }
        return list
    }

    public func chats(_ query: String, unread: Bool, limit: Int, cursor: String) async throws -> (items: [ChatRecord], next: String) {
        let words = Words(query), db = try Database(file)
        let all = try await chats(db, where: "1", []).filter { c in
            c.record.lastDate != nil && (!unread || c.record.unread > 0) && words.match([c.record.name] + c.record.people.flatMap { [$0.name, $0.address] })
        }.sorted { ($0.last, $0.row) > ($1.last, $1.row) }.map(\.record)
        return page(all, limit: limit, cursor: cursor, id: \.id)
    }

    public func chat(_ id: String) async throws -> ChatRecord? { try await chats(Database(file), where: "c.guid = ?", [.text(id)]).first?.record }

    public func chat(with address: String) async throws -> ChatRecord? {
        try await chats(Database(file), where: "c.style != 43 AND c.chat_identifier = ? COLLATE NOCASE", [.text(address)]).max { $0.last < $1.last }?.record
    }

    public func name(of address: String) async -> String { await name(address) ?? "" }

    // MARK: Messages

    public func messages(chat: String, query: String, since: Date?, before: Date?, limit: Int, cursor: String) async throws -> (items: [MessageRecord], next: String) {
        let db = try Database(file), words = Words(query)
        var conditions = [Self.real], values: [Database.Value] = []
        if !chat.isEmpty { conditions.append("c.guid = ?"); values.append(.text(chat)) }
        if let since { conditions.append("j.message_date >= ?"); values.append(.int(Self.stamp(since))) }
        if let before { conditions.append("j.message_date < ?"); values.append(.int(Self.stamp(before))) }
        let key = cursor.split(separator: "-").compactMap { Int64($0) }
        if key.count == 2 { conditions.append("(j.message_date, m.ROWID) < (?, ?)"); values += key.map { .int($0) } }
        var found: [(row: Int64, date: Int64, message: MessageRecord)] = []
        try db.rows("""
        SELECT m.ROWID, m.guid, m.date, m.text, m.attributedBody, m.is_from_me, h.id, c.guid, m.cache_has_attachments
        FROM chat_message_join j JOIN message m ON m.ROWID = j.message_id JOIN chat c ON c.ROWID = j.chat_id LEFT JOIN handle h ON h.ROWID = m.handle_id
        WHERE \(conditions.joined(separator: " AND ")) ORDER BY j.message_date DESC, m.ROWID DESC
        """, values) { r in
            var m = MessageRecord(id: r.text(1), date: Self.date(r.int(2)))
            m.text = Self.body(r, text: 3, attributed: 4)
            if !words.isEmpty, !words.match([m.text]) { return true }
            if found.last?.row == r.int(0) { return true } // the same message in two chats
            m.fromUser = r.int(5) != 0
            if !m.fromUser { m.from.address = r.text(6) }
            m.chat = r.text(7)
            if r.int(8) != 0 {
                m.attachments = try db.all("SELECT coalesce(a.transfer_name, a.mime_type, 'file') FROM message_attachment_join x JOIN attachment a ON a.ROWID = x.attachment_id WHERE x.message_id = ? AND coalesce(a.hide_attachment, 0) = 0", [.int(r.int(0))]) { $0.text(0) }
            }
            if m.text.isEmpty, m.attachments.isEmpty { return true }
            found.append((r.int(0), r.int(2), m))
            return found.count <= limit
        }
        let more = found.count > limit
        found = Array(found.prefix(limit))
        var names: [String: String] = [:]
        for i in found.indices {
            let m = found[i].message
            if !m.fromUser { found[i].message.from.name = await name(m.from.address) ?? "" }
            if chat.isEmpty {
                if names[m.chat] == nil { names[m.chat] = try await self.chat(m.chat)?.name ?? "" }
                found[i].message.chatName = names[m.chat] ?? ""
            }
        }
        return (found.map(\.message), more ? found.last.map { "\($0.date)-\($0.row)" } ?? "" : "")
    }

    // MARK: Sending

    public func send(_ text: String, to recipient: MessageRecipient) async throws {
        let last = try Database(file).all("SELECT coalesce(max(ROWID), 0) FROM message") { $0.int(0) }.first ?? 0
        let target = switch recipient { case .chat(let id): [id, ""]; case .address(let address): ["", address] }
        _ = try await scripts.run(AppleScripts.sendMessage, [text] + target, app: .messages)
        // Messages takes every text and finds out later that nobody is there.
        // The text is out by now, so a database that cannot be read is no
        // failure: the bot would send the text a second time.
        let end = ContinuousClock.now + watch
        while ContinuousClock.now < end {
            let mine = try? Database(file).all("""
            SELECT m.error, m.is_sent, c.guid, c.chat_identifier FROM message m JOIN chat_message_join j ON j.message_id = m.ROWID JOIN chat c ON c.ROWID = j.chat_id
            WHERE m.ROWID > ? AND m.is_from_me = 1 ORDER BY m.ROWID DESC
            """, [.int(last)]) { (error: $0.int(0), sent: $0.int(1), chat: $0.text(2), address: $0.text(3)) }
                // The user may write to somebody else at this moment.
                .first { m in
                    switch recipient {
                    case .chat(let id): m.chat == id
                    case .address(let address): ContactNames.key(m.address) == ContactNames.key(address)
                    }
                }
            if let mine {
                if mine.error != 0 { throw AppleDataError(.failed, "Messages could not deliver it: the address may not use iMessage. The message is in Messages with a red mark. Tell the user.") }
                if mine.sent != 0 { return }
            }
            try await Task.sleep(for: .milliseconds(250))
        }
    }
}

/// The text of an archived attributed string (`attributedBody`), in the old
/// "typedstream" format that Messages still writes.
enum TypedStream {
    static func string(_ data: Data) -> String? {
        let b = [UInt8](data)
        guard let name = find("NSString", in: b) ?? find("NSMutableString", in: b) else { return nil }
        // After the class comes "+" (a byte string), its length and its bytes.
        guard var i = b[name...].firstIndex(of: 0x2B) else { return nil }
        i += 1
        guard i < b.count else { return nil }
        var length = Int(b[i])
        i += 1
        let width = length == 0x81 ? 2 : length == 0x82 ? 4 : 0
        if width > 0 {
            guard i + width <= b.count else { return nil }
            length = (0..<width).reduce(0) { $0 | Int(b[i + $1]) << (8 * $1) }
            i += width
        }
        guard length <= b.count - i else { return nil }
        return String(decoding: b[i..<(i + length)], as: UTF8.self)
    }

    private static func find(_ text: String, in b: [UInt8]) -> Int? {
        let t = Array(text.utf8)
        guard b.count > t.count else { return nil }
        return (0..<(b.count - t.count)).first { p in b[p] == t[0] && t.indices.allSatisfy { b[p + $0] == t[$0] } }.map { $0 + t.count }
    }
}
#endif
