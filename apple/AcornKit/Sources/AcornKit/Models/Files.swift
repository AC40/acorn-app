import Foundation

public struct FileEntry: Codable, Hashable, Identifiable, Sendable {
    public var name: String
    public var path: String
    @Lenient public var isDir: Bool
    @Lenient public var size: Int
    public var modifiedAt: Date?
    public var mimeType: String?
    public var id: String { path }

    /// A file known by its place only.
    public init(name: String, path: String) {
        self.name = name
        self.path = path
        _isDir = Lenient(wrappedValue: false)
        _size = Lenient(wrappedValue: 0)
    }
}

public enum FileRoot: Hashable, Sendable {
    case bot(String)
    case shared

    public var queryValue: String {
        switch self {
        case .bot(let id): return "bot:\(id)"
        case .shared: return "shared"
        }
    }

    /// From `shared` or `bot:<id>`.
    public init?(queryValue: String) {
        if queryValue == "shared" { self = .shared; return }
        guard queryValue.hasPrefix("bot:"), queryValue.count > 4 else { return nil }
        self = .bot(String(queryValue.dropFirst(4)))
    }
}

/// A file that search found; `line` and `snippet` when the words are in it.
public struct FileHit: Decodable, Hashable, Identifiable, Sendable {
    public var entry: FileEntry
    public var line: Int?
    public var snippet: String?
    public var id: String { entry.path }

    enum CodingKeys: String, CodingKey { case line, snippet }
    public init(from decoder: any Decoder) throws {
        entry = try FileEntry(from: decoder)
        let c = try decoder.container(keyedBy: CodingKeys.self)
        line = try c.decodeIfPresent(Int.self, forKey: .line)
        snippet = try c.decodeIfPresent(String.self, forKey: .snippet)
    }
    public init(entry: FileEntry, line: Int? = nil, snippet: String? = nil) {
        self.entry = entry
        self.line = line
        self.snippet = snippet
    }
}

public struct FileSearchPage: Decodable, Hashable, Sendable {
    public var hits: [FileHit]
    /// There are more than these.
    @Lenient public var truncated: Bool
}
