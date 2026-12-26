import Foundation

extension APIClient {
    /// Saves the answer as a file, which replaces what is there. It never is
    /// in memory as a whole.
    /// - place: where the file goes. The answer can say what kind of file it is.
    @discardableResult
    func download(_ request: URLRequest, watcher: DownloadWatcher? = nil, to place: (URLResponse) -> URL) async throws -> URL {
        try needsServer()
        var request = request
        request.setValue("*/*", forHTTPHeaderField: "Accept")
        request.timeoutInterval = 3600
        do {
            let (temp, response) = try await noting(addressed(request)) { try await URLSession.shared.download(for: $0, delegate: watcher) }
            defer { try? FileManager.default.removeItem(at: temp) }
            try Self.check(response, data: { (try? Data(contentsOf: temp)) ?? Data() })
            let file = place(response)
            try FileManager.default.createDirectory(at: file.deletingLastPathComponent(), withIntermediateDirectories: true)
            try? FileManager.default.removeItem(at: file)
            try FileManager.default.moveItem(at: temp, to: file)
            return file
        } catch { throw AcornError.from(error) }
    }

    /// Throws what the server says when it says no.
    static func check(_ response: URLResponse, data: () -> Data) throws {
        guard let http = response as? HTTPURLResponse else { throw URLError(.badServerResponse) }
        guard (200..<300).contains(http.statusCode) else { throw AcornError.answer(status: http.statusCode, body: data()) }
    }
}

/// Tells how many bytes of a download came. The async `download` does not
/// call the delegate methods of a download, so this looks at its task.
final class DownloadWatcher: NSObject, URLSessionTaskDelegate, @unchecked Sendable {
    private let tell: @Sendable (Int64) -> Void
    private var observation: NSKeyValueObservation?
    init(_ tell: @escaping @Sendable (Int64) -> Void) { self.tell = tell }

    func urlSession(_ session: URLSession, didCreateTask task: URLSessionTask) {
        observation = task.observe(\.countOfBytesReceived) { [tell] task, _ in tell(task.countOfBytesReceived) }
    }
}
