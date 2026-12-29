import Foundation

public enum PageBridge {
    public static let handler = "acorn"
    public static let gestureHandler = "acornGesture"
    public static let gestureTime: TimeInterval = 2
    public static let requestsPerWindow = 40

    public struct Refused: Error, Equatable, Sendable {
        public var message: String
        public init(_ message: String) { self.message = message }
    }

    public static func buttonName(_ body: Any) throws(Refused) -> String {
        guard let d = body as? [String: Any], d["op"] as? String == "action", d.count == 2 else { throw Refused("Unknown request.") }
        guard let s = d["name"] as? String, !s.isEmpty, s.count <= 100 else { throw Refused("The name of the button is not valid.") }
        return s
    }

    public static let script = """
    (() => {
      const port = window.webkit.messageHandlers.\(handler);
      Object.defineProperty(window, 'acorn', {value: Object.freeze({action: (name) => port.postMessage({op: 'action', name})})});
    })();
    """

    public static let gestureScript = """
    for (const type of ['click', 'keydown']) {
      window.addEventListener(type, (e) => {
        if (e.isTrusted && (type === 'click' || e.key === 'Enter' || e.key === ' ')) window.webkit.messageHandlers.\(gestureHandler).postMessage(true);
      }, true);
    }
    """
}

@MainActor
public final class PageBridgeSession {
    private let store: PageActionStore
    private let confirm: (PageAction) async -> Bool
    private var lastGesture: Date?
    private var requests: [Date] = []
    private var asking = false
    var patience: Duration = .seconds(600)

    public init(store: PageActionStore, confirm: @escaping (PageAction) async -> Bool) {
        self.store = store
        self.confirm = confirm
    }

    public func gesture(at now: Date = .now) { lastGesture = now }

    public func handle(_ body: Any, now: Date = .now) async throws(PageBridge.Refused) -> JSONValue {
        let name = try PageBridge.buttonName(body)
        requests.removeAll { now.timeIntervalSince($0) > 10 }
        guard requests.count < PageBridge.requestsPerWindow else { throw .init("Too many requests at once. Wait a moment.") }
        requests.append(now)
        do {
            return try await press(name, now)
        } catch let e as PageBridge.Refused {
            throw e
        } catch {
            throw .init(AcornError.from(error).message)
        }
    }

    private func press(_ name: String, _ now: Date) async throws -> JSONValue {
        if store.phase == .loading { await store.refresh() }
        guard let a = store.actions.first(where: { $0.name == name }) else { throw PageBridge.Refused("This page has no button “\(name)”.") }
        if let p = a.problem { throw PageBridge.Refused(p) }
        guard let g = lastGesture, now.timeIntervalSince(g) < PageBridge.gestureTime, !asking else {
            throw PageBridge.Refused("A button works only when the user clicks it.")
        }
        lastGesture = nil
        if !a.confirmed {
            asking = true
            defer { asking = false }
            guard await confirm(a) else { return .object(["state": "cancelled"]) }
        }
        try await store.press(a, confirm: !a.confirmed)
        guard let run = await store.ended(a.key, within: patience) else { return .object(["state": "running"]) }
        return .object(["state": .string(run.state.rawValue), "detail": run.detail.map(JSONValue.string) ?? .null])
    }
}
