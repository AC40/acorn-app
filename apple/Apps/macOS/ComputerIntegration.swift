import AcornComputer
import AcornKit
import AcornUI
import AppKit
import SwiftUI

/// "Let bots use this Mac": AcornComputer's executor and safety layer, wired
/// to the active server's store. The switch and the allowed actions are kept
/// in UserDefaults; capabilities go to the server with `PATCH /api/devices/me`
/// (and `computer.status`) whenever they change, so bots see what this Mac
/// can do right now.
@MainActor
final class MacComputer {
    static let shared = MacComputer()

    static let enabledKey = "letBotsUseThisMac"
    static let shellKey = "computerAllowsShell"
    static let appleScriptKey = "computerAllowsAppleScript"

    let safety: ComputerSafety
    let executor: AcornComputer.ComputerExecutor
    private weak var store: AcornStore?
    private var lastSent: AcornKit.ComputerCapabilities?
    private var observers: [NSObjectProtocol] = []
    private var timer: Timer?

    private init() {
        let defaults = UserDefaults.standard
        safety = ComputerSafety(isEnabled: defaults.bool(forKey: Self.enabledKey))
        var allowed = Set(ComputerAction.allCases)
        if defaults.object(forKey: Self.shellKey) as? Bool == false { allowed.remove(.shell) }
        if defaults.object(forKey: Self.appleScriptKey) as? Bool == false { allowed.remove(.applescript) }
        safety.allowedActions = allowed
        executor = AcornComputer.ComputerExecutor(safety: safety)

        safety.appearance = { [weak self] botId, _ in
            guard let bot = self?.store?.bot(botId) else { return nil }
            return ComputerBotAppearance(name: bot.name, colors: bot.avatar.paletteColors, seed: bot.avatar.seed, shape: bot.avatar.shape)
        }
        // Stop (overlay button or Esc held): cancel the actions and the bots' turns.
        safety.onStop = { [weak self] botIds in
            guard let store = self?.store else { return }
            store.stopAllComputerActions()
            for id in botIds {
                guard let bot = store.bot(id) else { continue }
                Task { try? await store.api.cancelTurn(thread: bot.threadId) }
            }
        }
        safety.onCapabilitiesChanged = { [weak self] in self?.pushCapabilities() }

        // Permissions can change in System Settings while Acorn runs.
        observers.append(NotificationCenter.default.addObserver(
            forName: NSApplication.didBecomeActiveNotification, object: nil, queue: .main) { _ in
            MainActor.assumeIsolated { MacComputer.shared.pushCapabilities() }
        })
        timer = Timer.scheduledTimer(withTimeInterval: 20, repeats: true) { _ in
            MainActor.assumeIsolated { MacComputer.shared.pushCapabilities() }
        }
    }

    /// Hooks a server's store up; returns the executor the store calls for `computer.request`.
    func attach(_ store: AcornStore) -> any AcornKit.ComputerExecutor {
        self.store = store
        lastSent = nil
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

    func setAllowed(_ action: ComputerAction, _ on: Bool) {
        let key = action == .shell ? Self.shellKey : Self.appleScriptKey
        UserDefaults.standard.set(on, forKey: key)
        if on { safety.allowedActions.insert(action) } else { safety.allowedActions.remove(action) }
    }

    var capabilities: AcornKit.ComputerCapabilities {
        let c = executor.capabilities()
        return AcornKit.ComputerCapabilities(enabled: c.enabled, screen: c.screen, accessibility: c.accessibility,
                                             shell: c.shell, appleScript: c.appleScript, displayName: c.displayName)
    }

    /// Sends the capabilities to the server when they changed.
    func pushCapabilities() {
        guard let store else { return }
        let caps = capabilities
        guard caps != lastSent else { return }
        lastSent = caps
        Task { await store.setComputerCapabilities(caps) }
    }
}

/// Bridges AcornKit's executor protocol to AcornComputer's executor (the two
/// packages have their own JSON types; they round-trip through Codable).
struct ComputerExecutorAdapter: AcornKit.ComputerExecutor {
    let executor: AcornComputer.ComputerExecutor

