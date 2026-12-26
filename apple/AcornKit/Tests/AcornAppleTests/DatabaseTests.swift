import Foundation
import Testing
@testable import AcornApple
import AppleFixtures

@Suite struct DatabaseTests {
    let dir: URL = {
        let d = FileManager.default.temporaryDirectory.appending(path: "acorn-apple-\(UUID())")
        try! FileManager.default.createDirectory(at: d, withIntermediateDirectories: true)
        return d
    }()
    let now = Date(timeIntervalSince1970: 1_780_000_000)

    private func notes(_ list: [FixtureDatabases.Note], scripts: RecordingScripts = RecordingScripts()) -> NotesDatabase {
        FixtureDatabases.notes(dir.appending(path: "n.sqlite"), list)
        return NotesDatabase(file: dir.appending(path: "n.sqlite"), scripts: scripts)
    }

    @Test func notesSearchAndRead() async throws {
        let scripts = RecordingScripts()
        let db = notes([
            .init(id: "A", title: "Café list", text: "Café list\nMilk\nBread \u{FFFC}", changed: now),
            .init(id: "B", title: "Work", text: "Work\nfirst\nthe door code", folder: 21, changed: now - 10),
            .init(id: "C", title: "Old", text: "Old\ncafe", folder: 22, changed: now - 20),
            .init(id: "D", title: "Gone", text: "Gone\ncafe", changed: now - 30, deleted: true),
            .init(id: "E", title: "Secret", text: "", changed: now - 40, locked: true),
        ], scripts: scripts)
        #expect(try db.search("", folder: "", limit: 9, cursor: "").items.map(\.id) == ["A", "B", "E"])
        #expect(try db.search("CAFE milk", folder: "", limit: 9, cursor: "").items.map(\.id) == ["A"])
        #expect(try db.search("door", folder: "work", limit: 9, cursor: "").items.map(\.id) == ["B"]) // only in the body
        #expect(throws: AppleDataError.self) { try db.search("", folder: "Nope", limit: 9, cursor: "") }
        let a = try #require(try db.note("A"))
        #expect(a.text == "Café list\nMilk\nBread [attachment]" && a.hasAttachments && a.folder == "Notes" && a.account == "iCloud" && a.created == now - 3600)
        let e = try #require(try db.note("E"))
        #expect(e.locked && e.text == nil)
        #expect(try db.note("nope") == nil)
        try await db.create(title: "A < B", text: "one\n\n<b>two</b>", folder: "Work")
        #expect(await scripts.sent.first?.arguments == ["<div><h1>A &lt; B</h1></div><div>one</div><div><br></div><div>&lt;b&gt;two&lt;/b&gt;</div>", "Work"])
    }

    @Test func notesPaging() throws {
        let db = notes((0..<25).map { .init(id: "N\($0)", title: "t", text: "t\nx", changed: now - Double($0 / 2)) }) // equal times
        var seen: [String] = [], cursor = ""
        repeat {
            let r = try db.search("", folder: "", limit: 10, cursor: cursor)
            seen += r.items.map(\.id)
            cursor = r.next
        } while !cursor.isEmpty
        #expect(seen.count == 25 && Set(seen).count == 25)
    }

    @Test func noPermissionAndOtherVersions() {
        let missing = NotesDatabase(file: dir.appending(path: "none.sqlite"), scripts: RecordingScripts())
        #expect(throws: AppleDataError(.permissionDenied)) { try missing.search("", folder: "", limit: 1, cursor: "") }
        try? Data("not a database, just some text that is long enough".utf8).write(to: dir.appending(path: "bad"))
        #expect { try Database(dir.appending(path: "bad")).all("SELECT 1 FROM message") { $0.int(0) } } throws: { ($0 as? AppleDataError)?.code == .failed }
    }

    private func mail(_ mails: [FixtureDatabases.Mail], scripts: RecordingScripts = RecordingScripts()) -> MailDatabase {
        FixtureDatabases.mail(dir.appending(path: "V10"), accounts: dir.appending(path: "acc"), mails)
        return MailDatabase(folder: dir.appending(path: "V10"), accounts: dir.appending(path: "acc"), scripts: scripts)
    }

