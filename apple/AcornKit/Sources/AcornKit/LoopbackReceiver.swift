import Foundation
import Network

/// Receives the answer of a browser sign-in on this device.
///
/// Sign-in servers send the browser back to a return address. Many accept
/// only `https` addresses or an address on the device itself
/// (`http://127.0.0.1:port/…`, RFC 8252 section 7.3). An Acorn server on a
/// home network or a tailnet is reached over plain `http`, so it cannot be
/// that address. The app then listens here, takes the answer and hands it to
/// the server (`APIClient.finishOAuth`).
///
/// The listener accepts connections from this device only and answers one
/// path. Everything else gets a 404.
public final class LoopbackReceiver: Sendable {
    public enum Reply: Sendable {
        /// Send the browser on (to the app link that closes the sign-in sheet).
        case redirect(URL)
        /// Show a small page.
        case page(title: String, body: String)
    }

    /// Tried first, so that the return address (and with it the app's
    /// registration at the sign-in server) stays the same between sign-ins.
    public static let preferredPort: UInt16 = 47816
    public static let path = "/oauth/callback"

    public let port: UInt16
    public var redirectURL: String { "http://127.0.0.1:\(port)\(Self.path)" }

    private let listener: NWListener
    private let handler: @Sendable ([String: String]) async -> Reply
    private static let queue = DispatchQueue(label: "acorn.loopback-receiver")

    /// Starts listening on the preferred port, or on any free port when it is taken.
    public static func start(handler: @escaping @Sendable ([String: String]) async -> Reply) async throws -> LoopbackReceiver {
        do {
            return try await open(port: preferredPort, handler: handler)
        } catch {
            return try await open(port: 0, handler: handler)
        }
    }

    private static func open(port: UInt16, handler: @escaping @Sendable ([String: String]) async -> Reply) async throws -> LoopbackReceiver {
        let params = NWParameters.tcp
        params.allowLocalEndpointReuse = true
        // Bound to the loopback address, so only this device can connect. Do
        // not add `acceptLocalOnly`: on iOS it refuses loopback connections too
        // (the browser says "the network connection was lost").
        params.requiredLocalEndpoint = .hostPort(host: .ipv4(.loopback), port: NWEndpoint.Port(rawValue: port) ?? .any)
        let listener = try NWListener(using: params)
        let ready = OneShot()
        let bound: UInt16 = try await withCheckedThrowingContinuation { cont in
            listener.stateUpdateHandler = { state in
                switch state {
                case .ready:
                    if ready.take() { cont.resume(returning: listener.port?.rawValue ?? port) }
                case .failed(let error), .waiting(let error):
                    if ready.take() { listener.cancel(); cont.resume(throwing: error) }
                case .cancelled:
                    if ready.take() { cont.resume(throwing: CancellationError()) }
                default:
                    break
                }
            }
            listener.newConnectionHandler = { $0.cancel() } // replaced below, before any browser knows the port
            listener.start(queue: queue)
        }
        let receiver = LoopbackReceiver(listener: listener, port: bound, handler: handler)
        listener.newConnectionHandler = { [receiver] connection in receiver.serve(connection) }
        return receiver
    }

    private init(listener: NWListener, port: UInt16, handler: @escaping @Sendable ([String: String]) async -> Reply) {
        self.listener = listener
        self.port = port
        self.handler = handler
    }

    public func stop() { listener.cancel() }

    private func serve(_ connection: NWConnection) {
        connection.start(queue: Self.queue)
        read(connection, buffer: Data())
    }

    private func read(_ connection: NWConnection, buffer: Data) {
        connection.receive(minimumIncompleteLength: 1, maximumLength: 16 << 10) { [self] data, _, done, error in
            var buffer = buffer
            if let data { buffer.append(data) }
            if let end = buffer.range(of: Data("\r\n\r\n".utf8)) {
                answer(connection, head: String(decoding: buffer[..<end.lowerBound], as: UTF8.self))
            } else if done || error != nil || buffer.count > 64 << 10 {
                connection.cancel()
            } else {
                read(connection, buffer: buffer)
            }
        }
    }

    private func answer(_ connection: NWConnection, head: String) {
        guard let query = Self.query(ofRequest: head) else {
            send(connection, status: "404 Not Found", headers: [:], body: "Not found")
            return
        }
        Task {
            switch await handler(query) {
            case .redirect(let url):
                send(connection, status: "302 Found", headers: ["Location": url.absoluteString], body: "")
            case .page(let title, let body):
                send(connection, status: "200 OK", headers: ["Content-Type": "text/html; charset=utf-8"], body: Self.page(title: title, body: body))
            }
        }
    }

    private func send(_ connection: NWConnection, status: String, headers: [String: String], body: String) {
        let payload = Data(body.utf8)
        var head = "HTTP/1.1 \(status)\r\nContent-Length: \(payload.count)\r\nCache-Control: no-store\r\nConnection: close\r\n"
        for (name, value) in headers { head += "\(name): \(value)\r\n" }
        connection.send(content: Data((head + "\r\n").utf8) + payload, completion: .contentProcessed { _ in connection.cancel() })
    }

    /// The query of a `GET /oauth/callback?…` request head, or nil for any other request.
    static func query(ofRequest head: String) -> [String: String]? {
        let parts = head.prefix { $0 != "\r" && $0 != "\n" }.split(separator: " ")
        guard parts.count >= 2, parts[0] == "GET",
              let comps = URLComponents(string: "http://127.0.0.1" + parts[1]), comps.path == path else { return nil }
        var query: [String: String] = [:]
        for item in comps.queryItems ?? [] { query[item.name] = item.value ?? "" }
        return query
    }

    private static func page(title: String, body: String) -> String {
        func esc(_ s: String) -> String {
            s.replacingOccurrences(of: "&", with: "&amp;").replacingOccurrences(of: "<", with: "&lt;").replacingOccurrences(of: ">", with: "&gt;")
        }
        return """
        <!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1">
        <title>\(esc(title))</title>
        <style>body{font:16px -apple-system,system-ui,sans-serif;display:flex;min-height:90vh;align-items:center;justify-content:center;background:#faf8f5;color:#222}
        main{max-width:28rem;text-align:center;padding:2rem}h1{font-size:1.4rem}p{color:#555}</style></head>
        <body><main><h1>\(esc(title))</h1><p>\(esc(body))</p></main></body></html>
        """
    }
}

/// True for the first caller only: a listener can report more than one state.
private final class OneShot: @unchecked Sendable {
    private let lock = NSLock()
    private var taken = false
    func take() -> Bool {
        lock.lock(); defer { lock.unlock() }
        if taken { return false }
        taken = true
        return true
    }
}