    func perform(_ request: AcornKit.ComputerRequest) async throws -> AcornKit.JSONValue {
        let params = try Self.convert(request.params, to: [String: AcornComputer.JSONValue].self)
        do {
            let result = try await executor.perform(action: request.action, params: params,
                                                    botId: request.botId, botName: request.botName)
            return try Self.convert(result, to: AcornKit.JSONValue.self)
        } catch let e as ComputerError {
            throw AcornError(code: e.code.rawValue, message: e.responseText)
        }
    }

    static func convert<In: Encodable, Out: Decodable>(_ value: In, to: Out.Type) throws -> Out {
        try JSONDecoder().decode(Out.self, from: JSONEncoder().encode(value))
    }
}

// MARK: - Settings

extension View {
    /// Plugs AcornComputer into AcornUI's Mac settings (`computerSettingsView`).
    func acornComputerSettings() -> some View {
        environment(\.computerSettingsView) { store in AnyView(MacComputerSettingsView(store: store)) }
    }
}

/// Settings › This Mac: the switch, permissions, allowed actions and the log.
struct MacComputerSettingsView: View {
    let store: AcornStore
    @Bindable private var safety = MacComputer.shared.safety

    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            SettingsGroup("Let bots use this Mac",
                          footer: "Bots with the \"Use your computer\" permission can run commands, open apps and files here, and — with the permissions below — see the screen, click and type. Risky actions still ask you first. While a bot acts, a panel with a Stop button shows on screen; holding Esc for a second also stops it.") {
                SettingsRow(icon: "desktopcomputer", title: "Let bots use this Mac",
                            subtitle: safety.isStopped ? "Stopped for a moment. New requests are refused." : (safety.isEnabled ? "On" : "Off")) {
                    Toggle("Let bots use this Mac", isOn: Binding(get: { safety.isEnabled }, set: { MacComputer.shared.isEnabled = $0 }))
                        .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                        .accessibilityIdentifier("computer.enabled")
                }
            }
            TimelineView(.periodic(from: .now, by: 2)) { _ in
                SettingsGroup("Permissions", footer: "macOS asks once per app. After you turn a permission on, Acorn may need to restart before it takes effect.") {
                    permissionRow(title: "Screen Recording", subtitle: "Screenshots, so bots can see the screen.",
                                  icon: "rectangle.dashed.badge.record", granted: ComputerPermissions.screenRecording) {
                        if !ComputerPermissions.requestScreenRecording() { ComputerPermissions.openSettings(.screenRecording) }
                    }
                    permissionRow(title: "Accessibility", subtitle: "Clicks, typing, keys and scrolling.",
                                  icon: "accessibility", granted: ComputerPermissions.accessibility) {
                        if !ComputerPermissions.requestAccessibility() { ComputerPermissions.openSettings(.accessibility) }
                    }
                }
            }
            SettingsGroup("Allowed actions") {
                SettingsRow(icon: "terminal", title: "Shell commands", subtitle: "Run commands in zsh as you.") {
                    Toggle("Shell commands", isOn: Binding(get: { safety.allowedActions.contains(.shell) }, set: { MacComputer.shared.setAllowed(.shell, $0) }))
                        .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                }
                SettingsRow(icon: "applescript", title: "AppleScript", subtitle: "Control other apps.") {
                    Toggle("AppleScript", isOn: Binding(get: { safety.allowedActions.contains(.applescript) }, set: { MacComputer.shared.setAllowed(.applescript, $0) }))
                        .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                }
            }
            if !safety.log.isEmpty {
                SettingsGroup("Recent actions") {
                    ForEach(safety.log.suffix(8).reversed()) { entry in
                        SettingsRow(icon: entry.symbol, title: "\(entry.botName): \(entry.summary)",
                                    subtitle: entry.date.formatted(date: .omitted, time: .shortened) + " · " + outcome(entry.outcome))
                    }
                }
            }
        }
    }

    private func outcome(_ o: ComputerLogEntry.Outcome) -> String {
        switch o {
        case .running: return "running"
        case .succeeded: return "done"
        case .failed(let message): return "failed: " + message
        }
    }

    private func permissionRow(title: String, subtitle: String, icon: String, granted: Bool, request: @escaping () -> Void) -> some View {
        SettingsRow(icon: icon, title: title, subtitle: subtitle) {
            if granted {
                Label("Allowed", systemImage: "checkmark.circle.fill")
                    .font(.acornCaption.weight(.medium))
                    .foregroundStyle(AcornColor.moss)
            } else {
                Button("Allow…", action: request)
            }
        }
    }
}
