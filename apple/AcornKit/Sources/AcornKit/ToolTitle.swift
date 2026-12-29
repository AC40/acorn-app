import Foundation

public enum ToolTitle {
    public struct Display: Equatable, Sendable {
        public var title: String
        public var subtitle: String?
    }

    public static func display(title: String, server: String?, tool: String?) -> Display {
        guard let tool, !tool.isEmpty else {
            if title.hasPrefix("mcp__") {
                let parts = title.dropFirst(5).components(separatedBy: "__")
                if parts.count > 1, !parts[0].isEmpty { return display(title: "", server: parts[0], tool: parts.dropFirst().joined(separator: "_")) }
            }
            return Display(title: builtIn[title] ?? title, subtitle: nil)
        }
        let server = server ?? ""
        let generic = title.isEmpty || normalized(title) == normalized(tool) || normalized(title) == normalized(server + tool)
        let action = server == "acorn" ? acornAction(tool) : humanize(tool)
        return Display(title: generic ? action : title, subtitle: server.isEmpty ? nil : humanize(server, titleCase: true))
    }

    public static func humanize(_ name: String, titleCase: Bool = false) -> String {
        let words = name.split(whereSeparator: { $0 == "_" || $0 == "-" || $0 == "." || $0 == " " }).map { word -> String in
            let w = String(word)
            return acronyms.contains(w.lowercased()) ? w.uppercased() : w.lowercased()
        }
        guard !words.isEmpty else { return name }
        if titleCase { return words.map { $0 == $0.uppercased() ? $0 : $0.prefix(1).uppercased() + $0.dropFirst() }.joined(separator: " ") }
        let first = words[0]
        return ([first == first.uppercased() ? first : first.prefix(1).uppercased() + first.dropFirst()] + words.dropFirst()).joined(separator: " ")
    }

    static func acornAction(_ tool: String) -> String {
        if let title = appleTools[tool] ?? mailTools[tool] ?? botChatTools[tool] { return title }
        let parts = tool.split(separator: "_").map(String.init)
        guard parts.count == 2, verbs.contains(parts[1]) else { return humanize(tool) }
        return humanize(parts[1] + "_" + parts[0])
    }

    public static func approvalTitle(_ title: String, server: String?, tool: String?) -> String {
        guard let tool, !tool.isEmpty, title == tool || title.hasPrefix(tool + ":") else { return title }
        let rest = title.dropFirst(tool.count).drop { $0 == ":" }.trimmingCharacters(in: .whitespaces)
        let action = display(title: "", server: server, tool: tool).title
        return rest.isEmpty ? action : "\(action): \(rest)"
    }

    public static func shortPath(_ path: String) -> String {
        guard let range = path.range(of: #"^/.*?/bots/[^/]+/home(?=/|$)"#, options: .regularExpression) else { return path }
        return "~" + path[range.upperBound...]
    }

    private static func normalized(_ s: String) -> String { s.lowercased().filter { $0.isLetter || $0.isNumber } }

    private static let acronyms: Set<String> = ["ui", "url", "id", "mcp", "api", "pdf", "html", "sql", "ssh", "imap", "smtp", "dns", "ip"]
    private static let verbs: Set<String> = ["create", "list", "delete", "update", "save", "search", "get", "send", "message", "run", "read", "write", "set", "forget", "pin", "notify"]
    private static let botChatTools: [String: String] = ["bot_chat_read": String(localized: "Read the chat of a bot"), "bot_chat_search": String(localized: "Search the chats of your bots")]
    private static let builtIn: [String: String] = ["ToolSearch": String(localized: "Find tools"), "TodoWrite": String(localized: "Update plan")]
}

public enum ToolOutput {
    public static func unfenced(_ text: String) -> (code: String, language: String?) {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        var lines = trimmed.components(separatedBy: "\n")
        guard lines.count >= 2, let first = lines.first, first.hasPrefix("```"),
              lines.last?.trimmingCharacters(in: .whitespaces) == "```" else { return (text, nil) }
        guard !lines.dropFirst().dropLast().contains(where: { $0.hasPrefix("```") }) else { return (text, nil) }
        lines.removeFirst()
        lines.removeLast()
        let language = first.dropFirst(3).trimmingCharacters(in: .whitespaces)
        return (lines.joined(separator: "\n"), language.isEmpty ? nil : language)
    }
}
