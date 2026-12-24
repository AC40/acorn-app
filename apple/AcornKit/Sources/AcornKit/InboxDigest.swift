import Foundation

/// Notes with the same title from the same bot: the runs of one routine.
/// The inbox shows them as one entry, the newest first.
public struct InboxStack: Identifiable, Hashable, Sendable {
    public let id: String
    /// Newest first, never empty.
    public let notes: [AcornNotification]

    public var newest: AcornNotification { notes[0] }
    public var older: ArraySlice<AcornNotification> { notes.dropFirst() }
    public var unreadIds: [String] { notes.filter { !$0.read }.map(\.id) }
}

/// The read notes of one day.
public struct InboxDay: Identifiable, Hashable, Sendable {
    /// The start of the day.
    public let date: Date
    public let stacks: [InboxStack]
    public var id: Date { date }

    public init(date: Date, stacks: [InboxStack]) {
        self.date = date
        self.stacks = stacks
    }
}

/// How the inbox orders its notes: new ones first, whatever their day, then
/// the read ones by day.
public struct InboxDigest: Hashable, Sendable {
    public let new: [InboxStack]
    public let earlier: [InboxDay]

    public init(_ notes: [AcornNotification], calendar: Calendar = .current) {
        let sorted = notes.sorted { $0.createdAt > $1.createdAt }
        // A note whose snooze is over is new again: it stands where it came back.
        new = Self.stacks(sorted.filter { !$0.read }.sorted { $0.sortDate > $1.sortDate }, prefix: "new")
        var days: [(date: Date, notes: [AcornNotification])] = []
        for note in sorted where note.read {
            let day = calendar.startOfDay(for: note.createdAt)
            if days.last?.date == day { days[days.count - 1].notes.append(note) } else { days.append((day, [note])) }
        }
        earlier = days.map { InboxDay(date: $0.date, stacks: Self.stacks($0.notes, prefix: "\(Int($0.date.timeIntervalSince1970))")) }
    }

    /// `prefix` keeps the id of a stack the same when a newer note joins it.
    private static func stacks(_ notes: [AcornNotification], prefix: String) -> [InboxStack] {
        struct Key: Hashable { var bot: String?; var title: String }
        var order: [Key] = []
        var groups: [Key: [AcornNotification]] = [:]
        for note in notes {
            let key = Key(bot: note.botId, title: note.title)
            if groups[key] == nil { order.append(key) }
            groups[key, default: []].append(note)
        }
        return order.map { InboxStack(id: "\(prefix)|\($0.bot ?? "")|\($0.title)", notes: groups[$0] ?? []) }
    }
}

extension AcornStore {
    /// Answers a note in its bot's thread. The bot gets the text of the note
    /// as the quoted part: a routine's note points at the marker of its run,
    /// which has no text of its own. Then `settling` (else the note) counts as read.
    public func reply(to note: AcornNotification, text: String, settling ids: [String]? = nil) async throws {
        guard let bot = bot(note.botId) else {
            throw AcornError(code: "bot_deleted", message: "This bot was deleted, so it cannot get your reply.")
        }
        let said = PlainText.fromMarkdown(note.body)
        let quote = said.isEmpty ? note.title : said
        var ref: ReplyRef?
        var message = text
        var item = note.itemId
        // A note the bot sent from a group points into the group's thread; the
        // answer goes to the bot's own chat, which cannot point there. (An
        // older server cannot look items up, and has no such notes.)
        if let id = item, let there = try? await api.item(id), there.threadId != bot.threadId { item = nil }
        if let item {
            ref = ReplyRef(itemId: item, seq: 0, author: Author(type: .bot, id: bot.id, name: bot.name), quote: quote)
        } else {
            // A note the bot sent on its own has no message to point at.
            message = "> \(note.title)\n\n\(text)"
        }
        try await thread(for: bot).send(text: message, replyTo: ref)
        await markNotificationsRead(ids ?? [note.id])
    }
}
