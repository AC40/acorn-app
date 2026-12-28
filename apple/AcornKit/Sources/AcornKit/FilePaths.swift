import Foundation

public struct FoundFile: Codable, Hashable, Sendable {
    public var path: String
    public var root: String
    public var file: FileEntry
    public var line: Int?

    public init(path: String, root: String, file: FileEntry, line: Int? = nil) {
        self.path = path
        self.root = root
        self.file = file
        self.line = line
    }

    public var source: FileSource { FileSource(root: root, path: file.path) }
}

public enum FilePaths {
    static let most = 80

    public static func candidates(in markdown: String) -> [String] {
        guard markdown.contains("/") || markdown.contains("`") || markdown.contains("](") else { return [] }
        var out: [String] = [], seen: Set<String> = []
        func add(_ s: some StringProtocol) {
            let t = s.trimmingCharacters(in: .whitespaces)
            if out.count < most, seen.insert(t).inserted { out.append(t) }
        }
        for line in prose(markdown) {
            for m in line.matches(of: /`([^`]{2,300})`/) where looksLikePath(String(m.1)) { add(m.1) }
            let bare = line.replacing(/`[^`]*`/, with: " ")
            for m in bare.matches(of: /\]\(<?([^)\s<>]{1,500})>?\)/) {
                if let path = linkPath(String(m.1)) { add(path) }
            }
            for m in bare.replacing(/\]\([^)]*\)/, with: "] ").matches(of: /(?:^|[\s("'\[])((?:~|\/[\w.\-]+)\/[\w.\-\/]*\w(?::\d+)?)/) { add(m.1) }
        }
        return out
    }

    public static func linkPath(_ target: String) -> String? {
        var t = target
        if t.lowercased().hasPrefix("file://") { t = String(t.dropFirst(7)) } else if t.wholeMatch(of: /[A-Za-z][A-Za-z0-9+.\-]*:[^\d].*/) != nil { return nil }
        t = t.removingPercentEncoding ?? t
        return t.isEmpty || t.hasPrefix("#") || t.hasPrefix("//") ? nil : t
    }

    static func looksLikePath(_ s: String) -> Bool {
        let t = s.trimmingCharacters(in: .whitespaces)
        guard t.count > 2, !t.hasPrefix("-"), !t.contains("://") || t.hasPrefix("file://"),
              !t.contains(where: { "<>|*?\"{}$=;,()&\\".contains($0) }) else { return false }
        let rooted = t.hasPrefix("/") || t.hasPrefix("~/") || t.hasPrefix("./")
        if t.contains(" ") && !rooted { return false }
        if t.contains("/") { return true }
        return t.wholeMatch(of: /[\w.\-]*[\w\-]\.[A-Za-z][A-Za-z0-9]{0,9}(?::\d+)*/) != nil
    }

    private static func prose(_ markdown: String) -> [Substring] {
        var out: [Substring] = [], fence: CodeFence?
        for line in markdown.split(separator: "\n") {
            if let open = fence {
                if open.closes(line) { fence = nil }
            } else {
                fence = CodeFence(line)
                if fence == nil { out.append(line) }
            }
        }
        return out
    }
}

extension APIClient {
    public func findFiles(bot: String, paths: [String]) async throws -> [FoundFile] {
        struct Body: Encodable { var botId: String; var paths: [String] }
        struct Answer: Decodable { var files: [FoundFile] }
        let a: Answer = try await request(.post, "/api/files/find", body: Body(botId: bot, paths: paths))
        return a.files
    }
}
