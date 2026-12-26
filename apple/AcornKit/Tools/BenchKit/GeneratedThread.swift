import Foundation
import AcornKit

// MARK: - Generated thread

public nonisolated enum Gen {
    public static let longBot = "bot_long"
    public static let shortBot = "bot_short"
    public static let start = Date(timeIntervalSince1970: 1_790_000_000)

    public static func bot(_ id: String, name: String, handle: String, seed: Int) -> [String: Any] {
        ["id": id, "handle": handle, "name": name, "role": "Writes code", "avatar": ["colors": ["#8BC98A", "#3F8F6B", "#D8EFA0"], "seed": seed],
         "instructions": "", "brain": ["kind": "acp", "agentId": "claude-acp", "model": "claude-opus-5-5"],
         "permissions": [String: Any](), "approvalPreset": "balanced",
         "status": ["state": "idle"], "threadId": "thr_" + handle, "createdAt": "2026-10-01T09:00:00Z", "updatedAt": "2026-12-18T09:00:00Z",
         "unreadCount": 0, "lastActivityAt": id == longBot ? "2026-12-18T09:00:00Z" : "2026-12-17T09:00:00Z"]
    }

    public static let words = ["thread", "layout", "store", "cache", "window", "server", "route", "token", "stream", "anchor", "parser", "index",
                        "budget", "socket", "profile", "render", "commit", "branch", "signal", "buffer", "metric", "folder", "record", "queue"]
    public static func word(_ i: Int) -> String { words[(i &* 7 &+ 3) % words.count] }
    public static func sentence(_ i: Int, _ n: Int) -> String {
        let s = (0..<n).map { word(i &+ $0 &* 5) }.joined(separator: " ")
        return s.prefix(1).uppercased() + s.dropFirst() + "."
    }

    public static func code(_ i: Int, lines: Int) -> String {
        (0..<lines).map { l in
            switch l % 5 {
            case 0: return "func \(word(i + l))\(i)(_ value: Int) -> String {"
            case 1: return "    let \(word(i + l + 1)) = value * \(l + 2) // \(word(l)) step"
            case 2: return "    guard \(word(i + l)) > 0 else { return \"none\" }"
            case 3: return "    return \"\\(\(word(i + l + 1)))-\(i)\""
            default: return "}"
            }
        }.joined(separator: "\n")
    }

    public static func assistant(_ i: Int) -> String {
        var s = "## \(sentence(i, 4).dropLast())\n\n"
        s += "\(sentence(i, 14)) \(sentence(i + 1, 10)) See `\(word(i))\(i).swift` and **\(word(i + 2))**.\n\n"
        s += (0..<4).map { "- \(sentence(i + $0, 7))" }.joined(separator: "\n") + "\n\n"
        if i % 2 == 0 { s += "```swift\n\(code(i, lines: 12 + i % 9))\n```\n\n" }
        s += "\(sentence(i + 3, 18)) [Docs](https://example.com/\(i)).\n"
        if i % 5 == 0 { s += "\n| Name | Value |\n|---|---:|\n| \(word(i)) | \(i) |\n| \(word(i + 1)) | \(i * 2) |\n" }
        return s
    }

    /// About eight items a turn: a message, thinking, tool calls, the answer, the summary.
    public static func items(thread: String, botId: String, count: Int) -> [Item] {
        var out: [Item] = []
        var seq = 0
        var t = start
        var turn = 0
        let bot = Author(type: .bot, id: botId, name: "Long")
        func add(_ kind: ItemKind, _ author: Author, text: String?, data: JSONValue?, seconds: Double = 4, reactions: [Reaction] = []) {
            seq += 1
            out.append(Item(id: "itm_\(thread)_\(seq)", threadId: thread, seq: seq, turnId: "turn_\(turn)", kind: kind, author: author,
                            createdAt: t, updatedAt: t.addingTimeInterval(seconds), status: .done, text: text, data: data, reactions: reactions))
            t = t.addingTimeInterval(seconds + 3)
        }
        while out.count < count {
            turn += 1
            t = t.addingTimeInterval(Double(3600 + (turn % 7) * 900))
            let u: JSONValue = ["attachments": [], "voice": false]
            add(.userMessage, Author(type: .user, name: "You"), text: "\(sentence(turn, 9)) Can you check `\(word(turn))\(turn)`?", data: u,
                reactions: turn % 9 == 0 ? [Reaction(emoji: "👍", author: Author(type: .bot, id: botId))] : [])
            add(.thinking, bot, text: (0..<4).map { sentence(turn + $0, 12) }.joined(separator: " "), data: [:], seconds: 6)
            for c in 0..<(2 + turn % 3) {
                let big = (turn * 3 + c) % 13 == 0
                let output = big ? String(repeating: code(turn + c, lines: 40) + "\n", count: 20) : code(turn + c, lines: 8 + c * 6)
                let kind = ["read", "execute", "search", "edit"][c % 4]
                let call: JSONValue = ["toolCallId": .string("call_\(turn)_\(c)"), "title": .string("Read Sources/\(word(turn + c))/File\(turn).swift"),
                                       "kind": .string(kind), "status": "completed",
                                       "input": kind == "execute" ? ["command": .string("swift test --filter \(word(turn))")] : ["path": .string("Sources/File\(turn).swift")],
                                       "output": .string(output), "locations": [["path": .string("Sources/File\(turn).swift")]]]
                add(.toolCall, bot, text: nil, data: call, seconds: 1)
                if c == 0 && turn % 2 == 0 { add(.thinking, bot, text: sentence(turn + 9, 20), data: [:], seconds: 3) }
            }
            add(.assistantMessage, bot, text: assistant(turn), data: [:], seconds: 9,
                reactions: turn % 6 == 0 ? [Reaction(emoji: "❤️", author: Author(type: .user))] : [])
            add(.turnSummary, bot, text: nil, data: ["durationMs": .number(Double(20000 + turn * 37)), "toolCalls": .number(Double(2 + turn % 3)),
                                                    "brain": ["kind": "acp", "agentId": "claude-acp", "model": "claude-opus-5-5"],
                                                    "usage": ["inputTokens": .number(Double(18000 + turn)), "outputTokens": 1200]], seconds: 0)
        }
        return Array(out.prefix(count))
    }
}
