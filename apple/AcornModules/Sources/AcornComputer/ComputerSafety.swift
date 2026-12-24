#if os(macOS)
import AppKit
import CoreGraphics
import Foundation
import Observation
import os
import SwiftUI

let computerLog = Logger(subsystem: "app.acorn.computer", category: "computer")

/// One action a bot took on this Mac.
public struct ComputerLogEntry: Identifiable, Sendable, Equatable {
    public enum Outcome: Sendable, Equatable {
        case running
        case succeeded
        case failed(String)
    }

    public let id: UUID
    public let date: Date
    public let botId: String
    public let botName: String
    public let action: String
    /// A short human sentence ("Clicked at 512, 300"). Typed text is never logged.
    public let summary: String
    /// SF Symbol for the action.
    public let symbol: String
    public var outcome: Outcome
    public var duration: TimeInterval?
}

/// How a bot looks (for the overlay).
public struct ComputerBotAppearance: Sendable, Equatable {
    public var name: String
    public var colors: [Color]
    public var seed: Int
    /// The figure of its avatar; nil: from the seed.
    public var shape: String?

    public init(name: String, colors: [Color], seed: Int, shape: String? = nil) {
        self.name = name
        self.colors = colors
        self.seed = seed
        self.shape = shape
    }
}

/// The safety layer around computer use: the global kill switch, the action log,
/// Stop (button, Esc held for 1 s, or `stopAll()`), and the on-screen indicator.
@MainActor
@Observable
public final class ComputerSafety {
    /// The "Let bots use this Mac" switch. Off refuses every action.
    public var isEnabled: Bool {
        didSet {
            if !isEnabled { cancelRunning?() ; hideIndicator() }
            onCapabilitiesChanged?()
        }
    }
    /// Actions the user allows (shell and AppleScript can be turned off separately).
    public var allowedActions: Set<ComputerAction> = Set(ComputerAction.allCases) {
        didSet { onCapabilitiesChanged?() }
    }
    /// After Stop, requests are refused for this long (or until `resume()`).
    public var stopCooldown: TimeInterval = 30
    /// The indicator stays this long after the last action.
    public var idleTimeout: TimeInterval = 6
    /// Show the floating panel and the screen border while a bot acts.
    public var showsIndicator = true

    public private(set) var isActive = false
    public private(set) var activeBot: ComputerBotAppearance?
    public private(set) var activeBotId: String?
    public private(set) var lastEntry: ComputerLogEntry?
    public private(set) var log: [ComputerLogEntry] = []
    public private(set) var stoppedUntil: Date?
    public private(set) var runningCount = 0
    /// Progress of the Esc hold (0...1) for the indicator.
    public private(set) var escapeHoldProgress: Double = 0

    public var isStopped: Bool {
        guard let stoppedUntil else { return false }
        return stoppedUntil > Date()
    }

    /// Looks up name, colors and seed of a bot for the overlay. Without it a neutral avatar is used.
    @ObservationIgnored public var appearance: ((_ botId: String, _ botName: String) -> ComputerBotAppearance?)?
    /// Called when the user stops computer use, with the bots that were acting.
    /// The app should cancel their turns (`POST /api/threads/{id}/cancel`).
    @ObservationIgnored public var onStop: ((_ botIds: Set<String>) -> Void)?
    /// Every log entry when it starts and when it finishes.
    @ObservationIgnored public var onLog: ((ComputerLogEntry) -> Void)?
    /// Something that changes `ComputerCapabilities` changed (send `computer.status`).
    @ObservationIgnored public var onCapabilitiesChanged: (() -> Void)?

    @ObservationIgnored var cancelRunning: (() -> Void)?
    @ObservationIgnored private var recentBots: Set<String> = []
    @ObservationIgnored private var idleTask: Task<Void, Never>?
    @ObservationIgnored private var escapeTask: Task<Void, Never>?
    @ObservationIgnored private var indicator: ComputerIndicator?
    @ObservationIgnored let maxLogEntries = 300

    public init(isEnabled: Bool = false) {
        self.isEnabled = isEnabled
    }

    // MARK: Stop

    /// Stops everything now: cancels running actions (and kills their processes), refuses new
    /// ones for `stopCooldown`, and calls `onStop` so the app can cancel the bots' turns.
    public func stopAll() {
        stoppedUntil = Date().addingTimeInterval(stopCooldown)
        cancelRunning?()
        let bots = recentBots
        recentBots = []
        computerLog.notice("computer use stopped by the user")
        onStop?(bots)
        escapeHoldProgress = 0
        // Keep the indicator a moment so the user sees it worked.
        indicatorState(stopped: true)
        scheduleIdle(after: 2.5)
    }

    /// Allows actions again before the cooldown ends (for example when the user sends a new message).
    public func resume() {
        stoppedUntil = nil
    }

    public func clearLog() { log.removeAll() }

