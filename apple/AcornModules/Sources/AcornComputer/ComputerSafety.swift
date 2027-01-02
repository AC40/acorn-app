#if os(macOS)
import AcornTangram
import AppKit
import CoreGraphics
import Foundation
import Observation
import os
import SwiftUI

let computerLog = Logger(subsystem: "app.acorn.computer", category: "computer")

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
    public let summary: String
    public let symbol: String
    public var outcome: Outcome
    public var duration: TimeInterval?
}

public struct ComputerBotAppearance: Sendable, Equatable {
    public var name: String
    public var colors: [Color]
    public var seed: Int
    public var shape: String?
    public var own: TangramOwn?

    public init(name: String, colors: [Color], seed: Int, shape: String? = nil, own: TangramOwn? = nil) {
        self.name = name
        self.colors = colors
        self.seed = seed
        self.shape = shape
        self.own = own
    }
}

@MainActor
@Observable
public final class ComputerSafety {
    public var isEnabled: Bool {
        didSet {
            if !isEnabled { cancelRunning?() ; hideIndicator() }
            onCapabilitiesChanged?()
        }
    }
    public var allowedActions: Set<ComputerAction> = Set(ComputerAction.allCases) {
        didSet { onCapabilitiesChanged?() }
    }
    private static let stopCooldown: TimeInterval = 30
    @ObservationIgnored var idleTimeout: TimeInterval = 6
    @ObservationIgnored var stoppedNotice: TimeInterval = 2.5
    public var showsIndicator = true

    private(set) var isActive = false
    private(set) var activeBot: ComputerBotAppearance?
    private var activeBotId: String?
    public var nameOfActiveBot: String? { isActive && !isStopped ? activeBot?.name : nil }
    private(set) var lastEntry: ComputerLogEntry?
    public private(set) var log: [ComputerLogEntry] = []
    private var stoppedUntil: Date?
    private(set) var runningCount = 0
    var escapeHoldProgress: Double = 0

    public var isStopped: Bool {
        guard let stoppedUntil else { return false }
        return stoppedUntil > Date()
    }

    @ObservationIgnored public var appearance: ((_ botId: String, _ botName: String) -> ComputerBotAppearance?)?
    @ObservationIgnored public var onStop: ((_ botIds: Set<String>) -> Void)?
    @ObservationIgnored public var onCapabilitiesChanged: (() -> Void)?

    @ObservationIgnored var cancelRunning: (() -> Void)?
    @ObservationIgnored private var recentBots: Set<String> = []
    @ObservationIgnored private var idleTask: Task<Void, Never>?
    @ObservationIgnored private var escapeTask: Task<Void, Never>?
    @ObservationIgnored private var indicator: ComputerIndicator?

    public init(isEnabled: Bool = false) {
        self.isEnabled = isEnabled
    }

    public func stopAll() {
        stoppedUntil = Date().addingTimeInterval(Self.stopCooldown)
        cancelRunning?()
        let bots = recentBots
        recentBots = []
        computerLog.notice("computer use stopped by the user")
        onStop?(bots)
        escapeHoldProgress = 0
        indicator?.fit()
        hideWhenIdle()
    }

    public func resume() {
        stoppedUntil = nil
    }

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
