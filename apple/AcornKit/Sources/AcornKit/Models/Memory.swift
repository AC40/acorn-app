import Foundation

public struct MemoryFile: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var botId: String?
    public var path: String
    @Lenient public var shared: Bool
    @Lenient public var content: String
    public var updatedAt: Date
    @Lenient public var inPrompt: Bool

    public init(id: String, botId: String? = nil, path: String, shared: Bool = false, content: String, updatedAt: Date, inPrompt: Bool = true) {
        self.id = id
        self.botId = botId
        self.path = path
        self.shared = shared
        self.content = content
        self.updatedAt = updatedAt
        self.inPrompt = inPrompt
    }
}

public struct MemoryFolder: Decodable, Hashable, Sendable {
    @Lenient public var limit: Int
    @Lenient public var used: Int
    @Lenient public var files: [MemoryFile]

    public init(limit: Int, used: Int, files: [MemoryFile]) {
        self.limit = limit
        self.used = used
        self.files = files
    }

    public var usedPart: Double { limit > 0 ? Double(used) / Double(limit) : 0 }
    public var isNearlyFull: Bool { usedPart > 0.8 }
    public var outOfSight: Int { files.count { !$0.inPrompt } }
}

public struct TitledNote: Hashable, Sendable {
    public var title: String
    public var body: String

    public var firstWords: String? {
        let words = PlainText.fromMarkdown(String(body.prefix(300)))
        return words.isEmpty ? nil : words
    }
}

extension MemoryFile {
    public var titled: TitledNote {
        guard let (heading, rest) = Self.openingHeading(of: content) else {
            return TitledNote(title: nameInWords, body: content.trimmingCharacters(in: .whitespacesAndNewlines))
        }
        let read = try? AttributedString(markdown: heading, options: .init(interpretedSyntax: .inlineOnlyPreservingWhitespace))
        let words = read.map { String($0.characters).trimmingCharacters(in: .whitespaces) } ?? ""
        let title = words.isEmpty ? heading : words
        return TitledNote(title: titleOfAcornsOwnFile(title) ?? title, body: rest.trimmingCharacters(in: .whitespacesAndNewlines))
    }

    private func titleOfAcornsOwnFile(_ heading: String) -> String? {
        let name = place.last
        if name == "notes.md", heading == "Notes" { return String(localized: "Notes") }
        if name == "imported.md", heading == "From another assistant" { return String(localized: "From another assistant") }
        return nil
    }

    private static func openingHeading(of text: String) -> (words: String, rest: Substring)? {
        let line = text.prefix { !$0.isNewline }
        let level = line.prefix { $0 == "#" }.count
        let after = line.dropFirst(level)
        guard (1...6).contains(level), let gap = after.first, gap == " " || gap == "\t" else { return nil }
        var words = withoutSource(after).trimmingCharacters(in: .whitespaces)
        let open = words[..<(words.lastIndex { $0 != "#" }.map(words.index(after:)) ?? words.startIndex)]
        if let end = open.last, end == " " || end == "\t" { words = open.trimmingCharacters(in: .whitespaces) }
        return words.isEmpty ? nil : (words, text[line.endIndex...])
    }

    private static func withoutSource(_ line: Substring) -> Substring {
        guard let mark = line.range(of: " (says ", options: .backwards), line[mark.upperBound...].wholeMatch(of: /.*, \d{4}-\d{2}-\d{2}\)\s*/) != nil else { return line }
        return line[..<mark.lowerBound]
    }

    private var place: [Substring] {
        var parts = path.split(separator: "/")
        if parts.first == "memories" { parts.removeFirst() }
        if shared, parts.first == "shared" { parts.removeFirst() }
        return parts
    }

    private var nameInWords: String {
        guard var name = place.last else { return path }
        if let dot = name.lastIndex(of: "."), dot != name.startIndex, name.index(after: dot) != name.endIndex { name = name[..<dot] }
        let words = Self.words(name.drop { $0 == "." })
        return words.isEmpty ? path : words
    }

    var folderInWords: String {
        place.dropLast().map(Self.words).filter { !$0.isEmpty }.joined(separator: " / ")
    }

    var searchedText: String { [place.joined(separator: "/"), folderInWords, titled.title, content].joined(separator: "\n") }

    private static func words(_ name: Substring) -> String {
        let text = name.split { $0 == "-" || $0 == "_" }.joined(separator: " ").trimmingCharacters(in: .whitespaces)
        return text.prefix(1).uppercased() + text.dropFirst()
    }
}

