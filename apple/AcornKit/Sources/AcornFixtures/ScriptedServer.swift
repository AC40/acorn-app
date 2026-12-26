import AcornKit
import Foundation

/// A server that answers by method and path, and notes what it gets. What it
/// has no answer for goes to `otherwise`, or is a 404.
public nonisolated final class ScriptedServer: HTTPTransport, FileTransport, @unchecked Sendable {
    private nonisolated enum Answer { case reply(Int, String), broken(URLError.Code) }
    private let lock = NSLock()
    private let otherwise: (any HTTPTransport)?
    private var answers: [String: [Answer]] = [:]
    private var _requests: [URLRequest] = []
    private var _offline = false
    private var _delay: Duration = .zero

    public init(otherwise: (any HTTPTransport)? = nil) { self.otherwise = otherwise }

    /// In the order they came; an upload has its file as the body.
    public var requests: [URLRequest] { lock.withLock { _requests } }
    public var calls: [String] { requests.map(Self.call) }
    public var bodies: [Data] { requests.compactMap(\.httpBody) }
    public var offline: Bool { get { lock.withLock { _offline } } set { lock.withLock { _offline = newValue } } }
    public var delay: Duration { get { lock.withLock { _delay } } set { lock.withLock { _delay = newValue } } }

    /// Answers of a path come in order; the last one stays.
    public func on(_ call: String, _ status: Int, _ body: String) { add(.reply(status, body), to: call) }
    /// The connection breaks off with this error.
    public func on(_ call: String, fails code: URLError.Code) { add(.broken(code), to: call) }
    private func add(_ answer: Answer, to call: String) { lock.withLock { answers[call, default: []].append(answer) } }

    private static func call(_ r: URLRequest) -> String { "\(r.httpMethod ?? "GET") \(r.url!.path)" }

    public func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        try await Task.sleep(for: delay)
        let answer: Answer? = lock.withLock {
            _requests.append(request)
            if _offline { return .broken(.cannotConnectToHost) }
            let call = Self.call(request)
            guard let list = answers[call] else { return nil }
            if list.count > 1 { answers[call] = Array(list.dropFirst()) }
            return list.first
        }
        let status: Int, body: String
        switch answer {
        case .reply(let s, let b): (status, body) = (s, b)
        case .broken(let code): throw URLError(code)
        case nil:
            if let otherwise { return try await otherwise.send(request) }
            (status, body) = (404, "{}")
        }
        return (Data(body.utf8), HTTPURLResponse(url: request.url!, statusCode: status, httpVersion: nil, headerFields: nil)!)
    }

    public func upload(_ request: URLRequest, file: URL, progress: @escaping @Sendable (Double) -> Void) async throws -> (Data, HTTPURLResponse) {
        progress(0.5)
        var whole = request
        whole.httpBody = try Data(contentsOf: file)
        return try await send(whole)
    }
}
