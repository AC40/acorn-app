import Foundation
import Observation

public struct DraftFile: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    public var mimeType: String
    public var size: Int
    public var ref: AttachmentRef?
    public var pasted: Bool?

    public init(id: String = UUID().uuidString, name: String, mimeType: String, size: Int, ref: AttachmentRef? = nil, pasted: Bool? = nil) {
        self.id = id
        self.name = name
        self.mimeType = mimeType
        self.size = size
        self.ref = ref
        self.pasted = pasted
    }

    public init(_ ref: AttachmentRef) {
        self.init(id: "ref-" + ref.id, name: ref.name, mimeType: ref.mimeType, size: ref.size, ref: ref)
    }

    public var isImage: Bool { mimeType.hasPrefix("image/") }
}

public struct DraftQuote: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var quote: MessageQuote
    public init(_ quote: MessageQuote) {
        id = UUID().uuidString
        self.quote = quote
    }
}

public struct MessageDraft: Codable, Hashable, Sendable {
    public var text: String
    public var mentions: [Mention]
    public var files: [DraftFile]
    public var replyTo: ReplyRef?
    public var quotes: [DraftQuote]
    public var writtenByPage: String?

    public init(text: String = "", mentions: [Mention] = [], files: [DraftFile] = [], replyTo: ReplyRef? = nil, quotes: [DraftQuote] = [],
                writtenByPage: String? = nil) {
        self.text = text
        self.mentions = mentions
        self.files = files
        self.replyTo = replyTo
        self.quotes = quotes
        self.writtenByPage = writtenByPage
    }

    public var isEmpty: Bool {
        text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && files.isEmpty && replyTo == nil && quotes.isEmpty
    }

    public var canSend: Bool {
        !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || !files.isEmpty || quotes.contains { $0.quote.hasComment }
    }

    public func adding(_ other: MessageDraft) -> MessageDraft {
        if other.isEmpty { return self }
        if isEmpty { return other }
        let texts = [text, other.text].filter { !$0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
        return MessageDraft(text: texts.joined(separator: "\n\n"), mentions: mentions + other.mentions, files: files + other.files,
                            replyTo: replyTo ?? other.replyTo, quotes: quotes + other.quotes,
                            writtenByPage: writtenByPage ?? other.writtenByPage)
    }

    public var summary: String {
        let line = text.split(whereSeparator: \.isWhitespace).joined(separator: " ")
        if !line.isEmpty { return line }
        if let c = quotes.lazy.compactMap({ $0.quote.hasComment ? $0.quote.comment : nil }).first { return c }
        if let f = files.first { return files.count > 1 ? String(localized: "\(f.name) and \(files.count - 1) more") : f.name }
        if let q = quotes.first { return String(localized: "“\(q.quote.excerpt)”") }
        return replyTo.map { String(localized: "Reply to “\($0.excerpt)”") } ?? String(localized: "Empty draft")
    }
}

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

    func stop() {
        save()
        url = nil
    }
}
