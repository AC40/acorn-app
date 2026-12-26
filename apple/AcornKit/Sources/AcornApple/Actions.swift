import AcornKit
import Foundation

/// The actions of PROTOCOL.md ("Apple data"): the kind each one needs and
/// what the list on the device calls it.
enum AppleAction: String {
    case calendarList = "calendar_list", calendarEvents = "calendar_events", calendarEvent = "calendar_event"
    case calendarCreate = "calendar_event_create", calendarUpdate = "calendar_event_update", calendarDelete = "calendar_event_delete"
    case remindersList = "reminders_list", reminder, reminderCreate = "reminder_create", reminderUpdate = "reminder_update", reminderDelete = "reminder_delete"
    case contactFind = "contact_find", contact, contactCreate = "contact_create", contactUpdate = "contact_update"
    case noteSearch = "note_search", note, noteCreate = "note_create"
    case mailboxes = "mail_mailboxes", mailSearch = "mail_search", mail, mailSend = "mail_send"
    case messageChats = "message_chats", messageRead = "message_read", messageSearch = "message_search", messageTarget = "message_target", messageSend = "message_send"
    case location, health

    /// "apple_calendar_events" → .calendarEvents
    init?(request: String) {
        guard request.hasPrefix("apple_") else { return nil }
        self.init(rawValue: String(request.dropFirst(6)))
    }

    var kind: AppleKind {
        switch self {
        case .calendarList, .calendarEvents, .calendarEvent, .calendarCreate, .calendarUpdate, .calendarDelete: .calendar
        case .remindersList, .reminder, .reminderCreate, .reminderUpdate, .reminderDelete: .reminders
        case .contactFind, .contact, .contactCreate, .contactUpdate: .contacts
        case .noteSearch, .note, .noteCreate: .notes
        case .mailboxes, .mailSearch, .mail, .mailSend: .mail
        case .messageChats, .messageRead, .messageSearch, .messageTarget, .messageSend: .messages
        case .location: .location
        case .health: .health
        }
    }

    /// What it did, for the list of recent requests. Never any content.
    var summary: String {
        switch self {
        case .calendarList: "Looked at the list of calendars"
        case .calendarEvents: "Read events"
        case .calendarEvent: "Read an event"
        case .calendarCreate: "Added an event"
        case .calendarUpdate: "Changed an event"
        case .calendarDelete: "Deleted an event"
        case .remindersList: "Read reminders"
        case .reminder: "Read a reminder"
        case .reminderCreate: "Added a reminder"
        case .reminderUpdate: "Changed a reminder"
        case .reminderDelete: "Deleted a reminder"
        case .contactFind: "Searched contacts"
        case .contact: "Read a contact"
        case .contactCreate: "Added a contact"
        case .contactUpdate: "Changed a contact"
        case .noteSearch: "Searched notes"
        case .note: "Read a note"
        case .noteCreate: "Added a note"
        case .mailboxes: "Looked at the list of mailboxes"
        case .mailSearch: "Searched mail"
        case .mail: "Read a mail"
        case .mailSend: "Sent a mail"
        case .messageChats: "Looked at the list of chats"
        case .messageRead: "Read a chat"
        case .messageSearch: "Searched messages"
        case .messageTarget: "Looked up a chat"
        case .messageSend: "Sent a message"
        case .location: "Asked where you are"
        case .health: "Read Health data"
        }
    }
}

/// Answers one request from the sources.
struct AppleActions: Sendable {
    var sources: AppleSources

    private func need<T>(_ source: T?) throws -> T {
        guard let source else { throw AppleDataError(.unknownAction) }
        return source
    }

    private func found<T>(_ value: T?) throws -> T {
        guard let value else { throw AppleDataError(.notFound) }
        return value
    }

    private struct Items<T: Encodable>: Encodable { var items: [T]; var next = "" }

