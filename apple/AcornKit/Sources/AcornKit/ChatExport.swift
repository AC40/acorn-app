import Foundation

/// What goes into the file of a chat.
public struct ChatExportOptions: Hashable, Sendable {
    /// The time range; `to` itself is not in it. Nil: no limit.
    public var from: Date?
    public var to: Date?
    public var thinking = false
    public init(from: Date? = nil, to: Date? = nil, thinking: Bool = false) {
        self.from = from
        self.to = to
        self.thinking = thinking
    }

    var query: [URLQueryItem] {
        var q: [URLQueryItem] = []
        if let from { q.append(.init(name: "from", value: from.formatted(.iso8601))) }
        if let to { q.append(.init(name: "to", value: to.formatted(.iso8601))) }
        if thinking { q.append(.init(name: "thinking", value: "true")) }
        return q
    }
}

extension APIClient {
    /// A thread as Markdown: who wrote what and when.
    public func exportChat(thread: String, _ options: ChatExportOptions) async throws -> Data {
        var req = try makeRequest(.get, "/api/threads/\(Self.esc(thread))/export", query: options.query)
        req.setValue("*/*", forHTTPHeaderField: "Accept")
        req.timeoutInterval = 600
        return try await raw(req)
    }

    /// The same with its attachments, as a zip in `file`. With `pdf`, that
    /// file is the chat, in the place of the Markdown.
    public func exportChatZip(thread: String, _ options: ChatExportOptions, pdf: URL? = nil, to file: URL) async throws {
        let path = "/api/threads/\(Self.esc(thread))/export"
        let req = if let pdf {
            try makeRequest(.post, path, query: options.query, body: Data(contentsOf: pdf, options: .mappedIfSafe), contentType: "application/pdf")
        } else {
            try makeRequest(.get, path, query: options.query + [.init(name: "files", value: "true")])
        }
        try await download(req) { _ in file }
    }
}
