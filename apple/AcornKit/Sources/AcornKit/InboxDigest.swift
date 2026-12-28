import Foundation

public struct InboxStack: Identifiable, Hashable, Sendable {
    public let id: String
    public let notes: [AcornNotification]

    public var newest: AcornNotification { notes[0] }
    public var older: ArraySlice<AcornNotification> { notes.dropFirst() }
    public var unreadIds: [String] { notes.filter { !$0.read }.map(\.id) }
}

public struct InboxDay: Identifiable, Hashable, Sendable {
    public let date: Date
    public let stacks: [InboxStack]
    public var id: Date { date }

    public init(date: Date, stacks: [InboxStack]) {
        self.date = date
        self.stacks = stacks
    }
}

public struct InboxDigest: Hashable, Sendable {
    public let new: [InboxStack]
    public let earlier: [InboxDay]

    public init(_ notes: [AcornNotification], calendar: Calendar = .current) {
        let sorted = notes.sorted { $0.createdAt > $1.createdAt }
        new = Self.stacks(sorted.filter { !$0.read }.sorted { $0.sortDate > $1.sortDate }, prefix: "new")
        var days: [(date: Date, notes: [AcornNotification])] = []
        for note in sorted where note.read {
            let day = calendar.startOfDay(for: note.createdAt)
            if days.last?.date == day { days[days.count - 1].notes.append(note) } else { days.append((day, [note])) }
        }
        earlier = days.map { InboxDay(date: $0.date, stacks: Self.stacks($0.notes, prefix: "\(Int($0.date.timeIntervalSince1970))")) }
    }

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
    public func reply(to note: AcornNotification, text: String, settling ids: [String]? = nil) async throws {
        guard let bot = bot(note.botId) else {
            throw AcornError(code: "bot_deleted", message: String(localized: "This bot was deleted, so it cannot get your reply."))
        }
        let said = PlainText.fromMarkdown(note.body)
        let quote = said.isEmpty ? note.title : said
        var ref: ReplyRef?
        var message = text
        if let item = note.itemId, (try? await api.item(item))?.threadId == bot.threadId {
            ref = ReplyRef(itemId: item, seq: 0, author: Author(type: .bot, id: bot.id, name: bot.name), quote: quote)
        } else {
            message = "> \(note.title)\n\n\(text)"
        }
        try thread(for: bot).post(MessageDraft(text: message, replyTo: ref))
        await markNotificationsRead(ids ?? [note.id])
    }
}