public struct MemoryGroup: Hashable, Identifiable, Sendable {
    public enum Place: Hashable, Sendable { case top, folder(String), shared }
    public var place: Place
    public var files: [MemoryFile]
    public var id: Place { place }

    public static func groups(of files: [MemoryFile]) -> [MemoryGroup] {
        let files = files.enumerated().sorted { ($1.element.updatedAt, $0.offset) < ($0.element.updatedAt, $1.offset) }.map(\.element)
        let own = files.filter { !$0.shared }, shared = files.filter(\.shared)
        let folders = Dictionary(grouping: own, by: \.folderInWords)
        let names = folders.keys.filter { !$0.isEmpty }.sorted { $0.localizedStandardCompare($1) == .orderedAscending }
        let all = [MemoryGroup(place: .top, files: folders[""] ?? [])]
            + names.map { MemoryGroup(place: .folder($0), files: folders[$0] ?? []) }
            + [MemoryGroup(place: .shared, files: shared)]
        return all.filter { !$0.files.isEmpty }
    }
}

public struct MemorySearch: Hashable, Sendable {
    private var words: [String]

    public init(_ text: String) {
        words = SearchQuery.fold(text).split(whereSeparator: \.isWhitespace).map(String.init)
    }

    public var isEmpty: Bool { words.isEmpty }

    public func matches(_ text: String) -> Bool {
        let text = SearchQuery.fold(text)
        return words.allSatisfy { text.contains($0) }
    }

    public func matches(_ file: MemoryFile) -> Bool {
        isEmpty || matches(file.searchedText)
    }
}

extension APIClient {
    public func memory(bot: String) async throws -> MemoryFolder { try await request(.get, "/api/bots/\(Self.esc(bot))/memory") }

    public func addMemoryNote(_ text: String, bot: String) async throws -> MemoryFile {
        struct Body: Encodable { var text: String }
        return try await request(.post, "/api/bots/\(Self.esc(bot))/memory/notes", body: Body(text: text))
    }

    public func updateMemoryFile(_ id: String, content: String) async throws -> MemoryFile {
        struct Body: Encodable { var content: String }
        return try await request(.patch, "/api/memory-files/\(Self.esc(id))", body: Body(content: content))
    }

    public func deleteMemoryFile(_ id: String) async throws { try await send(.delete, "/api/memory-files/\(Self.esc(id))") }
}

extension AcornStore {
    public func memoryTick(of bot: String) -> Int { sharedMemoryTick &+ memoryTicks[bot, default: 0] }

    func memoryChanged(_ bot: String?) {
        if let bot { memoryTicks[bot, default: 0] &+= 1 } else { sharedMemoryTick &+= 1 }
    }

    public func teach(bot: String, _ text: String) async throws {
        _ = try await api.addMemoryNote(text, bot: bot)
        memoryChanged(bot)
    }

    public func saveMemoryFile(_ file: MemoryFile, _ content: String, bot: String) async throws {
        _ = try await api.updateMemoryFile(file.id, content: content)
        memoryChanged(file.shared ? nil : bot)
    }

    public func deleteMemoryFile(_ file: MemoryFile, bot: String) async throws {
        try await api.deleteMemoryFile(file.id)
        memoryChanged(file.shared ? nil : bot)
    }
}
