import Foundation

/// Turns what people copy from an MCP server's instructions into a
/// connection: a URL, a command line, or a JSON config snippet.
///
/// Server docs give one of these forms:
/// - `https://mcp.example.com/mcp`
/// - `npx -y @acme/mcp-server --flag` (also with `KEY=value` in front)
/// - `claude mcp add --transport http acme https://mcp.example.com/mcp`
/// - `{"mcpServers": {"acme": {"command": "npx", "args": ["-y", "@acme/mcp"], "env": {"KEY": "…"}}}}`
public enum ConnectionPaste {
    /// The connection a pasted text describes, or nil when it is not one of the known forms.
    public static func parse(_ text: String) -> ConnectionInput? {
        let text = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return nil }
        if text.hasPrefix("{") || text.hasPrefix("\"") { return fromJSON(text) }
        if let url = httpURL(text), !text.contains(where: \.isWhitespace) {
            return ConnectionInput(name: name(forURL: url), transport: .http, url: text)
        }
        return fromCommand(tokens(text))
    }

    // MARK: URL

    private static func httpURL(_ s: String) -> URL? {
        guard let u = URL(string: s), let scheme = u.scheme?.lowercased(), scheme == "https" || scheme == "http", u.host() != nil else { return nil }
        return u
    }

    /// "Executor" for `https://mcp.executor.sh/mcp`: the name of the site, without `mcp.`, `api.` and the ending.
    public static func name(forURL url: URL) -> String {
        guard let host = url.host()?.lowercased() else { return String(localized: "Server") }
        if host == "localhost" || host.allSatisfy({ $0.isNumber || $0 == "." || $0 == ":" }) { return String(localized: "Local server") }
        var labels = host.split(separator: ".").map(String.init)
        if labels.count > 1 { labels.removeLast() }
        // Two-part endings such as co.uk.
        if labels.count > 1, ["co", "com", "org", "net", "ac"].contains(labels.last!), labels.count > 2 { labels.removeLast() }
        return title(labels.last ?? host)
    }

    // MARK: Command line

    /// Splits like a shell: spaces separate, quotes group, a backslash keeps the next character.
    public static func tokens(_ line: String) -> [String] {
        var out: [String] = []
        var current = ""
        var quote: Character?
        var started = false
        var escaped = false
        for ch in line {
            if escaped { current.append(ch); escaped = false; continue }
            if ch == "\\", quote != "'" { escaped = true; started = true; continue }
            if let q = quote {
                if ch == q { quote = nil } else { current.append(ch) }
            } else if ch == "\"" || ch == "'" {
                quote = ch; started = true
            } else if ch.isWhitespace {
                if started || !current.isEmpty { out.append(current); current = ""; started = false }
            } else {
                current.append(ch)
            }
        }
        if started || !current.isEmpty { out.append(current) }
        return out
    }

    private static func fromCommand(_ tokens: [String]) -> ConnectionInput? {
        var tokens = tokens
        var env: [NameValue] = []
        // KEY=value in front of the command.
        while let first = tokens.first, let eq = first.firstIndex(of: "="), isEnvName(String(first[..<eq])) {
            env.append(NameValue(name: String(first[..<eq]), value: String(first[first.index(after: eq)...])))
            tokens.removeFirst()
        }
        guard let first = tokens.first else { return nil }
        // `claude mcp add …`, `codex mcp add …`, and the like.
        if tokens.count >= 4, tokens[1] == "mcp", tokens[2] == "add" { return fromMcpAdd(Array(tokens.dropFirst(3)), env: env) }
        let args = Array(tokens.dropFirst())
        guard isCommand(first, args: args) else { return nil }
        return ConnectionInput(name: name(forCommand: first, args: args), transport: .stdio, command: first, args: args, env: env.isEmpty ? nil : env)
    }

    /// The arguments after `mcp add`: flags, a name, then a URL or `-- command…`.
    private static func fromMcpAdd(_ tokens: [String], env: [NameValue]) -> ConnectionInput? {
        var env = env
        var headers: [NameValue] = []
        var plain: [String] = []
        var command: [String] = []
        var i = 0
        while i < tokens.count {
            let t = tokens[i]
            if t == "--" { command = Array(tokens[(i + 1)...]); break }
            let next = i + 1 < tokens.count ? tokens[i + 1] : nil
            switch t {
            case "--transport", "-t", "--scope", "-s":
                i += 2; continue
            case "--env", "-e":
                if let next, let eq = next.firstIndex(of: "=") { env.append(NameValue(name: String(next[..<eq]), value: String(next[next.index(after: eq)...]))) }
                i += 2; continue
            case "--header", "-H":
                if let next, let colon = next.firstIndex(of: ":") {
                    headers.append(NameValue(name: String(next[..<colon]).trimmingCharacters(in: .whitespaces),
                                             value: String(next[next.index(after: colon)...]).trimmingCharacters(in: .whitespaces)))
                }
                i += 2; continue
            default:
                if !t.hasPrefix("-") { plain.append(t) }
                i += 1
            }
        }
        guard let given = plain.first else { return nil }
        if let target = plain.dropFirst().first, httpURL(target) != nil {
            return ConnectionInput(name: title(given), transport: .http, url: target, headers: headers.isEmpty ? nil : headers)
        }
        if command.isEmpty { command = Array(plain.dropFirst()) }
        guard let first = command.first else { return nil }
        return ConnectionInput(name: title(given), transport: .stdio, command: first, args: Array(command.dropFirst()), env: env.isEmpty ? nil : env)
    }

    private static func isEnvName(_ s: String) -> Bool {
        !s.isEmpty && s.first!.isLetter && s.allSatisfy { $0.isLetter || $0.isNumber || $0 == "_" } && s == s.uppercased()
    }

    private static let runners: Set<String> = ["npx", "bunx", "pnpx", "uvx", "uv", "pipx", "docker", "podman", "node", "python", "python3", "deno", "pnpm", "yarn", "bun", "npm", "go", "cargo", "java", "dotnet", "php", "ruby"]

    /// True for a command line, false for prose. A command starts with a
    /// known runner or a path, is one word, or has an argument that looks
    /// like a flag, a package or a file.
    private static func isCommand(_ first: String, args: [String]) -> Bool {
        guard !first.isEmpty, first.allSatisfy({ $0.isLetter || $0.isNumber || "._-/~@+".contains($0) }) else { return false }
        if first.contains("/") || runners.contains(first) { return true }
        guard first.first?.isUppercase != true else { return false }
        return args.isEmpty || args.contains { $0.hasPrefix("-") || $0.contains("/") || $0.contains("@") || $0.contains(".") && !$0.hasSuffix(".") }
    }

    /// "Playwright" for `npx -y @playwright/mcp@latest`, "Fetch" for `uvx mcp-server-fetch`.
    public static func name(forCommand command: String, args: [String]) -> String {
        let skip: Set<String> = ["run", "exec", "dlx", "tool", "x", "-y", "--yes", "-i", "--rm", "-q"]
        let base = (command as NSString).lastPathComponent
        var subject = base
        if runners.contains(base), let pkg = args.first(where: { !$0.hasPrefix("-") && !skip.contains($0) }) { subject = pkg }
        // @scope/name@version → scope and name without the version.
        var scope = ""
        if subject.hasPrefix("@"), let slash = subject.firstIndex(of: "/") {
            scope = String(subject[subject.index(after: subject.startIndex)..<slash])
            subject = String(subject[subject.index(after: slash)...])
        }
        if let at = subject.firstIndex(of: "@") { subject = String(subject[..<at]) }
        subject = (subject as NSString).lastPathComponent
        if let dot = subject.lastIndex(of: "."), subject.distance(from: dot, to: subject.endIndex) <= 4 { subject = String(subject[..<dot]) }
        var words = subject.split(whereSeparator: { $0 == "-" || $0 == "_" }).map { $0.lowercased() }
        words.removeAll { ["mcp", "server", "servers"].contains($0) }
        if words.isEmpty { words = scope.isEmpty ? [base] : [scope] }
        return words.map(title).joined(separator: " ")
    }

    // MARK: JSON

    private static func fromJSON(_ text: String) -> ConnectionInput? {
        // A fragment such as `"acme": { … }` is common in docs: wrap it.
        let candidates = [text, "{" + text.trimmingCharacters(in: CharacterSet(charactersIn: ", \n\t")) + "}"]
        for candidate in candidates {
            guard let object = try? JSONSerialization.jsonObject(with: Data(candidate.utf8)) as? [String: Any] else { continue }
            if let found = server(in: object, name: nil) { return found }
        }
        return nil
    }

    private static func server(in object: [String: Any], name: String?) -> ConnectionInput? {
        for key in ["mcpServers", "servers", "mcp_servers", "mcp", "context_servers"] {
            if let group = object[key] as? [String: Any], let found = server(in: group, name: nil) { return found }
        }
        if let url = object["url"] as? String ?? object["serverUrl"] as? String ?? object["httpUrl"] as? String, let parsed = httpURL(url) {
            let headers = pairs(object["headers"] ?? object["http_headers"])
            return ConnectionInput(name: name.map(title) ?? self.name(forURL: parsed), transport: .http, url: url, headers: headers.isEmpty ? nil : headers)
        }
        if let command = object["command"] {
            var parts: [String] = []
            if let s = command as? String { parts = (object["args"] == nil && s.contains(" ")) ? tokens(s) : [s] }
            if let list = command as? [String] { parts = list }
            parts += (object["args"] as? [Any] ?? []).map { "\($0)" }
            guard let first = parts.first else { return nil }
            let args = Array(parts.dropFirst())
            let env = pairs(object["env"] ?? object["environment"])
            return ConnectionInput(name: name.map(title) ?? self.name(forCommand: first, args: args), transport: .stdio, command: first, args: args, env: env.isEmpty ? nil : env)
        }
        // {"acme": {…}}: the first entry that is a server.
        for key in object.keys.sorted() {
            if let inner = object[key] as? [String: Any], let found = server(in: inner, name: key) { return found }
        }
        return nil
    }

    private static func pairs(_ value: Any?) -> [NameValue] {
        guard let dict = value as? [String: Any] else { return [] }
        return dict.keys.sorted().map { NameValue(name: $0, value: "\(dict[$0]!)") }
    }

    private static func title(_ s: String) -> String {
        guard let first = s.first else { return s }
        return first.uppercased() + s.dropFirst()
    }
}