    // MARK: Executor hooks

    func begin(action: ComputerAction, params: [String: JSONValue], botId: String, botName: String) throws -> UUID {
        guard isEnabled else {
            throw ComputerError(.disabled, "Computer use is turned off on this Mac.",
                                hint: "The user can turn on \"Let bots use this Mac\" in Acorn's settings.")
        }
        if isStopped {
            let seconds = Int((stoppedUntil?.timeIntervalSinceNow ?? 0).rounded(.up))
            throw ComputerError(.stopped, "The user stopped computer use on this Mac.",
                                hint: "Don't retry now (\(seconds) s left). Ask the user before using the Mac again.")
        }
        guard allowedActions.contains(action) else {
            throw ComputerError(.actionNotAllowed, "The user does not allow \(action.rawValue) on this Mac.")
        }
        let entry = ComputerLogEntry(id: UUID(), date: Date(), botId: botId, botName: botName, action: action.rawValue,
                                     summary: Self.summary(action, params), symbol: Self.symbol(action),
                                     outcome: .running, duration: nil)
        append(entry)
        runningCount += 1
        recentBots.insert(botId)
        lastEntry = entry
        computerLog.info("\(botName, privacy: .public) \(action.rawValue, privacy: .public): \(entry.summary, privacy: .private)")
        activate(botId: botId, botName: botName)
        return entry.id
    }

    func end(_ id: UUID, outcome: ComputerLogEntry.Outcome) {
        runningCount = max(0, runningCount - 1)
        guard let i = log.lastIndex(where: { $0.id == id }) else { return }
        log[i].outcome = outcome
        log[i].duration = Date().timeIntervalSince(log[i].date)
        if lastEntry?.id == id { lastEntry = log[i] }
        if case .failed(let msg) = outcome {
            computerLog.notice("\(self.log[i].action, privacy: .public) failed: \(msg, privacy: .public)")
        }
        onLog?(log[i])
        if !isStopped { scheduleIdle(after: idleTimeout) }
    }

    private func append(_ entry: ComputerLogEntry) {
        log.append(entry)
        if log.count > maxLogEntries { log.removeFirst(log.count - maxLogEntries) }
        onLog?(entry)
    }

    // MARK: Indicator

    private func activate(botId: String, botName: String) {
        idleTask?.cancel()
        if activeBotId != botId || activeBot == nil {
            activeBotId = botId
            activeBot = appearance?(botId, botName) ?? ComputerBotAppearance(name: botName, colors: [], seed: Self.stableSeed(botId))
        }
        if !isActive {
            isActive = true
            startEscapeMonitor()
        }
        if showsIndicator {
            if indicator == nil { indicator = ComputerIndicator(safety: self) }
            indicator?.show()
        }
        indicatorState(stopped: false)
    }

    private func indicatorState(stopped: Bool) {
        indicator?.refreshLayout()
    }

    private func scheduleIdle(after seconds: TimeInterval) {
        idleTask?.cancel()
        idleTask = Task { [weak self] in
            try? await Task.sleep(for: .seconds(seconds))
            guard let self, !Task.isCancelled, self.runningCount == 0 else { return }
            self.hideIndicator()
        }
    }

    private func hideIndicator() {
        isActive = false
        escapeTask?.cancel()
        escapeTask = nil
        escapeHoldProgress = 0
        indicator?.hide()
    }

    /// Watches the hardware Esc key while a bot is active. Uses the HID key state, which
    /// ignores the key events bots post and needs no extra permission.
    private func startEscapeMonitor() {
        escapeTask?.cancel()
        escapeTask = Task { [weak self] in
            var heldSince: Date?
            while !Task.isCancelled {
                try? await Task.sleep(for: .milliseconds(80))
                guard let self else { return }
                let down = CGEventSource.keyState(.hidSystemState, key: CGKeyCode(53))
                if down {
                    let since = heldSince ?? Date()
                    heldSince = since
                    let held = Date().timeIntervalSince(since)
                    self.escapeHoldProgress = min(1, held / 1.0)
                    if held >= 1.0 {
                        heldSince = nil
                        self.stopAll()
                        return
                    }
                } else if heldSince != nil {
                    heldSince = nil
                    self.escapeHoldProgress = 0
                }
            }
        }
    }

    static func stableSeed(_ s: String) -> Int {
        var h: UInt64 = 1_469_598_103_934_665_603
        for b in s.utf8 { h = (h ^ UInt64(b)) &* 1_099_511_628_211 }
        return Int(h % 100_000)
    }

    // MARK: Text

