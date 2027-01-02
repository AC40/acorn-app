import AppKit
import AcornKit
import AcornUI
import Observation

/// The texts of our own windows, by the interface VoiceOver uses. For the own
/// process it needs no permission, and is answered on the calling thread: only
/// the main one will do, on another SwiftUI waits forever.
@MainActor enum Reader {
    static func words(_ e: AXUIElement, inBar: Bool = false, depth: Int = 0) -> (all: [String], bars: [String]) {
        func get(_ key: String) -> CFTypeRef? {
            var v: CFTypeRef?
            return AXUIElementCopyAttributeValue(e, key as CFString, &v) == .success ? v : nil
        }
        let role = get("AXRole") as? String ?? ""
        guard depth < 60, role != "AXMenuBar" else { return ([], []) }
        let bar = inBar || role == "AXToolbar"
        var all = ["AXTitle", "AXValue", "AXDescription"].compactMap { get($0) as? String }.filter { !$0.isEmpty }
        var bars = bar ? all : []
        for c in get("AXChildren") as? [AXUIElement] ?? [] {
            let inside = words(c, inBar: bar, depth: depth + 1)
            all += inside.all
            bars += inside.bars
        }
        return (all, bars)
    }
}

final class SwitchTransport: HTTPTransport, @unchecked Sendable {
    private let lock = NSLock()
    private var _mode = Mode.up
    enum Mode: String, CaseIterable { case up, offline, refuse, hang, slow, slowSend, slowAnswerToSend, breakOff }
    var mode: Mode {
        get { lock.withLock { _mode } }
        set { lock.withLock { _mode = newValue } }
    }
    let real = URLSessionTransport()
    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        switch mode {
        case .offline: throw URLError(.cannotConnectToHost)
        case .hang where request.httpMethod == "POST" && request.url?.path.hasSuffix("/messages") == true:
            try await Task.sleep(for: .seconds(600))
            throw URLError(.timedOut)
        case .breakOff where request.httpMethod == "POST" && request.url?.path.hasSuffix("/messages") == true:
            mode = .offline
            throw URLError(.networkConnectionLost)
        case .slow where request.url?.path == "/api/uploads":
            try await Task.sleep(for: .seconds(4))
            return try await real.send(request)
        case .slowSend where request.httpMethod == "POST" && request.url?.path.hasSuffix("/messages") == true:
            try await Task.sleep(for: .milliseconds(700))
            return try await real.send(request)
        case .slowAnswerToSend where request.httpMethod == "POST" && request.url?.path.hasSuffix("/messages") == true:
            let answer = try await real.send(request)
            try await Task.sleep(for: .milliseconds(700))
            return answer
        case .refuse where request.httpMethod == "POST" && request.url?.path.hasSuffix("/messages") == true:
            let body = #"{"error":{"code":"bot_paused","message":"The bot is paused.","hint":"Resume it in its settings, then send the message again."}}"#
            return (Data(body.utf8), HTTPURLResponse(url: request.url!, statusCode: 409, httpVersion: "HTTP/1.1", headerFields: ["Content-Type": "application/json"])!)
        default: return try await real.send(request)
        }
    }
}

final class FakeDrag: NSObject, NSDraggingInfo {
    let board: NSPasteboard
    let window: NSWindow
    let point: NSPoint
    init(files: [URL], window: NSWindow, point: NSPoint) {
        board = NSPasteboard(name: NSPasteboard.Name("acorn-shots-drag"))
        board.clearContents()
        let wrote = board.writeObjects(files.map { url in
            let item = NSPasteboardItem()
            item.setString(url.absoluteString, forType: .fileURL)
            return item
        })
        if !wrote { print("NOTE the drag board took nothing") }
        self.window = window
        self.point = point
    }
    var draggingDestinationWindow: NSWindow? { window }
    var draggingSourceOperationMask: NSDragOperation { .copy }
    var draggingLocation: NSPoint { point }
    var draggedImageLocation: NSPoint { point }
    var draggedImage: NSImage? { nil }
    var draggingPasteboard: NSPasteboard { board }
    var draggingSource: Any? { nil }
    var draggingSequenceNumber: Int { 7 }
    func slideDraggedImage(to screenPoint: NSPoint) {}
    var draggingFormation: NSDraggingFormation = .default
    var animatesToDestination = false
    lazy var numberOfValidItemsForDrop = board.pasteboardItems?.count ?? 0
    func enumerateDraggingItems(options enumOpts: NSDraggingItemEnumerationOptions, for view: NSView?, classes: [AnyClass],
                                searchOptions: [NSPasteboard.ReadingOptionKey: Any], using block: (NSDraggingItem, Int, UnsafeMutablePointer<ObjCBool>) -> Void) {
        var stop = ObjCBool(false)
        for (n, item) in (board.readObjects(forClasses: classes, options: searchOptions) ?? []).enumerated() where !stop.boolValue {
            guard let writer = item as? any NSPasteboardWriting else { continue }
            block(NSDraggingItem(pasteboardWriter: writer), n, &stop)
        }
    }
    var springLoadingHighlight: NSSpringLoadingHighlight { .none }
    func resetSpringLoading() {}
}

/// An app that is not active gives taps to nobody (only buttons get them).
/// {"active":true} lets this process believe it is active; it never is.
final class ShotApp: NSApplication {
    nonisolated(unsafe) static var pretends = false
    // Not checked for the main actor: AppKit asks while a click of a command is
    // still under way, and the Swift runtime crashed in that check.
    nonisolated override var isActive: Bool { Self.pretends || super.isActive }
    var isReallyActive: Bool { super.isActive }
    nonisolated(unsafe) static var tookFocus = false
    override func activate(ignoringOtherApps flag: Bool) { print("NOTE blocked: the app wanted to come forward") }
    override func activate() { print("NOTE blocked: the app wanted to come forward") }
}

final class ShotWindow: NSWindow {
    var active = false
    override var isKeyWindow: Bool { active || super.isKeyWindow }
    override var isMainWindow: Bool { active || super.isMainWindow }
    override func noResponder(for event: Selector) {}
}

@MainActor @Observable final class SilentVoice: LiveVoice {
    var isMuted = false
    var hasStopped: Bool { false }
    func stop() {}
}
