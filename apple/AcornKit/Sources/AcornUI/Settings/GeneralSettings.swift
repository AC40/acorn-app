import SwiftUI
#if os(macOS)
import ServiceManagement
#endif

/// Settings › General: how Acorn starts, how it is reached, and how a message is sent.
struct GeneralSettings: View {
    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            #if os(macOS)
            StartSettings()
            QuickMessageSettings()
            #endif
            MessageFieldSettings()
        }
    }
}

struct MessageFieldSettings: View {
    @AppStorage(BusyDelivery.storageKey) private var busyEnter: BusyDelivery = .queue
    @AppStorage(SuggestedMessage.key) private var suggests = true
    #if os(macOS)
    @AppStorage(SendKey.storageKey) private var sendKey: SendKey = .return
    #endif

    var body: some View {
        SettingsGroup(String(localized: "Message field")) {
            #if os(macOS)
            ChoiceRow(String(localized: "Send with"), subtitle: sendKey.note, selection: $sendKey, options: SendKey.allCases, id: "settings.sendKey") { $0.title }
            RowDivider()
            #endif
            ChoiceRow(String(localized: "While a bot is working"), subtitle: busyEnterNote, selection: $busyEnter, options: BusyDelivery.allCases, id: "settings.busyEnter") { $0.title }
            RowDivider()
            SettingsRow(title: String(localized: "Suggested replies"), subtitle: suggestNote) {
                Toggle("Suggested replies", isOn: $suggests).labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                    .accessibilityIdentifier("settings.suggest")
            }
        }
    }

    private var busyEnterNote: String {
        #if os(macOS)
        let others = String(localized: "Press \(sendKey.alternateKeys) for “\(busyEnter.alternate(canSteer: true).title)”.")
        #else
        let others = String(localized: "Hold Send for other options.")
        #endif
        return "\(BusyDelivery.note(busyEnter)) \(others)"
    }

    private var suggestNote: String {
        PlatformTouch.isTouch ? String(localized: "Shown in the empty field. Tap “Use” to accept.")
            : String(localized: "Shown in the empty field. Press ⇥ to accept.")
    }
}

#if os(macOS)
/// The item in the menu bar.
public enum MenuBarItem {
    public static let key = "menuBar.shown"

    /// For `MenuBarExtra(isInserted:)`, which never gets `$showsMenuBar` itself.
    ///
    /// SwiftUI writes the value back each time it updates the item, also when it
    /// is the same. SwiftUI cannot observe a key with a dot on its own, so every
    /// write to the settings counts as a change of it: the write updated the
    /// item, which wrote again, and the app hung for ever.
    public static func inserted(_ stored: Binding<Bool>) -> Binding<Bool> {
        Binding(get: { stored.wrappedValue }, set: { if $0 != stored.wrappedValue { stored.wrappedValue = $0 } })
    }
}

private struct StartSettings: View {
    @AppStorage(MenuBarItem.key) private var showsMenuBar = true
    @State private var login = SMAppService.mainApp.status
    @State private var error: AcornError?

    var body: some View {
        SettingsGroup {
            SettingsRow(title: String(localized: "Open at login")) {
                Toggle("Open at login", isOn: Binding(get: { login == .enabled || login == .requiresApproval }, set: { set($0) }))
                    .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                    .accessibilityIdentifier("settings.login")
            }
            if login == .requiresApproval {
                SettingsRow(title: String(localized: "Requires approval in macOS")) {
                    Button("Open System Settings") { SMAppService.openSystemSettingsLoginItems() }.buttonStyle(.acornSecondary(small: true))
                }
            }
            if let error { ErrorMessageView(error).groupRow(vertical: Space.m) }
            RowDivider()
            SettingsRow(title: String(localized: "Show in menu bar"), subtitle: String(localized: "Check pending approvals and activity without opening Acorn.")) {
                Toggle("Show in menu bar", isOn: $showsMenuBar).labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                    .accessibilityIdentifier("settings.menuBar")
            }
        }
        // It can be changed in System Settings too.
        .onReceive(NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)) { _ in login = SMAppService.mainApp.status }
    }

    private func set(_ on: Bool) {
        error = nil
        do { if on { try SMAppService.mainApp.register() } else { try SMAppService.mainApp.unregister() } } catch { self.error = AcornError.from(error) }
        login = SMAppService.mainApp.status
    }
}
#endif
