import Foundation

public protocol CalendarSource: Sendable {
    func calendars() async throws -> [CalendarInfo]
    func events(from: Date, to: Date) async throws -> [EventRecord]
    func event(_ id: String) async throws -> EventRecord?
    func create(_ draft: EventDraft) async throws -> EventRecord
    func update(_ id: String, _ draft: EventDraft, future: Bool) async throws -> EventRecord
    func delete(_ id: String, future: Bool) async throws
}

public protocol ReminderSource: Sendable {
    func lists() async throws -> [String]
    func reminders(done: Bool?) async throws -> [ReminderRecord]
    func reminder(_ id: String) async throws -> ReminderRecord?
    func create(_ draft: ReminderDraft) async throws -> ReminderRecord
    func update(_ id: String, _ draft: ReminderDraft) async throws -> ReminderRecord
    func delete(_ id: String) async throws
}

public protocol ContactSource: Sendable {
    func contacts() async throws -> [ContactRecord]
    func contact(_ id: String) async throws -> ContactRecord?
    func create(_ draft: ContactDraft) async throws -> ContactRecord
    func update(_ id: String, _ draft: ContactDraft) async throws -> ContactRecord
}

public protocol NoteSource: Sendable {
    func search(_ query: String, folder: String, limit: Int, cursor: String) async throws -> (items: [NoteRecord], next: String, missing: Int)
    func note(_ id: String) async throws -> NoteRecord?
    func create(title: String, text: String, folder: String) async throws
}

public protocol MailSource: Sendable {
    func mailboxes() async throws -> [MailboxInfo]
    func search(_ query: MailQuery) async throws -> (items: [MailRecord], next: String)
    func mail(_ id: String) async throws -> MailRecord?
    func send(_ draft: MailDraft) async throws
}

public protocol MessageSource: Sendable {
    func chats(_ query: String, unread: Bool, limit: Int, cursor: String) async throws -> (items: [ChatRecord], next: String)
    func chat(_ id: String) async throws -> ChatRecord?
    func chat(with address: String) async throws -> ChatRecord?
    func name(of address: String) async -> String
    func messages(chat: String, query: String, since: Date?, before: Date?, limit: Int, cursor: String) async throws -> (items: [MessageRecord], next: String)
    func send(_ text: String, to recipient: MessageRecipient) async throws
}

public enum MessageRecipient: Hashable, Sendable {
    case chat(String)
    case address(String)
}

public protocol LocationSource: Sendable { func current() async throws -> Place }

public protocol HealthSource: Sendable {
    func read(_ metrics: [String], from: Day, to: Day, zone: TimeZone) async throws -> HealthDays
}

public struct AppleSources: Sendable {
    public var calendar: (any CalendarSource)?
    public var reminders: (any ReminderSource)?
    public var contacts: (any ContactSource)?
    public var notes: (any NoteSource)?
    public var mail: (any MailSource)?
    public var messages: (any MessageSource)?
    public var location: (any LocationSource)?
    public var health: (any HealthSource)?
    public init() {}
}
