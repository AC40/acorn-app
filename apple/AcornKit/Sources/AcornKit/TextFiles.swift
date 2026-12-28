import Foundation

public enum TextFiles {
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
        return mime.hasPrefix("text/") && !mime.hasPrefix("text/html") && !["html", "htm", "rtf"].contains(ext)
    }

    public static func lines(_ data: Data) -> [String]? {
        guard !data.prefix(8000).contains(0), let text = String(data: data, encoding: .utf8) ?? String(data: data, encoding: .isoLatin1) else { return nil }
        var lines = text.replacingOccurrences(of: "\r\n", with: "\n").replacingOccurrences(of: "\r", with: "\n").components(separatedBy: "\n")
        if lines.count > 1, lines.last == "" { lines.removeLast() }
        return lines
    }
}
