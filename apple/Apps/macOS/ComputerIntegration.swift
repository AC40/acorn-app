import AcornComputer
import AcornKit
import AcornUI
import AppKit
import SwiftUI

/// "Let bots use this Mac": AcornComputer's executor and safety layer, wired
/// to the active server's store. The switch and the allowed actions are kept
/// in UserDefaults; the store tells the server when the capabilities change,
/// so bots see what this Mac can do right now.
@MainActor
final class MacComputer {
    static let shared = MacComputer()

    private static let enabledKey = "letBotsUseThisMac"

    /// The actions the user can forbid one by one; the raw value is their key in UserDefaults.
    enum OptionalAction: String, CaseIterable {
        case shell = "computerAllowsShell"
        case appleScript = "computerAllowsAppleScript"

        var action: ComputerAction {
            switch self {
            case .shell: .shell
            case .appleScript: .applescript
            }
        }
    }

    let safety: ComputerSafety
    let executor: AcornComputer.ComputerExecutor
    private weak var store: AcornStore?

    private init() {
        let defaults = UserDefaults.standard
        safety = ComputerSafety(isEnabled: defaults.bool(forKey: Self.enabledKey))
        var allowed = Set(ComputerAction.allCases)
        for o in OptionalAction.allCases where defaults.object(forKey: o.rawValue) as? Bool == false { allowed.remove(o.action) }
        safety.allowedActions = allowed
        executor = AcornComputer.ComputerExecutor(safety: safety)

        safety.appearance = { [weak self] botId, _ in
            guard let bot = self?.store?.bot(botId) else { return nil }
            return ComputerBotAppearance(name: bot.name, colors: bot.avatar.paletteColors, seed: bot.avatar.seed, shape: bot.avatar.shape, own: bot.avatar.own)
        }
        // Stop (overlay button or Esc held): cancel the actions and the bots' work.
        safety.onStop = { [weak self] botIds in
            guard let store = self?.store else { return }
            Task { await store.stopComputerUse(by: botIds) }
        }
        safety.onCapabilitiesChanged = { [weak self] in self?.pushCapabilities() }

        // Permissions can change in System Settings while Acorn runs.
        _ = NotificationCenter.default.addObserver(forName: NSApplication.didBecomeActiveNotification, object: nil, queue: .main) { _ in
            MainActor.assumeIsolated { MacComputer.shared.pushCapabilities() }
        }
        _ = Timer.scheduledTimer(withTimeInterval: 20, repeats: true) { _ in
            MainActor.assumeIsolated { MacComputer.shared.pushCapabilities() }
        }
    }

    /// Hooks a server's store up; returns the executor the store calls for `computer.request`.
    func attach(_ store: AcornStore) -> any AcornKit.ComputerExecutor {
        self.store = store
        pushCapabilities()
        return ComputerExecutorAdapter(executor: executor)
    }

    var isEnabled: Bool {
        get { safety.isEnabled }
        set {
            UserDefaults.standard.set(newValue, forKey: Self.enabledKey)
            if newValue { safety.resume() }
            safety.isEnabled = newValue // calls onCapabilitiesChanged
        }
    }

    func setAllowed(_ optional: OptionalAction, _ on: Bool) {
        UserDefaults.standard.set(on, forKey: optional.rawValue)
        if on { safety.allowedActions.insert(optional.action) } else { safety.allowedActions.remove(optional.action) }
    }

    private func pushCapabilities() {
        let c = executor.capabilities()
        store?.setComputerCapabilities(AcornKit.ComputerCapabilities(enabled: c.enabled, screen: c.screen, accessibility: c.accessibility,
                                                                     shell: c.shell, appleScript: c.appleScript, displayName: c.displayName))
    }
}

/// Runs what AcornKit asks for with AcornComputer's executor, and gives its
/// errors the form the server knows.
struct ComputerExecutorAdapter: AcornKit.ComputerExecutor {
    let executor: AcornComputer.ComputerExecutor