    @Test func mailSearchAndRead() async throws {
        let scripts = RecordingScripts()
        let db = mail([
            .init(row: 12345, subject: "Re: Größe", from: ("Anna", "anna@example.org"), to: [("", "me@example.org"), ("Bo", "bo@example.org")], date: now, read: false, snippet: "short", source: "Content-Type: text/plain\n\nthe whole text"),
            .init(row: 12346, subject: "Copy", from: ("Anna", "anna@example.org"), date: now - 5, global: 7),
            .init(row: 12347, subject: "Copy", from: ("Anna", "anna@example.org"), date: now - 5, box: 4, global: 7, source: "Content-Type: text/plain\n\nfrom all mail"),
            .init(row: 9, subject: "Spam", from: ("X", "x@example.org"), date: now - 6, box: 3),
            .init(row: 10, subject: "Old one", from: ("Y", "y@example.org"), date: now - 90000, box: 5, flagged: true, source: "Content-Type: application/pdf; name=a.pdf\n\nx", partial: true),
            .init(row: 13, subject: "Photo", from: ("Z", "z@example.org"), date: now - 90001, box: 5, source: "Content-Type: image/jpeg; name=b.jpg\n\nx"),
            .init(row: 11, subject: "Deleted", from: ("Y", "y@example.org"), date: now, deleted: true),
        ], scripts: scripts)
        func ids(_ change: (inout MailQuery) -> Void) throws -> [String] {
            var q = MailQuery()
            change(&q)
            return try db.search(q).items.map(\.id)
        }
        #expect(try ids { _ in } == ["12345", "7", "10", "13"]) // no junk, nothing twice, nothing deleted
        #expect(try ids { $0.words = "größe anna" } == ["12345"])
        #expect(try ids { $0.to = "bo@" } == ["12345"])
        #expect(try ids { $0.from = "y@example" } == ["10"])
        #expect(try ids { $0.unread = true } == ["12345"] && ids { $0.flagged = true } == ["10"])
        #expect(try ids { $0.mailbox = "junk" } == ["9"] && ids { $0.mailbox = "all mail" } == ["7"])
        #expect(try ids { $0.account = "home" } == ["12345", "7"] && ids { $0.account = "On My Mac" } == ["10", "13"])
        #expect(try ids { $0.since = now - 5; $0.before = now } == ["7"])
        #expect(throws: AppleDataError.self) { try ids { $0.mailbox = "nope" } }
        let a = try #require(try db.mail("12345"))
        #expect(a.subject == "Re: Größe" && a.text == "the whole text" && !a.partial && a.to.map(\.address) == ["me@example.org", "bo@example.org"] && a.unread && a.account == "Home" && a.mailbox == "INBOX")
        #expect(try db.mail("7")?.text == "from all mail")
        let p = try #require(try db.mail("10"))
        #expect(p.partial && p.attachments == ["a.pdf"])
        // Only an attachment, but the whole file is here.
        let photo = try #require(try db.mail("13"))
        #expect(!photo.partial && photo.attachments == ["b.jpg"] && photo.text == "")
        #expect(try db.mail("999") == nil && db.mail("x") == nil)
        #expect(try db.mailboxes().map(\.name) == ["Archive", "INBOX", "Junk", "[Gmail]/All Mail", "Old Mail"])
        try await db.send(MailDraft(from: "", to: ["a@example.org"], cc: ["b@example.org"], bcc: [], subject: "S", text: "T"))
        #expect(await scripts.sent.first?.arguments == ["", "S", "T", "1", "1", "a@example.org", "b@example.org"])
    }

    @Test func mailPaging() throws {
        let db = mail((1...45).map { .init(row: $0, subject: "s\($0)", from: ("A", "a@example.org"), date: now - Double($0 / 3)) })
        var q = MailQuery(), seen: [String] = []
        q.limit = 20
        repeat {
            let r = try db.search(q)
            seen += r.items.map(\.id)
            q.cursor = r.next
        } while !q.cursor.isEmpty
        #expect(seen.count == 45 && Set(seen).count == 45)
    }

    private func messages(scripts: RecordingScripts = RecordingScripts()) -> MessagesDatabase {
        let file = dir.appending(path: "chat.db")
        FixtureDatabases.messages(file, chats: [("any;-;+491", "", ["+491"]), ("any;+;c", "Team", ["+491", "z@example.org"])], [
            .init(chat: 1, from: "+491", text: "Hello", date: now - 100, read: false),
            .init(chat: 1, from: nil, text: "Hi, lunch?", date: now - 90, attributed: true),
            .init(chat: 1, from: "+491", text: "Liked “Hi”", date: now - 80, reaction: true),
            .init(chat: 2, from: "z@example.org", text: "\u{FFFC}", date: now - 50, attachment: "photo.heic"),
            .init(chat: 2, from: "z@example.org", text: "Lunch at 12", date: now - 40, read: false, attributed: true),
        ])
        return MessagesDatabase(file: file, scripts: scripts, watch: .seconds(2)) { $0 == "+491" ? "Anna" : nil }
    }