    func run(_ action: AppleAction, _ values: [String: JSONValue]) async throws -> JSONValue {
        let p = Params(values)
        switch action {
        case .calendarList: return try await JSONValue(encoding: Items(items: need(sources.calendar).calendars()))
        case .calendarEvents: return try await events(p)
        case .calendarEvent: return try await JSONValue(encoding: found(need(sources.calendar).event(p.id())))
        case .calendarCreate: return try await JSONValue(encoding: need(sources.calendar).create(EventDraft(p)))
        case .calendarUpdate: return try await JSONValue(encoding: need(sources.calendar).update(p.id(), EventDraft(p), future: p.text("scope") == "future"))
        case .calendarDelete:
            try await need(sources.calendar).delete(p.id(), future: p.text("scope") == "future")
            return .object([:])

        case .remindersList: return try await reminders(p)
        case .reminder: return try await JSONValue(encoding: found(need(sources.reminders).reminder(p.id())))
        case .reminderCreate: return try await JSONValue(encoding: need(sources.reminders).create(ReminderDraft(p)))
        case .reminderUpdate: return try await JSONValue(encoding: need(sources.reminders).update(p.id(), ReminderDraft(p)))
        case .reminderDelete:
            try await need(sources.reminders).delete(p.id())
            return .object([:])

        case .contactFind: return try await contacts(p)
        case .contact: return try await JSONValue(encoding: found(need(sources.contacts).contact(p.id())))
        case .contactCreate: return try await JSONValue(encoding: need(sources.contacts).create(ContactDraft(p)))
        case .contactUpdate: return try await JSONValue(encoding: need(sources.contacts).update(p.id(), ContactDraft(p)))

        case .noteSearch:
            struct Out: Encodable { var items: [NoteRecord]; var next: String; var missing: Int }
            let r = try await need(sources.notes).search(p.text("query"), folder: p.text("folder"), limit: p.limit(20, max: 100), cursor: p.text("cursor"))
            return try JSONValue(encoding: Out(items: r.items, next: r.next, missing: r.missing))
        case .note:
            var n = try await found(need(sources.notes).note(p.id()))
            if let text = n.text { (n.text, n.offset, n.length) = Self.part(text, p) }
            return try JSONValue(encoding: n)
        case .noteCreate:
            try await need(sources.notes).create(title: p.text("title"), text: p.text("text"), folder: p.text("folder"))
            return .object([:])

        case .mailboxes: return try await JSONValue(encoding: Items(items: need(sources.mail).mailboxes()))
        case .mailSearch:
            var q = MailQuery()
            (q.words, q.from, q.to, q.mailbox, q.account) = (p.text("query"), p.text("from"), p.text("to"), p.text("mailbox"), p.text("account"))
            (q.unread, q.flagged, q.limit, q.cursor) = (p.flag("unread"), p.flag("flagged"), p.limit(20, max: 100), p.text("cursor"))
            (q.since, q.before) = (try p.date("since"), try p.date("before"))
            let r = try await need(sources.mail).search(q)
            return try JSONValue(encoding: Items(items: r.items, next: r.next))
        case .mail:
            var m = try await found(need(sources.mail).mail(p.id()))
            if let text = m.text { (m.text, m.offset, m.length) = Self.part(text, p) }
            return try JSONValue(encoding: m)
        case .mailSend:
            let d = MailDraft(from: p.text("from"), to: p.texts("to") ?? [], cc: p.texts("cc") ?? [], bcc: p.texts("bcc") ?? [], subject: p.text("subject"), text: p.text("text"))
            guard !d.to.isEmpty else { throw AppleDataError(.invalid, "There is no recipient.") }
            try await need(sources.mail).send(d)
            return .object([:])

        case .messageChats:
            let r = try await need(sources.messages).chats(p.text("query"), unread: p.flag("unread"), limit: p.limit(20, max: 100), cursor: p.text("cursor"))
            return try JSONValue(encoding: Items(items: r.items, next: r.next))
        case .messageRead:
            struct Out: Encodable { var chat: ChatRecord; var items: [MessageRecord]; var next: String }
            let source = try need(sources.messages)
            let chat = try await found(source.chat(p.id("chat")))
            let r = try await source.messages(chat: chat.id, query: "", since: p.date("since"), before: p.date("before"), limit: p.limit(30, max: 200), cursor: p.text("cursor"))
            return try JSONValue(encoding: Out(chat: chat, items: r.items.reversed(), next: r.next))
        case .messageSearch:
            let r = try await need(sources.messages).messages(chat: "", query: p.id("query"), since: p.date("since"), before: p.date("before"), limit: p.limit(20, max: 100), cursor: p.text("cursor"))
            return try JSONValue(encoding: Items(items: r.items, next: r.next))
        case .messageTarget:
            let source = try need(sources.messages)
            if p.has("chat") { return try await JSONValue(encoding: found(source.chat(p.id("chat")))) }
            let address = Self.plainAddress(try p.id("address"))
            if let chat = try await source.chat(with: address) { return try JSONValue(encoding: chat) }
            var new = ChatRecord(id: "")
            new.people = [Person(name: await source.name(of: address), address: address)]
            return try JSONValue(encoding: new)
        case .messageSend:
            let text = p.text("text"), chat = p.text("chat"), address = Self.plainAddress(p.text("address"))
            guard !text.isEmpty, !chat.isEmpty || !address.isEmpty else { throw AppleDataError(.invalid, "Recipient or text is missing.") }
            try await need(sources.messages).send(text, to: chat.isEmpty ? .address(address) : .chat(chat))
            return .object([:])

        case .location: return try await JSONValue(encoding: need(sources.location).current())
        case .health:
            guard let from = Day(p.text("fromDay")), let to = Day(p.text("toDay")), from <= to else { throw AppleDataError(.invalid, "The days are not valid.") }
            return try await JSONValue(encoding: need(sources.health).read(p.texts("metrics") ?? [], from: from, to: to, zone: p.zone))
        }
    }

