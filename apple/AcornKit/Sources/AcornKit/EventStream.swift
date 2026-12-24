import Foundation
import Network

/// Exponential backoff with jitter: 0.5 s, 1 s, 2 s … capped at 30 s.
public struct Backoff: Sendable {
    public var base: Double = 0.5
    public var cap: Double = 30
    public var jitter: Double = 0.2
    public init() {}

    public func delay(attempt: Int, random: Double = Double.random(in: 0...1)) -> Double {
        let raw = min(cap, base * pow(2, Double(max(0, attempt))))
        let factor = 1 - jitter + 2 * jitter * random
        return min(cap, raw * factor)
    }
}

/// Connection state of the live event stream, shown in the offline banner.
public enum StreamState: Hashable, Sendable {
    case idle
    case connecting
    case connected
    /// Lost; the next try is at `retryAt`.
    case waiting(retryAt: Date, attempt: Int, error: AcornError?)
    /// The token was refused; needs pairing again.
    case unauthorized
}

/// WebSocket client for `/api/ws` with reconnect and resume by event seq.
///
/// After a reconnect it passes `since=<last seq>` so the server can replay
/// missed events; if the server cannot, it sends `resync` and the store
/// reloads from REST.
@MainActor
public final class EventStream {
    public private(set) var state: StreamState = .idle {
        didSet { if state != oldValue { onStateChange?(state) } }
    }
    /// Highest global event seq seen.
    public private(set) var lastEventSeq: Int?
    /// The server's event seq when this connection opened (`hello`). Events
    /// up to it are replays of what happened while the app was away.
    private var replayUpTo: Int?
    private var bootId: String?

    public var onEvent: ((EventEnvelope) -> Void)?
    public var onStateChange: ((StreamState) -> Void)?
    /// Called after every (re)connect with whether this was a reconnect.
    public var onConnected: ((_ isReconnect: Bool) -> Void)?

    private let api: APIClient
    private let session: URLSession
    private var task: URLSessionWebSocketTask?
    private var loop: Task<Void, Never>?
    private var pinger: Task<Void, Never>?
    private var attempt = 0
    private var connectedOnce = false
    private var wakeup: CheckedContinuation<Void, Never>?
    private var wakeupID = 0
    private let backoff = Backoff()
    private var pathMonitor: NWPathMonitor?

    public init(api: APIClient, session: URLSession = URLSession(configuration: .default)) {
        self.api = api
        self.session = session
    }

    public func start() {
        guard loop == nil else { return }
        loop = Task { [weak self] in await self?.run() }
        let monitor = NWPathMonitor()
        monitor.pathUpdateHandler = { [weak self] path in
            guard path.status == .satisfied else { return }
            Task { @MainActor in self?.reconnectNow() }
        }
        monitor.start(queue: .global(qos: .utility))
        pathMonitor = monitor
    }

    public func stop() {
        loop?.cancel()
        loop = nil
        pinger?.cancel()
        task?.cancel(with: .goingAway, reason: nil)
        task = nil
        pathMonitor?.cancel()
        pathMonitor = nil
        wake()
        state = .idle
    }

    /// Skip the backoff wait (app became active, network came back, user tapped Retry).
    public func reconnectNow() {
        if case .waiting = state {
            attempt = 0
            wake()
        }
    }

    public func send(_ message: ClientMessage) {
        guard let task, let data = try? message.encoded(), let text = String(data: data, encoding: .utf8) else { return }
        task.send(.string(text)) { _ in }
    }

    private func wake(id: Int? = nil) {
        if let id, id != wakeupID { return }
        wakeup?.resume()
        wakeup = nil
    }

    private func run() async {
        while !Task.isCancelled {
            state = .connecting
            guard let url = api.webSocketURL(since: lastEventSeq) else { return }
            var request = URLRequest(url: url)
            if let token = api.token { request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization") }
            let ws = session.webSocketTask(with: request)
            ws.maximumMessageSize = 16 * 1024 * 1024
            task = ws
            ws.resume()

            var failure: AcornError?
            var gotFirst = false
            do {
                while !Task.isCancelled {
                    let message = try await ws.receive()
                    if !gotFirst {
                        gotFirst = true
                        attempt = 0
                        state = .connected
                        startPinger(ws)
                        onConnected?(connectedOnce)
                        connectedOnce = true
                    }
                    handle(message)
                }
            } catch {
                if let http = ws.response as? HTTPURLResponse, http.statusCode == 401 {
                    state = .unauthorized
                    pinger?.cancel()
                    return
                }
                failure = AcornError.from(error)
            }
            pinger?.cancel()
            ws.cancel(with: .goingAway, reason: nil)
            if Task.isCancelled { return }

            let delay = backoff.delay(attempt: attempt)
            attempt += 1
            state = .waiting(retryAt: Date().addingTimeInterval(delay), attempt: attempt, error: failure)
            await sleepOrWake(seconds: delay)
        }
    }

    private func sleepOrWake(seconds: Double) async {
        wakeupID += 1
        let id = wakeupID
        await withCheckedContinuation { (cont: CheckedContinuation<Void, Never>) in
            wakeup = cont
            Task { [weak self] in
                try? await Task.sleep(for: .seconds(seconds))
                self?.wake(id: id)
            }
        }
    }

    private func startPinger(_ ws: URLSessionWebSocketTask) {
        pinger?.cancel()
        pinger = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(for: .seconds(25))
                if Task.isCancelled { return }
                self?.send(.ping)
            }
        }
    }

    /// The server sends `hello` with its current seq, then the replay
    /// (`since`), then live events: a seq at or below the hello's is a replay.
    nonisolated static func isReplay(seq: Int?, replayUpTo: Int?) -> Bool {
        guard let seq, let replayUpTo else { return false }
        return seq <= replayUpTo
    }

    private func handle(_ message: URLSessionWebSocketTask.Message) {
        let data: Data
        switch message {
        case .string(let s): data = Data(s.utf8)
        case .data(let d): data = d
        @unknown default: return
        }
        guard var envelope = try? AcornJSON.decoder.decode(EventEnvelope.self, from: data) else { return }
        if let seq = envelope.seq { lastEventSeq = max(lastEventSeq ?? 0, seq) }
        if case .hello(let hello) = envelope.event {
            // A server that started again counts from the beginning.
            if let boot = hello.bootId, boot != bootId {
                if bootId != nil { lastEventSeq = nil }
                bootId = boot
            }
            replayUpTo = hello.eventSeq
            if lastEventSeq == nil { lastEventSeq = hello.eventSeq }
        }
        envelope.replayed = Self.isReplay(seq: envelope.seq, replayUpTo: replayUpTo)
        onEvent?(envelope)
    }
}
