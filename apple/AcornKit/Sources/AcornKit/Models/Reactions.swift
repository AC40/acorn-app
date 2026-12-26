import Foundation

/// One emoji on an item, by the user or a bot.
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

/// The reactions of one emoji on a message, as a chip shows them.
public struct ReactionGroup: Hashable, Identifiable, Sendable {
    public var emoji: String
    public var count: Int
    /// True when the user's own reaction is among them (the chip is marked
    /// and a tap takes it away).
    public var mine: Bool
    /// Names of the bots that reacted (for the tooltip).
    public var botNames: [String]
    public var id: String { emoji }
}

extension Item {
    /// Reactions grouped by emoji, in the order each emoji first came.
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

    /// True when the user has reacted with this emoji.
    public func hasUserReaction(_ emoji: String) -> Bool {
        reactions.contains { $0.emoji == emoji && $0.author.type == .user }
    }

    /// Items the user can reply to and react to.
    public var isMessage: Bool {
        switch kind {
        case .userMessage, .assistantMessage, .botMessage, .routineRun: return !isLocal
        default: return false
        }
    }

    /// The message this one answers, for a user message that is a reply.
    public var replyTo: ReplyRef? {
        if case .userMessage(let d) = payload { return d.replyTo }
        return nil
    }
}

/// The emoji offered first, in this order.
public enum QuickReactions {
    public static let emoji = ["👍", "❤️", "😂", "😮", "🙏", "👎"]
    /// More emoji for the full picker, by group.
    public static let more: [(name: String, emoji: [String])] = [
        (String(localized: "Smileys"), ["😀", "😄", "😁", "😅", "🤣", "🙂", "😉", "😊", "😍", "🥰", "😘", "😎", "🤩", "🥳", "🤔", "🤨", "😐", "😑", "🙄",
                     "😏", "😬", "😌", "😴", "🤯", "😳", "🥺", "😢", "😭", "😤", "😡", "🤬", "😱", "😨", "🤗", "🤭", "🫡", "🫠", "🤐", "😇", "🤓"]),
        (String(localized: "Hands"), ["👏", "🙌", "👌", "🤌", "✌️", "🤞", "🤝", "👊", "✊", "💪", "👋", "🫶", "☝️", "👆", "👇", "👈", "👉", "🖐️", "✍️", "🫰"]),
        (String(localized: "Symbols"), ["✅", "❌", "⚠️", "❓", "❗", "💯", "🔥", "✨", "⭐", "🎉", "🎯", "💡", "📌", "🚀", "⏳", "👀", "💬", "🧠", "💤", "🆗"]),
        (String(localized: "Hearts"), ["🧡", "💛", "💚", "💙", "💜", "🖤", "🤍", "💔", "❣️", "💕"]),
        (String(localized: "Things"), ["☕", "🍕", "🍺", "🎂", "🌱", "🌞", "🌧️", "⚡", "🏠", "💻", "📱", "📧", "📅", "💰", "🛠️", "🐛", "📦", "🔒", "🔑", "🎵"]),
    ]
}