    /// "+49 170 / 123-45" → "+4917012345", as Messages writes numbers.
    static func plainAddress(_ s: String) -> String {
        s.contains("@") ? s.trimmingCharacters(in: .whitespaces).lowercased() : (s.contains("+") ? "+" : "") + s.filter(\.isNumber)
    }

    /// A long text in parts of `limit` characters.
    static func part(_ text: String, _ p: Params) -> (String, Int, Int) {
        let offset = min(max(p.int("offset") ?? 0, 0), text.count)
        return (String(text.dropFirst(offset).prefix(p.limit(12000, max: 40000))), offset, text.count)
    }

    private func events(_ p: Params) async throws -> JSONValue {
        let from = try p.required("from"), to = try p.required("to")
        guard let firstDay = Day(p.text("fromDay")), let lastDay = Day(p.text("toDay")) else { throw AppleDataError(.invalid, "The days are missing.") }
        let words = Words(p.text("query")), calendar = Words.fold(p.text("calendar"))
        let source = try need(sources.calendar)
        if !calendar.isEmpty {
            let names = try await source.calendars().map(\.name)
            guard names.contains(where: { Words.fold($0) == calendar }) else {
                throw AppleDataError(.invalid, "There is no calendar \"\(p.text("calendar"))\". Calendars: \(names.joined(separator: ", ")).")
            }
        }
        // An all-day event belongs to days, not to moments: read a day more
        // on both sides and compare the days.
        let all = try await source.events(from: from.addingTimeInterval(-86400), to: to.addingTimeInterval(86400)).filter { e in
            if e.allDay {
                guard let a = Day(e.firstDay), let b = Day(e.lastDay), a <= lastDay, b >= firstDay else { return false }
            } else {
                // An event without a length counts at its start.
                guard e.start < to, e.end > from || (e.start == e.end && e.start >= from) else { return false }
            }
            if !calendar.isEmpty, Words.fold(e.calendar) != calendar { return false }
            return words.match([e.title, e.location, e.notes, e.organizer] + e.attendees.map { $0.name + " " + $0.email })
        }
        let zone = p.zone
        func key(_ e: EventRecord) -> Date { e.allDay ? Day(e.firstDay)?.start(in: zone) ?? e.start : e.start }
        let sorted = all.map { (key($0), $0) }.sorted { a, b in
            if a.0 != b.0 { return a.0 < b.0 }
            if a.1.allDay != b.1.allDay { return a.1.allDay }
            return a.1.id < b.1.id
        }.map(\.1)
        let r = page(sorted, limit: p.limit(50, max: 200), cursor: p.text("cursor"), id: \.id)
        return try JSONValue(encoding: Items(items: r.items, next: r.next))
    }

