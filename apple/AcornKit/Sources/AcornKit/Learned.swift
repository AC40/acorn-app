import Foundation

// What the bots learned lately (`GET /api/memories/recent`), and "forget this"
// by the user (`POST /api/bots/{id}/forget`).

/// One memory that is new or has changed, with what it was before.
public struct Learned: Decodable, Hashable, Identifiable, Sendable {
    public var memory: Memory
    /// It has an older value.
    public var changed: Bool
    /// The older memory that a report stands next to.
    public var instead: Memory?
    public var id: String { memory.id }

    private enum Keys: String, CodingKey { case change, instead }

    public init(from decoder: any Decoder) throws {
        memory = try Memory(from: decoder)
        let c = try decoder.container(keyedBy: Keys.self)
        changed = try c.decode(Lenient<String>.self, forKey: .change).wrappedValue == "changed"
        instead = try c.decode(Lenient<Memory?>.self, forKey: .instead).wrappedValue
    }

    public enum Before: Hashable, Sendable {
        /// The text of the older memory.
        case memory(String)
        /// A line of the memory's own past: "until 3 Mar 2027: Kita ends at 15:00".
        case past(String)
    }

    /// What it said before, the newest first.
    public var before: [Before] {
        let past = (memory.past ?? "").split(separator: "\n").map { Before.past(String($0)) }
        return (instead.map { [.memory($0.content)] } ?? []) + past
    }
}

public struct ForgetInput: Encodable, Hashable, Sendable {
    public var words: [String]
    public var sure: Bool
    public init(words: [String], sure: Bool = false) {
        self.words = words
        self.sure = sure
    }

    /// One value a line; empty lines and doubles do not count.
    public static func words(_ text: String) -> [String] {
        var seen = Set<String>()
        return text.split(whereSeparator: \.isNewline).map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty && seen.insert($0.lowercased()).inserted }
    }
}

/// Where something was forgotten, and who still has it.
public struct Forgotten: Decodable, Hashable, Sendable {
    @Lenient public var memories: [Memory]
    @Lenient public var work: Int
    @Lenient public var messages: Int
    @Lenient public var files: [String]
    @Lenient public var filesLeft: [String]
    @Lenient public var otherBots: [String]
}

extension APIClient {
    public func learned(bot: String, days: Int = 7) async throws -> [Learned] {
        try await request(.get, "/api/memories/recent", query: [URLQueryItem(name: "botId", value: bot), URLQueryItem(name: "days", value: "\(days)")])
    }
    public func forget(bot: String, _ input: ForgetInput) async throws -> Forgotten { try await request(.post, "/api/bots/\(Self.esc(bot))/forget", body: input) }
}