    func perform(_ request: AcornKit.ComputerRequest) async throws -> JSONValue {
        do {
            return try await executor.perform(action: request.action, params: request.params, botId: request.botId, botName: request.botName)
        } catch let e as ComputerError {
            throw AcornError(code: e.code.rawValue, message: e.responseText)
        }
    }
}

// MARK: - Settings

extension View {
    /// Plugs AcornComputer into AcornUI's Mac settings (`computerSettingsView`).
    func acornComputerSettings() -> some View {
        environment(\.computerSettingsView) { AnyView(MacComputerSettingsView()) }
    }
}

/// Settings › Computer Use: the switch, permissions, allowed actions and the log.
struct MacComputerSettingsView: View {
    private let safety = MacComputer.shared.safety

    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            SettingsGroup(footer: String(localized: "Risky actions require approval. To stop a bot, click Stop on screen or hold Esc for 1 second.")) {
                SettingsRow(title: String(localized: "Let bots use this Mac"),
                            subtitle: safety.isStopped ? String(localized: "Paused temporarily.") : nil) {
                    Toggle("Let bots use this Mac", isOn: Binding(get: { safety.isEnabled }, set: { MacComputer.shared.isEnabled = $0 }))
                        .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                        .accessibilityIdentifier("computer.enabled")
                }
            }
            SettingsGroup(String(localized: "What bots can do")) {
                TimelineView(.periodic(from: .now, by: 2)) { _ in
                    VStack(spacing: 0) {
                        permissionRow(title: String(localized: "See the screen"), subtitle: String(localized: "Needs Screen Recording in macOS."),
                                      granted: ComputerPermissions.screenRecording) {
                            if !ComputerPermissions.requestScreenRecording() { ComputerPermissions.openSettings(.screenRecording) }
                        }
                        RowDivider()
                        permissionRow(title: String(localized: "Click and type"), subtitle: String(localized: "Needs Accessibility in macOS."),
                                      granted: ComputerPermissions.accessibility) {
                            if !ComputerPermissions.requestAccessibility() { ComputerPermissions.openSettings(.accessibility) }
                        }
                    }
                }
                RowDivider()
                SettingsRow(title: String(localized: "Shell commands"), subtitle: String(localized: "Run commands with your user account.")) {
                    toggle(String(localized: "Shell commands"), .shell)
                }
                RowDivider()
                SettingsRow(title: String(localized: "AppleScript"), subtitle: String(localized: "Control other apps.")) {
                    toggle(String(localized: "AppleScript"), .appleScript)
                }
            }
            if !safety.log.isEmpty {
                SettingsGroup(String(localized: "Recent actions")) {
                    let entries = Array(safety.log.suffix(5).reversed())
                    ForEach(entries) { entry in
                        if entry.id != entries.first?.id { RowDivider(inset: 48) }
                        SettingsRow(icon: entry.symbol, title: "\(entry.botName): \(entry.summary)",
                                    subtitle: entry.date.formatted(date: .omitted, time: .shortened) + " · " + outcome(entry.outcome))
                    }
                }
            }
        }
    }

    private func toggle(_ title: String, _ optional: MacComputer.OptionalAction) -> some View {
        Toggle(title, isOn: Binding(get: { safety.allowedActions.contains(optional.action) }, set: { MacComputer.shared.setAllowed(optional, $0) }))
            .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
    }

    private func outcome(_ o: ComputerLogEntry.Outcome) -> String {
        switch o {
        case .running: return String(localized: "running")
        case .succeeded: return String(localized: "done")
        case .failed(let message): return String(localized: "failed: \(message)")
        }
    }

    private func permissionRow(title: String, subtitle: String, granted: Bool, request: @escaping () -> Void) -> some View {
        SettingsRow(title: title, subtitle: granted ? nil : subtitle) {
            if granted {
                Label("Allowed", systemImage: "checkmark.circle.fill")
                    .font(.acornCaption.weight(.medium))
                    .foregroundStyle(AcornColor.moss)
            } else {
                Button("Allow…", action: request).buttonStyle(.acornSecondary(small: true))
            }
        }
    }
}
