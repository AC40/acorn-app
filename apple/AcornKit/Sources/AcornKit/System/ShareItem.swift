import Foundation
import UniformTypeIdentifiers

public struct ShareItem: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var accountId: String
    public var chatId: String
    public var chatName: String
    public var threadId: String
    public var text: String
    @Lenient public var files: [ShareFile]
    public var createdAt: Date
    public var problem: Problem?

    public struct Problem: Codable, Hashable, Sendable {
        public var message: String
        public var hint: String?
        @Lenient public var isFinal: Bool
        public var at: Date

        public init(_ e: AcornError, isFinal: Bool, at: Date = Date()) {
            message = e.message
            hint = e.hint
            self.isFinal = isFinal
            self.at = at
        }
    }

    public init(id: String = UUID().uuidString.lowercased(), accountId: String, chat: GlanceChat, text: String, files: [ShareFile] = [], createdAt: Date = Date()) {
        self.id = id
        self.accountId = accountId
        chatId = chat.id
        chatName = chat.name
        threadId = chat.threadId
        self.text = text
        self.files = files
        self.createdAt = createdAt
        problem = nil
    }

    public var isWaiting: Bool { problem?.isFinal != true }

    public var title: String {
        if let line = Glance.line(text) { return line }
        if files.count == 1 { return files[0].name }
        return files.isEmpty ? String(localized: "Message") : String(localized: "\(files.count) files")
    }
}

public struct ShareFile: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    public var mimeType: String
    public var size: Int
    public var ref: AttachmentRef?

    public init(id: String = UUID().uuidString, name: String, mimeType: String, size: Int, ref: AttachmentRef? = nil) {
        self.id = id
        self.name = name
        self.mimeType = mimeType
        self.size = size
        self.ref = ref
    }

    public var isImage: Bool { mimeType.hasPrefix("image/") }

    public static func mimeType(of name: String) -> String {
        UTType(filenameExtension: (name as NSString).pathExtension)?.preferredMIMEType ?? "application/octet-stream"
    }
}

public struct ShareContent: Hashable, Sendable {
    public var texts: [String] = []
    public var links: [Link] = []
    public var files: [ShareFile] = []
    public var problems: [String] = []

    public struct Link: Hashable, Sendable {
        public var url: URL
        public var title: String?
        public init(url: URL, title: String? = nil) {
            self.url = url
            self.title = title
        }
    }

    public init(texts: [String] = [], links: [Link] = [], files: [ShareFile] = [], problems: [String] = []) {
        self.texts = texts
        self.links = links
        self.files = files
        self.problems = problems
    }

    public var isEmpty: Bool { texts.isEmpty && links.isEmpty && files.isEmpty }

    public func message(note: String) -> String {
        var parts: [String] = []
        func add(_ s: String) {
            let t = s.trimmingCharacters(in: .whitespacesAndNewlines)
            if !t.isEmpty, !parts.contains(t) { parts.append(t) }
        }
        add(note)
        for t in texts { add(t) }
        let shared = texts.joined(separator: "\n")
        for l in links where !shared.contains(l.url.absoluteString) {
            let title = l.title?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            add(title.isEmpty || shared.contains(title) ? l.url.absoluteString : title + "\n" + l.url.absoluteString)
        }
        return parts.joined(separator: "\n\n")
    }

    public static let longText = 60_000
}

public struct ShareRecents: Codable, Hashable, Sendable, TokenFreeContent {
    @Lenient public var used: [String: Date]
    public init(used: [String: Date] = [:]) { self.used = used }

    public mutating func note(_ chat: String, at date: Date = Date()) {
        used[chat] = date
        if used.count > 30, let old = used.min(by: { $0.value < $1.value })?.key { used[old] = nil }
    }

    public func split(_ chats: [GlanceChat], recent limit: Int = 4) -> (recent: [GlanceChat], others: [GlanceChat]) {
        let recent = chats.filter { used[$0.id] != nil }.sorted { used[$0.id]! > used[$1.id]! }.prefix(limit)
        let ids = Set(recent.map(\.id))
        return (Array(recent), chats.filter { !ids.contains($0.id) })
    }
}
