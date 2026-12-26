import Foundation
import Observation

/// A file in a message that is not sent yet. Its bytes are on this device
/// (`Outbox.url(of:)`) until the message is sent.
public struct DraftFile: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    public var mimeType: String
    public var size: Int
    /// The server's copy once it is uploaded.
    public var ref: AttachmentRef?
    /// A long paste that became a file; one click makes it text again.
    public var pasted: Bool?

    public init(id: String = UUID().uuidString, name: String, mimeType: String, size: Int, ref: AttachmentRef? = nil, pasted: Bool? = nil) {
        self.id = id
        self.name = name
        self.mimeType = mimeType
        self.size = size
        self.ref = ref
        self.pasted = pasted
    }

    /// A file the server has already (a queued message being changed).
    public init(_ ref: AttachmentRef) {
        self.init(id: "ref-" + ref.id, name: ref.name, mimeType: ref.mimeType, size: ref.size, ref: ref)
    }

    public var isImage: Bool { mimeType.hasPrefix("image/") }
}

/// A quote in the message field.
public struct DraftQuote: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var quote: MessageQuote
    public init(_ quote: MessageQuote) {
        id = UUID().uuidString
        self.quote = quote
    }
}

/// Everything in the message field.
public struct MessageDraft: Codable, Hashable, Sendable {
    public var text: String
    public var mentions: [Mention]
    public var files: [DraftFile]
    public var replyTo: ReplyRef?
    public var quotes: [DraftQuote]

    public init(text: String = "", mentions: [Mention] = [], files: [DraftFile] = [], replyTo: ReplyRef? = nil, quotes: [DraftQuote] = []) {
        self.text = text
        self.mentions = mentions
        self.files = files
        self.replyTo = replyTo
        self.quotes = quotes
    }

    /// Nothing the user would miss.
    public var isEmpty: Bool {
        text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && files.isEmpty && replyTo == nil && quotes.isEmpty
    }

    /// Whether it says something: a text, a file, or a comment on a quote.
    public var canSend: Bool {
        !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || !files.isEmpty || quotes.contains { $0.quote.hasComment }
    }

    /// This draft with another one added below it, so that neither is lost
    /// when both want the message field.
    public func adding(_ other: MessageDraft) -> MessageDraft {
        if other.isEmpty { return self }
        if isEmpty { return other }
        let texts = [text, other.text].filter { !$0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
        return MessageDraft(text: texts.joined(separator: "\n\n"), mentions: mentions + other.mentions, files: files + other.files,
                            replyTo: replyTo ?? other.replyTo, quotes: quotes + other.quotes)
    }

    /// One line for a list.
    public var summary: String {
        let line = text.split(whereSeparator: \.isWhitespace).joined(separator: " ")
        if !line.isEmpty { return line }
        if let c = quotes.lazy.compactMap({ $0.quote.hasComment ? $0.quote.comment : nil }).first { return c }
        if let f = files.first { return files.count > 1 ? String(localized: "\(f.name) and \(files.count - 1) more") : f.name }
        if let q = quotes.first { return String(localized: "“\(q.quote.excerpt)”") }
        return replyTo.map { String(localized: "Reply to “\($0.excerpt)”") } ?? String(localized: "Empty draft")
    }
}

/// What stands unsent in the message fields, one draft per thread. Kept on
/// this device, because the system may end the app at any time.
@MainActor
final class OpenDrafts {
    private(set) var drafts: [String: MessageDraft] = [:]
    private var url: URL?
    private var saving: Task<Void, Never>?

    init(url: URL?) {
        self.url = url
        if let url, let data = try? Data(contentsOf: url), let kept = try? AcornJSON.decoder.decode([String: MessageDraft].self, from: data) { drafts = kept }
    }

    subscript(threadId: String) -> MessageDraft {
        get { drafts[threadId] ?? MessageDraft() }
        set {
            guard newValue != self[threadId] else { return }
            drafts[threadId] = newValue.isEmpty ? nil : newValue
            // An empty field is saved at once: a sent message must not come back.
            if newValue.isEmpty { save(); return }
            guard saving == nil else { return }
            saving = Task { [weak self] in
                try? await Task.sleep(for: .milliseconds(500))
                if !Task.isCancelled { self?.save() }
            }
        }
    }

    func save() {
        saving?.cancel()
        saving = nil
        guard let url, let data = try? AcornJSON.encoder.encode(drafts) else { return }
        try? FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
        try? data.write(to: url, options: .atomic)
    }

    /// Writes the drafts a last time, and nothing after it.
    func stop() {
        save()
        url = nil
    }
}