    @Test func messagesRead() async throws {
        let db = messages()
        let chats = try await db.chats("", unread: false, limit: 9, cursor: "").items
        #expect(chats.map(\.name) == ["Team", "Anna"] && chats[1].lastText == "Hi, lunch?" && chats[1].lastFromUser && chats[1].unread == 1 && chats[0].group && chats[0].people.count == 2)
        #expect(try await db.chats("anna", unread: true, limit: 1, cursor: "").next == "1~any;+;c") // Anna is in both
        #expect(try await db.chat(with: "+491")?.id == "any;-;+491")
        #expect(try await db.chat("nope") == nil)
        let one = try await db.messages(chat: "any;-;+491", query: "", since: nil, before: nil, limit: 9, cursor: "").items
        #expect(one.map(\.text) == ["Hi, lunch?", "Hello"] && one[1].from.name == "Anna" && one[0].fromUser)
        let found = try await db.messages(chat: "", query: "LUNCH", since: nil, before: nil, limit: 1, cursor: "")
        #expect(found.items.map(\.text) == ["Lunch at 12"] && found.items[0].chatName == "Team")
        #expect(try await db.messages(chat: "", query: "LUNCH", since: nil, before: nil, limit: 1, cursor: found.next).items.map(\.text) == ["Hi, lunch?"])
        #expect(try await db.messages(chat: "any;+;c", query: "", since: nil, before: now - 45, limit: 9, cursor: "").items.first?.attachments == ["photo.heic"])
        #expect(try await db.messages(chat: "", query: "", since: now - 45, before: nil, limit: 9, cursor: "").items.count == 1)
        // Dates outside of what the database can hold.
        let first = try #require(Params.parse("0001-01-01T00:00:00Z")), last = try #require(Params.parse("9999-12-31T00:00:00Z"))
        #expect(try await db.messages(chat: "", query: "", since: first, before: last, limit: 9, cursor: "").items.count == 4)
    }

    @Test func messageTargetTakesNumbersAsPeopleWriteThem() async throws {
        var s = AppleSources()
        s.messages = messages()
        let a = AppleActions(sources: s)
        let known = try await a.run(.messageTarget, ["address": "+49 1"])
        #expect(known["id"]?.stringValue == "any;-;+491" && known["people"]?[0]?["name"]?.stringValue == "Anna")
        let new = try await a.run(.messageTarget, ["address": "+44 (20) 7946-0000"])
        #expect(new["people"]?[0]?["address"]?.stringValue == "+442079460000" && new["id"]?.stringValue == "")
    }

    @Test func messagesReportFailedDelivery() async throws {
        let file = dir.appending(path: "chat.db")
        try await messages(scripts: RecordingScripts { _, a in FixtureDatabases.addSent(file, chat: a[1], text: a[0]) }).send("ok", to: .chat("any;-;+491"))
        try FileManager.default.removeItem(at: file)
        let bad = messages(scripts: RecordingScripts { _, a in FixtureDatabases.addSent(file, chat: a[1], text: a[0], error: 22) })
        await #expect { try await bad.send("x", to: .chat("any;-;+491")) } throws: { ($0 as? AppleDataError)?.message.contains("could not deliver") == true }
    }

    /// The text is out: an error here would make the bot send it a second time.
    @Test func aSentMessageThatCannotBeCheckedIsNoFailure() async throws {
        let file = dir.appending(path: "chat.db")
        try await messages(scripts: RecordingScripts { _, _ in try! FileManager.default.removeItem(at: file) }).send("ok", to: .chat("any;-;+491"))
    }

    /// The user writes to somebody else at the same moment.
    @Test func onlyTheOwnMessageIsLookedAt() async throws {
        let file = dir.appending(path: "chat.db")
        try await messages(scripts: RecordingScripts { _, a in
            FixtureDatabases.addSent(file, chat: "any;-;+491", text: a[0])
            FixtureDatabases.addSent(file, chat: "any;+;c", text: "from the iPhone", error: 22)
        }).send("ok", to: .chat("any;-;+491"))
        try FileManager.default.removeItem(at: file)
        let refused = messages(scripts: RecordingScripts { _, a in
            FixtureDatabases.addSent(file, chat: "any;-;+491", text: a[0], error: 22)
            FixtureDatabases.addSent(file, chat: "any;+;c", text: "from the iPhone")
        })
        await #expect(throws: AppleDataError.self) { try await refused.send("ok", to: .address("+491")) }
    }
}