    static func symbol(_ action: ComputerAction) -> String {
        switch action {
        case .screenshot: return "camera.viewfinder"
        case .click: return "cursorarrow.click"
        case .move: return "cursorarrow.motionlines"
        case .drag: return "hand.draw"
        case .type: return "keyboard"
        case .key: return "command"
        case .scroll: return "scroll"
        case .open: return "arrow.up.forward.app"
        case .shell: return "terminal"
        case .applescript: return "applescript"
        case .readFile: return "doc.text.magnifyingglass"
        case .writeFile: return "square.and.pencil"
        case .listApps: return "square.grid.2x2"
        case .frontmost: return "macwindow"
        case .uiTree: return "list.bullet.indent"
        case .uiPress: return "hand.tap"
        case .uiSetValue: return "character.cursor.ibeam"
        case .windowScreenshot: return "macwindow.on.rectangle"
        }
    }

    static func summary(_ action: ComputerAction, _ p: [String: JSONValue]) -> String {
        func n(_ k: String) -> String { p[k]?.intValue.map(String.init) ?? "?" }
        func short(_ s: String, _ max: Int = 60) -> String {
            let one = s.replacingOccurrences(of: "\n", with: " ⏎ ")
            return one.count > max ? String(one.prefix(max - 1)) + "…" : one
        }
        func path(_ s: String) -> String { (s as NSString).abbreviatingWithTildeInPath }
        switch action {
        case .screenshot: return "Took a screenshot"
        case .click:
            let count = p["count"]?.intValue ?? 1
            let button = p["button"]?.stringValue ?? "left"
            let verb = button == "right" ? "Right-clicked" : (count == 2 ? "Double-clicked" : (count >= 3 ? "Triple-clicked" : "Clicked"))
            return "\(verb) at \(n("x")), \(n("y"))"
        case .move: return "Moved the pointer to \(n("x")), \(n("y"))"
        case .drag: return "Dragged from \(n("fromX")), \(n("fromY")) to \(n("toX")), \(n("toY"))"
        case .type:
            let count = p["text"]?.stringValue?.count ?? 0
            return "Typed \(count) character\(count == 1 ? "" : "s")"
        case .key:
            let keys = p["keys"]?.stringValue ?? ""
            let pretty = (try? KeyCombo.parseSequence(keys))?.map(\.description).joined(separator: " ") ?? keys
            return "Pressed \(pretty)"
        case .scroll:
            let dy = p["dy"]?.intValue ?? 0, dx = p["dx"]?.intValue ?? 0
            let dir = abs(dy) >= abs(dx) ? (dy >= 0 ? "down" : "up") : (dx >= 0 ? "right" : "left")
            return "Scrolled \(dir) at \(n("x")), \(n("y"))"
        case .open: return "Opened \(short(p["target"]?.stringValue ?? "?", 50))"
        case .shell: return "Ran \(short(p["command"]?.stringValue ?? "?"))"
        case .applescript: return "Ran an AppleScript"
        case .readFile: return "Read \(path(p["path"]?.stringValue ?? "?"))"
        case .writeFile:
            let bytes = p["contentBase64"]?.stringValue.map { $0.count * 3 / 4 } ?? 0
            return "Wrote \(path(p["path"]?.stringValue ?? "?")) (\(ByteCountFormatter.string(fromByteCount: Int64(bytes), countStyle: .file)))"
        case .listApps: return "Listed the open apps"
        case .frontmost: return "Checked the front app"
        case .uiTree: return "Read the window of \(short((p["app"]?.stringValue ?? p["app"]?.intValue.map(String.init) ?? "?"), 40))"
        case .uiPress:
            let what = p["query"]?.stringValue.map { "\"\(short($0, 40))\"" } ?? p["element"]?.stringValue ?? "?"
            return "Pressed \(what) in \(short((p["app"]?.stringValue ?? p["app"]?.intValue.map(String.init) ?? "?"), 30))"
        case .uiSetValue:
            let count = p["text"]?.stringValue?.count ?? 0
            return "Filled in \(count) character\(count == 1 ? "" : "s") in \(short((p["app"]?.stringValue ?? p["app"]?.intValue.map(String.init) ?? "?"), 30))"
        case .windowScreenshot: return "Took a screenshot of \(short((p["app"]?.stringValue ?? p["app"]?.intValue.map(String.init) ?? "?"), 40))"
        }
    }
}

extension ComputerSafety {
    func applyPreview(bot: ComputerBotAppearance, lastAction: ComputerAction, params: [String: JSONValue],
                      running: Bool, stopped: Bool, escapeProgress: Double) {
        activeBot = bot
        activeBotId = "preview"
        isActive = true
        runningCount = running ? 1 : 0
        lastEntry = ComputerLogEntry(id: UUID(), date: Date(), botId: "preview", botName: bot.name, action: lastAction.rawValue,
                                     summary: Self.summary(lastAction, params), symbol: Self.symbol(lastAction),
                                     outcome: running ? .running : .succeeded, duration: nil)
        stoppedUntil = stopped ? Date().addingTimeInterval(3600) : nil
        escapeHoldProgress = escapeProgress
    }
}
#endif
