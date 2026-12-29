import Foundation

public struct Reaction: Codable, Hashable, Sendable {
    public var emoji: String
    public var author: Author
    public var createdAt: Date?

    public init(emoji: String, author: Author, createdAt: Date? = nil) {
        self.emoji = emoji
        self.author = author
        self.createdAt = createdAt
    }
}

public struct ReactionGroup: Hashable, Identifiable, Sendable {
    public var emoji: String
    public var count: Int
    public var mine: Bool
    public var botNames: [String]
    public var id: String { emoji }
}

extension Item {
    public var reactionGroups: [ReactionGroup] {
        var groups: [ReactionGroup] = []
        for r in reactions {
            if let i = groups.firstIndex(where: { $0.emoji == r.emoji }) {
                groups[i].count += 1
                if r.author.type == .user { groups[i].mine = true }
                if r.author.type == .bot, let n = r.author.name { groups[i].botNames.append(n) }
            } else {
                groups.append(ReactionGroup(emoji: r.emoji, count: 1, mine: r.author.type == .user,
                                            botNames: r.author.type == .bot ? [r.author.name].compactMap { $0 } : []))
            }
        }
        return groups
    }

    public func hasUserReaction(_ emoji: String) -> Bool {
        reactions.contains { $0.emoji == emoji && $0.author.type == .user }
    }

    public var isMessage: Bool { isSentOrUnsentMessage && !isLocal }

    public var isSentOrUnsentMessage: Bool {
        switch kind {
        case .userMessage, .assistantMessage, .botMessage, .routineRun: return true
        default: return false
        }
    }

    public var replyTo: ReplyRef? {
        if case .userMessage(let d) = payload { return d.replyTo }
        return nil
    }
}

public enum QuickReactions {
    public static let emoji = ["👍", "❤️", "😂", "😮", "🙏", "👎"]
    public static let more: [(name: String, emoji: [String])] = [
        (String(localized: "Smileys"), ["😀", "😄", "😁", "😅", "🤣", "🙂", "😉", "😊", "😍", "🥰", "😘", "😎", "🤩", "🥳", "🤔", "🤨", "😐", "😑", "🙄",
                     "😏", "😬", "😌", "😴", "🤯", "😳", "🥺", "😢", "😭", "😤", "😡", "🤬", "😱", "😨", "🤗", "🤭", "🫡", "🫠", "🤐", "😇", "🤓"]),
        (String(localized: "Hands"), ["👏", "🙌", "👌", "🤌", "✌️", "🤞", "🤝", "👊", "✊", "💪", "👋", "🫶", "☝️", "👆", "👇", "👈", "👉", "🖐️", "✍️", "🫰"]),
        (String(localized: "Symbols"), ["✅", "❌", "⚠️", "❓", "❗", "💯", "🔥", "✨", "⭐", "🎉", "🎯", "💡", "📌", "🚀", "⏳", "👀", "💬", "🧠", "💤", "🆗"]),
        (String(localized: "Hearts"), ["🧡", "💛", "💚", "💙", "💜", "🖤", "🤍", "💔", "❣️", "💕"]),
        (String(localized: "Things"), ["☕", "🍕", "🍺", "🎂", "🌱", "🌞", "🌧️", "⚡", "🏠", "💻", "📱", "📧", "📅", "💰", "🛠️", "🐛", "📦", "🔒", "🔑", "🎵"]),
    ]
}
