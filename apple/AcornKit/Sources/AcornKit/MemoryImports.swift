import Foundation

// What another assistant knows about the user: its answer, or the file of an
// export, taken apart by the server into a list that the user checks.

/// One thing that could become a memory.
public struct MemoryImportItem: Codable, Hashable, Sendable {
    public var text: String
    @Lenient public var kind: MemoryKind
    /// The memory that says this already.
    public var known: String?
    /// It looks like a password or a key.
    public var secret: Bool?

    public init(text: String, kind: MemoryKind = .fact, known: String? = nil, secret: Bool? = nil) {
        self.text = text
        self.kind = kind
        self.known = known
        self.secret = secret
    }

    /// Ticked in the list, until the user decides otherwise.
    public var isWanted: Bool { known == nil && secret != true }
}

public struct MemoryImportList: Codable, Hashable, Sendable {
    @Lenient public var items: [MemoryImportItem]
    /// It was free text: the items are only its sentences.
    @Lenient public var prose: Bool
    /// More than fit in a list.
    @Lenient public var leftOut: Int
}

public enum MemoryImportText {
    /// What the server reads at most.
    public static let maxBytes = 2 << 20

    /// What to ask the other assistant. The server knows these headings: what
    /// stands under the first two is always in front of the bot.
    public static let question = """
        I am moving to another assistant. Please write down everything you know about me: from your saved memories, from our past chats, and all instructions I gave you.

        Use these headings: Instructions, About me, People, Work, Projects, Preferences. Under each one, write short bullet points with one fact each. Each point must make sense alone, so use names and dates where you know them. Under Instructions, write how I want you to answer and what you should or should not do, in my own words where you can.

        Leave out passwords, keys and anything you only guess. Do not write an introduction or an ending.
        """

    /// The text of a file. Not on the main thread.
    public static func read(_ url: URL) throws -> String {
        let scoped = url.startAccessingSecurityScopedResource()
        defer { if scoped { url.stopAccessingSecurityScopedResource() } }
        // An address remembers the size of its file; the file may be another one by now.
        var url = url
        url.removeAllCachedResourceValues()
        guard (try url.resourceValues(forKeys: [.fileSizeKey]).fileSize ?? 0) <= maxBytes else {
            throw AcornError(code: "too_large", message: String(localized: "This file is too long."), hint: String(localized: "Acorn needs only the memories, not all your chats. Choose the file with the memories, or copy them."))
        }
        let data = try Data(contentsOf: url)
        guard let text = String(data: data, encoding: .utf8) else {
            throw AcornError(code: "invalid_input", message: String(localized: "This file has no text that Acorn can read."), hint: String(localized: "Use a text, Markdown or JSON file."))
        }
        return text
    }
}

extension AcornStore {
    /// Saves them for one bot, or for all with nil.
    public func saveMemoryImport(_ items: [MemoryImportItem], bot: String?) async throws {
        _ = try await api.saveMemoryImport(items, bot: bot)
        memoriesTick &+= 1
    }
}

extension APIClient {
    /// Takes a text apart; saves nothing. `sortBy` is the bot whose brain
    /// does it, in place of simple rules.
    public func readMemoryImport(_ text: String, bot: String?, sortBy: String? = nil) async throws -> MemoryImportList {
        struct Body: Encodable { var text: String; var botId: String?; var sortBy: String? }
        var request = try makeRequest(.post, "/api/memory-imports", body: AcornJSON.encoder.encode(Body(text: text, botId: bot, sortBy: sortBy)))
        request.timeoutInterval = sortBy == nil ? 60 : 270
        let data = try await raw(request)
        do { return try AcornJSON.decoder.decode(MemoryImportList.self, from: data) } catch { throw AcornError.from(error) }
    }
    public func saveMemoryImport(_ items: [MemoryImportItem], bot: String?) async throws -> [Memory] {
        struct Item: Encodable { var text: String; var kind: MemoryKind }
        struct Body: Encodable { var botId: String?; var items: [Item] }
        return try await request(.post, "/api/memory-imports/save", body: Body(botId: bot, items: items.map { Item(text: $0.text, kind: $0.kind) }))
    }
}
