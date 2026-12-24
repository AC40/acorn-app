import Foundation

/// Sends a file from disk, so that a large one never has to fit in memory
/// (a share extension gets about 120 MB in all).
public protocol FileTransport: Sendable {
    /// - progress: 0…1, from any thread.
    func upload(_ request: URLRequest, file: URL, progress: @escaping @Sendable (Double) -> Void) async throws -> (Data, HTTPURLResponse)
}

public struct URLSessionFileTransport: FileTransport {
    let configuration: @Sendable () -> URLSessionConfiguration

    public init(configuration: @escaping @Sendable () -> URLSessionConfiguration = {
        let c = URLSessionConfiguration.ephemeral
        c.timeoutIntervalForRequest = 60
        c.waitsForConnectivity = false
        return c
    }) { self.configuration = configuration }

    public func upload(_ request: URLRequest, file: URL, progress: @escaping @Sendable (Double) -> Void) async throws -> (Data, HTTPURLResponse) {
        let watcher = Watcher(progress: progress)
        let session = URLSession(configuration: configuration(), delegate: watcher, delegateQueue: nil)
        defer { session.finishTasksAndInvalidate() }
        let (data, response) = try await session.upload(for: request, fromFile: file, delegate: watcher)
        guard let http = response as? HTTPURLResponse else { throw URLError(.badServerResponse) }
        return (data, http)
    }

    private final class Watcher: NSObject, URLSessionTaskDelegate {
        let progress: @Sendable (Double) -> Void
        init(progress: @escaping @Sendable (Double) -> Void) { self.progress = progress }
        func urlSession(_ session: URLSession, task: URLSessionTask, didSendBodyData bytesSent: Int64, totalBytesSent: Int64, totalBytesExpectedToSend: Int64) {
            guard totalBytesExpectedToSend > 0 else { return }
            progress(min(1, Double(totalBytesSent) / Double(totalBytesExpectedToSend)))
        }
    }
}

extension APIClient {
    /// What the server takes at most (server/internal/api, `maxUpload`).
    public static let maxUploadBytes = 100 << 20

    /// `POST /api/uploads` with a file from disk. The request's body is
    /// written to `scratch` first and removed again.
    public func upload(file: URL, name: String, mimeType: String, scratch: URL, by files: any FileTransport = URLSessionFileTransport(),
                       progress: @escaping @Sendable (Double) -> Void = { _ in }) async throws -> AttachmentRef {
        let boundary = "acorn-\(UUID().uuidString)"
        let body = scratch.appendingPathComponent("body-\(UUID().uuidString)")
        defer { try? FileManager.default.removeItem(at: body) }
        try MultipartFile.write(file: file, name: name, mimeType: mimeType, boundary: boundary, to: body)
        var req = try makeRequest(.post, "/api/uploads")
        req.setValue("multipart/form-data; boundary=\(boundary)", forHTTPHeaderField: "Content-Type")
        req.timeoutInterval = 60 // without any byte moving
        let data: Data, response: HTTPURLResponse
        do { (data, response) = try await files.upload(req, file: body, progress: progress) } catch { throw AcornError.from(error) }
        guard (200..<300).contains(response.statusCode) else { throw AcornError.answer(status: response.statusCode, body: data) }
        do { return try AcornJSON.decoder.decode(AttachmentRef.self, from: data) } catch { throw AcornError.from(error) }
    }
}

extension AcornError {
    /// The server's own words, or a general sentence for the status.
    static func answer(status: Int, body: Data) -> AcornError {
        guard let env = try? AcornJSON.decoder.decode(ErrorEnvelope.self, from: body) else { return httpStatus(status) }
        return AcornError(code: env.error.code, message: env.error.message, hint: env.error.hint, status: status)
    }
}

/// A multipart body with one file, written piece by piece.
enum MultipartFile {
    static func write(file: URL, name: String, mimeType: String, boundary: String, to out: URL) throws {
        guard FileManager.default.createFile(atPath: out.path, contents: nil, attributes: [.posixPermissions: 0o600]) else {
            throw AcornError(code: "disk", message: "There is no space left on this device.")
        }
        let from = try FileHandle(forReadingFrom: file), to = try FileHandle(forWritingTo: out)
        defer { try? from.close(); try? to.close() }
        try to.write(contentsOf: Data("--\(boundary)\r\nContent-Disposition: form-data; name=\"file\"; filename=\"\(safe(name))\"\r\nContent-Type: \(safe(mimeType))\r\n\r\n".utf8))
        while let piece = try from.read(upToCount: 1 << 20), !piece.isEmpty { try to.write(contentsOf: piece) }
        try to.write(contentsOf: Data("\r\n--\(boundary)--\r\n".utf8))
    }

    /// A name from another app must not end the header line.
    static func safe(_ s: String) -> String {
        String(s.map { $0 == "\"" ? "'" : ($0.isNewline || $0 == "\0" || $0 == "\\" ? " " : $0) })
    }
}
