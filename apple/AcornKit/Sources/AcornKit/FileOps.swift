import Foundation

/// One file or folder that gets another path.
public struct FileMove: Codable, Hashable, Sendable {
    public var from: String
    public var to: String
    public init(from: String, to: String) { self.from = from; self.to = to }

    /// The same move back.
    public var undone: FileMove { FileMove(from: to, to: from) }
}

/// What a move does when the name is taken.
public enum FileClash: String, Codable, Sendable { case replace, keep }

extension APIClient {
    /// Moves and renames. A taken name without `clash` answers 409
    /// `file_exists`, and nothing has moved.
    public func moveFiles(root: FileRoot, _ moves: [FileMove], to other: FileRoot? = nil, clash: FileClash? = nil) async throws -> [FileMove] {
        struct Body: Encodable { var moves: [FileMove]; var toRoot: String?; var onTaken: FileClash? }
        struct Answer: Decodable { var moved: [FileMove] }
        let a: Answer = try await request(.post, "/api/files/move", query: [.init(name: "root", value: root.queryValue)],
                                          body: Body(moves: moves, toRoot: other?.queryValue, onTaken: clash))
        return a.moved
    }

    public func newFolder(root: FileRoot, path: String) async throws -> FileEntry {
        struct Body: Encodable { var path: String }
        return try await request(.post, "/api/files/folder", query: [.init(name: "root", value: root.queryValue)], body: Body(path: path))
    }

    /// Files and folders as one zip, written to `file` (what is there is
    /// replaced). It never is in memory as a whole.
    public func downloadZip(root: FileRoot, paths: [String], to file: URL) async throws {
        var req = try makeRequest(.get, "/api/files/zip", query: [.init(name: "root", value: root.queryValue)] + paths.map { .init(name: "path", value: $0) })
        try await download(&req, to: file)
    }

    /// Writes the answer to a file, which replaces what is there.
    func download(_ req: inout URLRequest, to file: URL) async throws {
        try needsServer()
        req.setValue("*/*", forHTTPHeaderField: "Accept")
        req.timeoutInterval = 3600
        do {
            let (temp, response) = try await URLSession.shared.download(for: req)
            defer { try? FileManager.default.removeItem(at: temp) }
            try Self.check(response, data: { (try? Data(contentsOf: temp)) ?? Data() })
            try? FileManager.default.removeItem(at: file)
            try FileManager.default.moveItem(at: temp, to: file)
        } catch { throw AcornError.from(error) }
    }
}
