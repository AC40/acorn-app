#if os(macOS)
import AcornTangram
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
    /// The user's own shape or picture for it.
    public var own: TangramOwn?

    public init(name: String, colors: [Color], seed: Int, shape: String? = nil, own: TangramOwn? = nil) {
        self.name = name
        self.colors = colors
        self.seed = seed
        self.shape = shape
        self.own = own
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
    private static let stopCooldown: TimeInterval = 30
    /// The indicator stays this long after the last action, and after Stop. Tests shorten both.
    @ObservationIgnored var idleTimeout: TimeInterval = 6
    @ObservationIgnored var stoppedNotice: TimeInterval = 2.5
    /// Show the floating panel and the screen border while a bot acts.
    public var showsIndicator = true

    /// Bots act now, or did a moment ago: the time the indicator is on screen.
    private(set) var isActive = false
    private(set) var activeBot: ComputerBotAppearance?
    private var activeBotId: String?
    private(set) var lastEntry: ComputerLogEntry?
    public private(set) var log: [ComputerLogEntry] = []
    private var stoppedUntil: Date?
    private(set) var runningCount = 0
    /// Progress of the Esc hold (0...1) for the indicator.
    var escapeHoldProgress: Double = 0

    public var isStopped: Bool {
        guard let stoppedUntil else { return false }
        return stoppedUntil > Date()
    }

    /// Looks up name, colors and seed of a bot for the overlay. Without it a neutral avatar is used.
    @ObservationIgnored public var appearance: ((_ botId: String, _ botName: String) -> ComputerBotAppearance?)?
    /// Called when the user stops computer use, with the bots that were acting.
    /// The app should cancel their turns (`POST /api/threads/{id}/cancel`).
    @ObservationIgnored public var onStop: ((_ botIds: Set<String>) -> Void)?
    /// Something that changes `ComputerCapabilities` changed (send `computer.status`).
    @ObservationIgnored public var onCapabilitiesChanged: (() -> Void)?

    @ObservationIgnored var cancelRunning: (() -> Void)?
    /// The bots of this stretch of activity: Stop means them, not one that acted hours ago.
    @ObservationIgnored private var recentBots: Set<String> = []
    @ObservationIgnored private var idleTask: Task<Void, Never>?
    @ObservationIgnored private var escapeTask: Task<Void, Never>?
    @ObservationIgnored private var indicator: ComputerIndicator?

    public init(isEnabled: Bool = false) {
        self.isEnabled = isEnabled
    }

    // MARK: Stop

    /// Stops everything now: cancels running actions (and kills their processes), refuses new
    /// ones for 30 s, and calls `onStop` so the app can cancel the bots' turns.
    public func stopAll() {
        stoppedUntil = Date().addingTimeInterval(Self.stopCooldown)
        cancelRunning?()
        let bots = recentBots
        recentBots = []
        computerLog.notice("computer use stopped by the user")
        onStop?(bots)
        escapeHoldProgress = 0
        // Keep the indicator a moment so the user sees it worked.
        indicator?.fit()
        hideWhenIdle()
    }

    /// Allows actions again before the cooldown ends (for example when the user sends a new message).
    public func resume() {
        stoppedUntil = nil
    }

    // MARK: Executor hooks

    func begin(_ command: ComputerCommand, _ action: ComputerAction, botId: String, botName: String) throws -> UUID {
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
                                     summary: command.summary, symbol: command.symbol, outcome: .running, duration: nil)
        log.append(entry)
        if log.count > 300 { log.removeFirst() }
        runningCount += 1
        recentBots.insert(botId)
        lastEntry = entry
        computerLog.info("\(botName, privacy: .public) \(action.rawValue, privacy: .public): \(entry.summary, privacy: .private)")
        activate(botId: botId, botName: botName)
        return entry.id
    }

    func end(_ id: UUID, outcome: ComputerLogEntry.Outcome) {
        runningCount -= 1
        hideWhenIdle()
        guard let i = log.lastIndex(where: { $0.id == id }) else { return }
        log[i].outcome = outcome
        log[i].duration = Date().timeIntervalSince(log[i].date)
        if lastEntry?.id == id { lastEntry = log[i] }
        if case .failed(let msg) = outcome {
            computerLog.notice("\(self.log[i].action, privacy: .public) failed: \(msg, privacy: .public)")
        }
    }

    // MARK: Indicator

    private func activate(botId: String, botName: String) {
        idleTask?.cancel()
        if activeBotId != botId || activeBot == nil {
            activeBotId = botId
            activeBot = appearance?(botId, botName) ?? ComputerBotAppearance(name: botName, colors: [], seed: Self.stableSeed(botId))
        }
        isActive = true
        if escapeTask == nil { startEscapeMonitor() }
        if showsIndicator {
            if indicator == nil { indicator = ComputerIndicator(safety: self) }
            indicator?.show()
        }
    }

    /// Takes the indicator away once nothing runs. An action that Stop could not
    /// end at once keeps it, and hides it when it is over.
    private func hideWhenIdle() {
        idleTask?.cancel()
        guard runningCount == 0 else { return }
        idleTask = Task { [weak self, wait = isStopped ? stoppedNotice : idleTimeout] in
            try? await Task.sleep(for: .seconds(wait))
            if !Task.isCancelled { self?.hideIndicator() }
        }
    }

    private func hideIndicator() {
        isActive = false
        recentBots = []
        escapeTask?.cancel()
        escapeTask = nil
        escapeHoldProgress = 0
        indicator?.hide()
    }

    /// Watches the hardware Esc key while a bot is active. Uses the HID key state, which
    /// ignores the key events bots post and needs no extra permission.
    private func startEscapeMonitor() {
        escapeTask = Task { [weak self] in
            var heldSince: Date?
            while !Task.isCancelled {
                try? await Task.sleep(for: .milliseconds(80))
                guard let self, !Task.isCancelled else { return }
                let down = CGEventSource.keyState(.hidSystemState, key: CGKeyCode(53))
                if down {
                    let since = heldSince ?? Date()
                    heldSince = since
                    let held = Date().timeIntervalSince(since)
                    self.escapeHoldProgress = min(1, held / 1.0)
                    if held >= 1.0 {
                        self.escapeTask = nil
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
}
#endif
