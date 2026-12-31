import Foundation

public struct FileMatch: Decodable, Hashable, Identifiable, Sendable {
    public var root: FileRoot
    public var entry: FileEntry
    public var id: String { root.queryValue + entry.path }

    enum CodingKeys: String, CodingKey { case root }
    public init(from decoder: any Decoder) throws {
        let name = try decoder.container(keyedBy: CodingKeys.self).decode(String.self, forKey: .root)
        guard let root = FileSource(root: name, path: "").fileRoot else {
            throw DecodingError.dataCorrupted(.init(codingPath: decoder.codingPath, debugDescription: "Unknown root \(name)"))
        }
        self.root = root
        entry = try FileEntry(from: decoder)
    }

    public init(root: FileRoot, entry: FileEntry) {
        self.root = root
        self.entry = entry
    }
}

public struct FileMatches: Decodable, Sendable {
    @Lenient public var hits: [FileMatch]
    @Lenient public var truncated: Bool
}

public struct FoundMemoryFiles: Decodable, Sendable {
    @Lenient public var files: [MemoryFile]
    @Lenient public var hasMore: Bool
}

extension APIClient {
    public func findFiles(_ text: String, limit: Int) async throws -> FileMatches {
        do {
            return try await request(.get, "/api/files/search", query: [.init(name: "root", value: "all"), .init(name: "q", value: text), .init(name: "limit", value: String(limit))])
        } catch let e as AcornError where e.status == 400 {
            throw await versionMismatch()
        }
    }

    public func findMemoryFiles(_ text: String, limit: Int) async throws -> FoundMemoryFiles {
        try await request(.get, "/api/memory-files/search", query: [.init(name: "q", value: text), .init(name: "limit", value: String(limit))])
    }
}

public struct NameIndex: Sendable {
    private struct Entry: Sendable { var name: [UInt8]; var other: [UInt8] }
    private let entries: [Entry]

    public init(_ things: [(name: String, other: String)]) {
        entries = things.map { Entry(name: Self.bytes($0.name), other: Self.bytes($0.other)) }
    }

    public struct Match: Equatable, Sendable {
        public var at: Int
        public var score: Int
    }

    public func find(_ text: String) -> [Match] {
        let words = Self.fold(text).split(whereSeparator: \.isWhitespace).map { Array($0.utf8) }
        guard !words.isEmpty else { return [] }
        let whole = Array(words.joined(separator: [0x20]))
        var out: [Match] = []
        for (i, e) in entries.enumerated() {
            let s = Self.score(e, words, whole)
            if s > 0 { out.append(Match(at: i, score: s)) }
        }
        return out.enumerated().sorted { ($1.element.score, $0.offset) < ($0.element.score, $1.offset) }.map(\.element)
    }

    private static func score(_ e: Entry, _ words: [[UInt8]], _ whole: [UInt8]) -> Int {
        if e.name.starts(with: whole) { return 100 }
        var score = 80
        for w in words {
            switch place(of: w, in: e.name) {
            case .wordStart: break
            case .inside: score = min(score, 60)
            case .nowhere:
                guard place(of: w, in: e.other) != .nowhere else { return 0 }
                score = 40
            }
        }
        return score
    }

    private enum Place { case wordStart, inside, nowhere }

    private static func place(of word: [UInt8], in text: [UInt8]) -> Place {
        guard !word.isEmpty, text.count >= word.count else { return .nowhere }
        return text.withUnsafeBufferPointer { t in
            word.withUnsafeBufferPointer { w in
                var found = Place.nowhere
                for i in 0...(t.count - w.count) where t[i] == w[0] {
                    var n = 1
                    while n < w.count, t[i + n] == w[n] { n += 1 }
                    guard n == w.count else { continue }
                    let before = i == 0 ? 0x20 : t[i - 1]
                    let isLetter = before >= 0x80 || (0x61...0x7A).contains(before) || (0x30...0x39).contains(before)
                    if !isLetter { return .wordStart }
                    found = .inside
                }
                return found
            }
        }
    }

    private static func fold(_ s: String) -> String { SearchQuery.fold(s) }
    private static func bytes(_ s: String) -> [UInt8] { Array(fold(s).utf8) }
}
