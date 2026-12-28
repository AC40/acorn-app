import Foundation
import Network

public struct Backoff: Sendable {
    public var base: Double = 0.5
    public var cap: Double = 30
    public var jitter: Double = 0.2
    public init() {}
    public init(base: Double, cap: Double) {
        self.base = base
        self.cap = cap
    }

    public func delay(attempt: Int, random: Double = Double.random(in: 0...1)) -> Double {
        let raw = min(cap, base * pow(2, Double(max(0, attempt))))
        let factor = 1 - jitter + 2 * jitter * random
        return min(cap, raw * factor)
    }
}

public enum StreamState: Hashable, Sendable {
    case idle
    case connecting(failures: Int, error: AcornError?)
    case connected
    case waiting(retryAt: Date, failures: Int, error: AcornError?)
    case unauthorized

    public var isOffline: Bool {
        switch self {
        case .connecting(let failures, _), .waiting(_, let failures, _): failures >= 2
        case .idle, .connected, .unauthorized: false
        }
    }
}

@MainActor
public final class EventStream {
    public private(set) var state: StreamState = .idle {
        didSet { if state != oldValue { onStateChange?(state) } }
    }
    public private(set) var lastEventSeq: Int?
    private var replayUpTo: Int?
    private var bootId: String?

    public var onEvent: ((EventEnvelope) -> Void)?
    public var onStateChange: ((StreamState) -> Void)?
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
    private let backoff: Backoff
    private var pathMonitor: NWPathMonitor?
    private var lastPath: NWPath?
    private var base: URL?

    private let pingEvery: Duration
    private let pongWithin: Duration
    private var signs = 0
    private var silent: URLSessionWebSocketTask?
    private var lastGap: Date?
    private var isCheckingAfterFailure = false

    public init(api: APIClient, session: URLSession = URLSession(configuration: .default), pingEvery: Duration = .seconds(25), pongWithin: Duration = .seconds(10),
                backoff: Backoff = Backoff()) {
        self.api = api
        self.backoff = backoff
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

    public func reconnectNow() {
        switch state {
        case .waiting, .unauthorized:
            attempt = 0
            wake()
        case .connected:
            if let task { Task { await check(task) } }
        case .idle, .connecting: break
        }
    }

    public func serverAnswered() {
        if case .waiting = state { wake() }
    }

    public func requestFailed() {
        guard state == .connected, !isCheckingAfterFailure, let task else { return }
        isCheckingAfterFailure = true
        Task {
            await check(task, within: min(pongWithin, .seconds(4)))
            isCheckingAfterFailure = false
        }
    }

    private func pathChanged(_ path: NWPath) {
        let isOther = lastPath != nil && lastPath != path
        lastPath = path
        if isOther { api.route?.forget() }
        guard path.status == .satisfied else { return }
        if isOther { followAddress() }
        reconnectNow()
    }

    func followAddress() {
        guard let route = api.route else { return }
        guard state == .connected else { return reconnectNow() }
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
            if state != .unauthorized { state = .connecting(failures: failures, error: failure) }
            let at: URL
            do { at = try await api.route?.resolved() ?? api.baseURL } catch {
                if Task.isCancelled { return }
                failure = AcornError.from(error)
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
                let refused = (ws.response as? HTTPURLResponse)?.statusCode == 401
                failure = refused ? AcornError.answer(status: 401, body: Data()) : AcornError.from(silent === ws ? URLError(.timedOut) : error)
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
        state = error?.isUnauthorized == true ? .unauthorized : .waiting(retryAt: Date().addingTimeInterval(delay), failures: failures, error: error)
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

    private func check(_ ws: URLSessionWebSocketTask, within patience: Duration? = nil) async {
        let before = signs
        ws.sendPing { [weak self] error in
            guard error == nil else { return }
            Task { @MainActor in self?.signs += 1 }
        }
        try? await Task.sleep(for: patience ?? pongWithin)
        guard signs == before, task === ws, !Task.isCancelled else { return }
        silent = ws
        ws.cancel()
    }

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
            UnreadParts.note(error, reading: EventEnvelope.self)
            if let lastGap, Date().timeIntervalSince(lastGap) < 60 { return }
            lastGap = Date()
            onEvent?(EventEnvelope(type: "resync", seq: nil, event: .resync))
            return
        }
        if let seq = envelope.seq { lastEventSeq = max(lastEventSeq ?? 0, seq) }
        if case .hello(let hello) = envelope.event {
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
