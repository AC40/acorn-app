import Foundation

/// The lines picked in a file, for a quote. Lines count from 1.
public struct LineSelection: Equatable, Sendable {
    public private(set) var anchor: Int?
    public private(set) var head: Int?

    public init() {}
    public init(_ range: ClosedRange<Int>) {
        anchor = range.lowerBound
        head = range.upperBound
    }

    public var range: ClosedRange<Int>? {
        guard let anchor, let head else { return nil }
        return min(anchor, head)...max(anchor, head)
    }

    public func contains(_ line: Int) -> Bool { range?.contains(line) == true }

    /// A press on one line: it starts a new selection there.
    public mutating func start(_ line: Int) {
        anchor = line
        head = line
    }

    /// A drag, or a press with Shift: the selection reaches to this line.
    public mutating func extend(to line: Int) {
        if anchor == nil { anchor = line }
        head = line
    }

    /// A tap where there is no Shift key (iPhone): the first picks a line,
    /// the next reaches to another line, a tap on the only picked line lets
    /// go of it, and with several lines picked a tap starts again.
    public mutating func tap(_ line: Int) {
        guard let range else { return start(line) }
        if range.count > 1 { start(line) } else if range.lowerBound == line { clear() } else { extend(to: line) }
    }

    public mutating func clear() {
        anchor = nil
        head = nil
    }

    /// The text of the picked lines.
    public func text(in lines: [String]) -> String {
        guard let r = range?.clamped(to: 1...max(lines.count, 1)), !lines.isEmpty else { return "" }
        return lines[(r.lowerBound - 1)...(r.upperBound - 1)].joined(separator: "\n")
    }
}

extension FileRoot {
    /// From `shared` or `bot:<id>`.
    public init?(queryValue: String) {
        if queryValue == "shared" { self = .shared; return }
        guard queryValue.hasPrefix("bot:"), queryValue.count > 4 else { return nil }
        self = .bot(String(queryValue.dropFirst(4)))
    }
}

/// Whether a file is text that can be shown with line numbers.
public enum TextFiles {
    /// Larger files open in the system's viewer.
    public static let maxBytes = 2 << 20

    private static let extensions: Set<String> = [
        "txt", "md", "markdown", "log", "csv", "tsv", "json", "jsonl", "yaml", "yml", "toml", "ini", "cfg", "conf", "env", "xml", "plist", "sql",
        "swift", "go", "py", "js", "mjs", "cjs", "jsx", "ts", "tsx", "rs", "rb", "sh", "bash", "zsh", "fish", "c", "h", "cc", "cpp", "hpp", "m", "mm",
        "java", "kt", "kts", "cs", "php", "pl", "lua", "r", "scala", "dart", "ex", "exs", "erl", "hs", "clj", "vue", "svelte", "css", "scss", "less",
        "graphql", "proto", "gradle", "mod", "sum", "lock", "diff", "patch", "tex", "rst", "srt", "vtt", "ics", "vcf",
    ]
    private static let names: Set<String> = ["makefile", "dockerfile", "license", "readme", "gemfile", "rakefile", "procfile", "caddyfile"]

    public static func isText(name: String, mime: String = "", size: Int = 0) -> Bool {
        guard size <= maxBytes else { return false }
        let ext = (name as NSString).pathExtension.lowercased()
        if extensions.contains(ext) { return true }
        if names.contains(name.lowercased()) { return true }
        // HTML shows better as a page.
        return mime.hasPrefix("text/") && !mime.hasPrefix("text/html") && !["html", "htm", "rtf"].contains(ext)
    }

    /// The lines of a text file; nil when it is not text after all.
    public static func lines(_ data: Data) -> [String]? {
        guard !data.prefix(8000).contains(0), let text = String(data: data, encoding: .utf8) ?? String(data: data, encoding: .isoLatin1) else { return nil }
        var lines = text.replacingOccurrences(of: "\r\n", with: "\n").replacingOccurrences(of: "\r", with: "\n").components(separatedBy: "\n")
        if lines.count > 1, lines.last == "" { lines.removeLast() }
        return lines
    }
}
