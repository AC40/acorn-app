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
    /// `failures`: how many tries failed since it was connected, with the last error.
    case connecting(failures: Int, error: AcornError?)
    case connected
    /// Lost; the next try is at `retryAt`.
    case waiting(retryAt: Date, failures: Int, error: AcornError?)
    /// The token was refused; needs pairing again.
    case unauthorized

    /// Down for longer than one short gap, also while the next try runs.
    public var isOffline: Bool {
        switch self {
        case .connecting(let failures, _), .waiting(_, let failures, _): failures >= 2
        case .idle, .connected, .unauthorized: false
        }
    }
}

/// WebSocket client for `/api/ws` with reconnect and resume by event seq.
///
/// After a reconnect it passes `since=<last seq>` so the server can replay
/// missed events. The store reads its lists again after every reconnect: a
/// replay does not say what changed while the server itself was down.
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
    /// Sets the length of the next wait; "Reconnect" starts it again from the shortest.
    private var attempt = 0
    private var connectedOnce = false
    private var wakeup: CheckedContinuation<Void, Never>?
    private var wakeupID = 0
    private let backoff = Backoff()
    private var pathMonitor: NWPathMonitor?
    private var lastPath: NWPath?
    /// The address of the connection that is open or was tried last.
    private var base: URL?

    /// How often the connection is checked, and how long the server may take to answer.
    private let pingEvery: Duration
    private let pongWithin: Duration
    /// Messages and pongs that came in on this connection.
    private var signs = 0
    /// The connection that was ended because the server did not answer.
    private var silent: URLSessionWebSocketTask?
    private var lastGap: Date?

    public init(api: APIClient, session: URLSession = URLSession(configuration: .default), pingEvery: Duration = .seconds(25), pongWithin: Duration = .seconds(10)) {
        self.api = api
        self.session = session
        self.pingEvery = pingEvery
        self.pongWithin = pongWithin
    }

    public func start() {
        guard loop == nil else { return }
        loop = Task { [weak self] in await self?.run() }
        let monitor = NWPathMonitor()
        monitor.pathUpdateHandler = { [weak self] path in
            Task { @MainActor in self?.pathChanged(path) }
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

    /// Skip the backoff wait (app became active, network came back, user tapped
    /// Retry). A connection that is open may be dead by now, so it is checked.
    public func reconnectNow() {
        if case .waiting = state {
            attempt = 0
            wake()
        } else if state == .connected, let task {
            Task { await check(task) }
        }
    }

    private func pathChanged(_ path: NWPath) {
        let isOther = lastPath != nil && lastPath != path
        lastPath = path
        // What was proven in one network says nothing in the next.
        if isOther { api.route?.forget() }
        guard path.status == .satisfied else { return }
        if isOther { followAddress() }
        reconnectNow()
    }

    /// Moves the open connection when another address is the right one now.
    func followAddress() {
        guard let route = api.route else { return }
        if state == .unauthorized, loop != nil {
            // Another Acorn may have answered at the same address of another home.
            loop = Task { [weak self] in await self?.run() }
            return
        }
        Task {
            guard let now = try? await route.resolved(), now != base, state == .connected else { return }
            task?.cancel(with: .goingAway, reason: nil)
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
        var failures = 0, failure: AcornError?
        while !Task.isCancelled {
            state = .connecting(failures: failures, error: failure)
            let at: URL
            do { at = try await api.route?.resolved() ?? api.baseURL } catch {
                if Task.isCancelled { return }
                let e = AcornError.from(error)
                if e.isUnauthorized {
                    state = .unauthorized
                    return
                }
                failure = e
                failures += 1
                await pause(failures: failures, error: failure)
                continue
            }
            if Task.isCancelled { return }
            base = at
            guard let url = api.webSocketURL(since: lastEventSeq, at: at) else { return }
            var request = URLRequest(url: url)
            if let token = api.token { request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization") }
            let ws = session.webSocketTask(with: request)
            ws.maximumMessageSize = 16 * 1024 * 1024
            task = ws
            ws.resume()

            var gotFirst = false
            do {
                while !Task.isCancelled {
                    let message = try await ws.receive()
                    if !gotFirst {
                        gotFirst = true
                        attempt = 0
                        failures = 0
                        state = .connected
                        startPinger(ws)
                        onConnected?(connectedOnce)
                        connectedOnce = true
                    }
                    signs += 1
                    handle(message)
                }
            } catch {
                if let http = ws.response as? HTTPURLResponse, http.statusCode == 401 {
                    state = .unauthorized
                    pinger?.cancel()
                    return
                }
                failure = AcornError.from(silent === ws ? URLError(.timedOut) : error)
            }
            pinger?.cancel()
            ws.cancel(with: .goingAway, reason: nil)
            if Task.isCancelled { return }
            api.route?.forget(at)
            failures += 1
            await pause(failures: failures, error: failure)
        }
    }

    private func pause(failures: Int, error: AcornError?) async {
        let delay = backoff.delay(attempt: attempt)
        attempt += 1
        state = .waiting(retryAt: Date().addingTimeInterval(delay), failures: failures, error: error)
        await sleepOrWake(seconds: delay)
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
            while let every = self?.pingEvery {
                try? await Task.sleep(for: every)
                if Task.isCancelled { return }
                await self?.check(ws)
            }
        }
    }

    /// Ends a connection the server does not answer on. When the network
    /// changes or the device slept, `receive` can wait on it for many minutes.
    private func check(_ ws: URLSessionWebSocketTask) async {
        let before = signs
        ws.sendPing { [weak self] error in
            guard error == nil else { return }
            Task { @MainActor in self?.signs += 1 }
        }
        try? await Task.sleep(for: pongWithin)
        guard signs == before, task === ws, !Task.isCancelled else { return }
        silent = ws
        ws.cancel()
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
        var envelope: EventEnvelope
        do { envelope = try AcornJSON.decoder.decode(EventEnvelope.self, from: data) } catch {
            // What this event changed is not known: the lists are read again.
            // Once a minute at most, because the next one may be the same.
            UnreadParts.note(error, reading: EventEnvelope.self)
            if let lastGap, Date().timeIntervalSince(lastGap) < 60 { return }
            lastGap = Date()
            onEvent?(EventEnvelope(type: "resync", seq: nil, event: .resync))
            return
        }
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