    private func reminders(_ p: Params) async throws -> JSONValue {
        struct Out: Encodable { var items: [ReminderRecord]; var lists: [String]; var next: String }
        let source = try need(sources.reminders)
        let lists = try await source.lists(), list = Words.fold(p.text("list")), words = Words(p.text("query"))
        guard list.isEmpty || lists.contains(where: { Words.fold($0) == list }) else {
            throw AppleDataError(.invalid, "There is no list \"\(p.text("list"))\". Lists: \(lists.joined(separator: ", ")).")
        }
        let done: Bool? = switch p.text("state") { case "done": true; case "all": nil; default: false }
        let from = try p.date("dueFrom"), to = try p.date("dueTo"), fromDay = Day(p.text("dueFromDay")), toDay = Day(p.text("dueToDay")), zone = p.zone
        let all = try await source.reminders(done: done).filter { r in
            if !list.isEmpty, Words.fold(r.list) != list { return false }
            if from != nil || to != nil {
                if let day = Day(r.dueDay) {
                    if let fromDay, day < fromDay { return false }
                    if let toDay, day > toDay { return false }
                } else if let due = r.due {
                    if let from, due < from { return false }
                    if let to, due >= to { return false }
                } else { return false }
            }
            return words.match([r.title, r.notes])
        }
        func key(_ r: ReminderRecord) -> Date { r.due ?? Day(r.dueDay)?.start(in: zone) ?? .distantFuture }
        let sorted = all.sorted {
            if $0.done != $1.done { return !$0.done }
            if $0.done, $0.doneAt != $1.doneAt { return ($0.doneAt ?? .distantPast) > ($1.doneAt ?? .distantPast) }
            let a = key($0), b = key($1)
            return a != b ? a < b : ($0.title, $0.id) < ($1.title, $1.id)
        }
        let r = page(sorted, limit: p.limit(50, max: 200), cursor: p.text("cursor"), id: \.id)
        return try JSONValue(encoding: Out(items: r.items, lists: lists, next: r.next))
    }

    private func contacts(_ p: Params) async throws -> JSONValue {
        let query = try p.id("query"), words = Words(query)
        // "0170 1234567" and "+49 170 1234567" are one number: the last nine
        // digits decide. Fewer digits find a part of a number.
        let digits = String(query.filter(\.isNumber).drop { $0 == "0" }.suffix(9))
        let isNumber = digits.count >= 5 && !query.contains(where: \.isLetter)
        let all = try await need(sources.contacts).contacts().filter { c in
            if isNumber { return c.phones.contains { $0.value.filter(\.isNumber).contains(digits) } }
            return words.match([c.name, c.nickname, c.organization, c.jobTitle] + c.emails.map(\.value) + c.phones.map(\.value))
        }
        // Names that start with the query come first.
        let q = Words.fold(query)
        func rank(_ c: ContactRecord) -> Int {
            let n = Words.fold(c.name)
            return n == q ? 0 : n.hasPrefix(q) ? 1 : Words.fold(c.nickname) == q ? 1 : words.match([c.name]) ? 2 : 3
        }
        let sorted = all.map { (rank($0), $0) }.sorted { ($0.0, $0.1.name, $0.1.id) < ($1.0, $1.1.name, $1.1.id) }.map(\.1)
        let r = page(sorted, limit: p.limit(10, max: 50), cursor: p.text("cursor"), id: \.id)
        return try JSONValue(encoding: Items(items: r.items, next: r.next))
    }
}
