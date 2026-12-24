import Foundation

/// An emoji with the names people type for it (`:smile:`).
public struct NamedEmoji: Hashable, Sendable {
    public var emoji: String
    /// Its short names, the usual one first.
    public var names: [String]
    var about: String
    var words: [String]

    public var name: String { names.first ?? "" }
}

/// Finds emoji by name, for `:` in the message field.
public enum EmojiNames {
    public static let all: [NamedEmoji] = EmojiData.text.split(separator: "\n").compactMap { line in
        guard let space = line.firstIndex(of: " ") else { return nil }
        let parts = line[line.index(after: space)...].split(separator: "|", omittingEmptySubsequences: false)
        guard parts.count == 3 else { return nil }
        return NamedEmoji(emoji: String(line[..<space]), names: parts[0].split(separator: ",").map(String.init),
                          about: String(parts[1]), words: parts[2].split(separator: ",").map(String.init))
    }

    private static let byName: [String: String] = {
        var out: [String: String] = [:]
        for e in all { for n in e.names where out[n] == nil { out[n] = e.emoji } }
        return out
    }()

    /// The emoji with exactly this short name.
    public static func emoji(named name: String) -> String? { byName[name.lowercased()] }

    /// The best matches: a short name that starts with the text first (the
    /// ones people use most before the rest), then a word in a name, then
    /// what the emoji shows or stands for.
    public static func search(_ query: String, limit: Int = 24) -> [NamedEmoji] {
        let q = query.lowercased()
        guard !q.isEmpty else { return [] }
        var found: [(emoji: NamedEmoji, score: Int, place: Int)] = []
        for (i, e) in all.enumerated() {
            guard let s = score(q, e) else { continue }
            found.append((e, s + (common.contains(e.emoji) ? 15 : 0), i))
        }
        return found.sorted { ($0.score, -$0.place) > ($1.score, -$1.place) }.prefix(limit).map(\.emoji)
    }

    private static func score(_ q: String, _ e: NamedEmoji) -> Int? {
        var best = 0
        for n in e.names {
            if n == q { best = max(best, 100) }
            // The shorter name is nearer to what was typed.
            else if n.hasPrefix(q) { best = max(best, 80 - min(n.count - q.count, 20)) }
            else if n.contains("_" + q) { best = max(best, 45) }
        }
        if best < 50, e.words.contains(where: { $0.hasPrefix(q) }) { best = max(best, 50) }
        if best < 30, e.about.hasPrefix(q) || e.about.contains(" " + q) { best = 30 }
        return best > 0 ? best : nil
    }

    /// Often used, so they come before others that match as well.
    private static let common: Set<String> = [
        "😄", "😀", "😊", "🙂", "😉", "😂", "🤣", "😍", "😘", "😅", "😎", "🤔", "😢", "😭", "😡", "😱", "🥳", "🙄", "😴", "🤯", "😬", "🙈",
        "👍", "👎", "👏", "🙏", "💪", "👋", "👌", "🤝", "✌️", "🤞", "❤️", "💔", "🔥", "✨", "🎉", "🚀", "✅", "❌", "⚠️", "💡", "⭐", "💯",
        "👀", "☕", "🍕", "🍺", "🎂", "☀️", "🌧️", "🐛", "📅", "📎", "📝", "📌", "⏰", "💰", "🏠", "✈️", "🚗",
    ]
}
