import Foundation
import UniformTypeIdentifiers

/// Something the user shared from another app, on its way to a bot.
public struct ShareItem: Codable, Hashable, Identifiable, Sendable {
    /// Also the message's `clientId`: the server takes it once.
    public var id: String
    public var accountId: String
    public var chatId: String
    public var chatName: String
    public var threadId: String
    /// The note, then what was shared as text or as a link.
    public var text: String
    @Lenient public var files: [ShareFile]
    public var createdAt: Date
    /// Why the last try did not work.
    public var problem: Problem?
    @Lenient public var tries: Int

    public struct Problem: Codable, Hashable, Sendable {
        public var message: String
        public var hint: String?
        /// The server said no: trying again by itself does not help.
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
        tries = 0
    }

    /// Waits for the server and goes out by itself.
    public var isWaiting: Bool { problem?.isFinal != true }

    /// What it is, in a few words: the first line, or the names of the files.
    public var title: String {
        if let line = Glance.line(text) { return line }
        if files.count == 1 { return files[0].name }
        return files.isEmpty ? "Message" : "\(files.count) files"
    }
}

/// A file of a shared item, kept in the item's folder.
public struct ShareFile: Codable, Hashable, Identifiable, Sendable {
    /// Its name in the item's folder.
    public var id: String
    public var name: String
    public var mimeType: String
    public var size: Int
    /// The server's copy, once it is there.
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

/// What came out of the other app, before a bot is chosen.
public struct ShareContent: Hashable, Sendable {
    public var texts: [String] = []
    public var links: [Link] = []
    public var files: [ShareFile] = []
    /// What could not be taken, in words for the user.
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

    /// The message: the note first, then the text, then the links.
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
            // Safari gives the page's name as text too.
            add(title.isEmpty || shared.contains(title) ? l.url.absoluteString : title + "\n" + l.url.absoluteString)
        }
        return parts.joined(separator: "\n\n")
    }

    /// Longer than this, a text goes along as a file.
    public static let longText = 60_000
}

/// What was shared with whom, so the picker lists those chats first.
public struct ShareRecents: Codable, Hashable, Sendable {
    /// Chat id → when.
    @Lenient public var used: [String: Date]
    public init(used: [String: Date] = [:]) { self.used = used }

    public mutating func note(_ chat: String, at date: Date = Date()) {
        used[chat] = date
        // Forget the oldest: bots come and go.
        if used.count > 30, let old = used.min(by: { $0.value < $1.value })?.key { used[old] = nil }
    }

    /// The chats for the picker: those shared with lately, then the others in their own order.
    public func split(_ chats: [GlanceChat], recent limit: Int = 4) -> (recent: [GlanceChat], others: [GlanceChat]) {
        let recent = chats.filter { used[$0.id] != nil }.sorted { used[$0.id]! > used[$1.id]! }.prefix(limit)
        let ids = Set(recent.map(\.id))
        return (Array(recent), chats.filter { !ids.contains($0.id) })
    }
}
