import SwiftUI
#if os(macOS)
import AppKit
#else
import UIKit
#endif

/// Settings › Notifications: what Acorn shows as system notifications while
/// it runs, the sound and the badge. Kept on this device.
struct NotificationSettings: View {
    @Environment(AcornStore.self) private var store
    @AppStorage(NotificationPrefs.key) private var prefs = NotificationPrefs()
    /// Missing in previews and MacShots (no app bundle to ask the system for).
    @Environment(NotificationAccess.self) private var access: NotificationAccess?

    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            SettingsGroup(String(localized: "Notifications")) {
                SettingsRow(title: String(localized: "Show notifications"), subtitle: String(localized: "While Acorn runs, it tells you when a bot needs you or has news.")) {
                    toggle(String(localized: "Show notifications"), $prefs.enabled, id: "enabled")
                }
                if prefs.enabled, let access, access.status == .denied || access.status == .notAsked {
                    RowDivider()
                    permissionRow(access)
                        .transition(.reveal)
                }
            }
            .animation(Motion.standard, value: access?.status)

            SettingsGroup(String(localized: "Notify me about")) {
                SettingsRow(title: String(localized: "Approvals and questions"), subtitle: String(localized: "A bot needs your OK or asks you something.")) {
                    toggle(String(localized: "Approvals and questions"), $prefs.approvals, id: "approvals")
                }
                RowDivider()
                SettingsRow(title: String(localized: "Answers"), subtitle: String(localized: "A bot answered your message and you are not in its thread.")) {
                    toggle(String(localized: "Answers"), $prefs.answers, id: "answers")
                }
                RowDivider()
                SettingsRow(title: String(localized: "Notes and routine results"), subtitle: String(localized: "A bot or a routine sends you a note.")) {
                    toggle(String(localized: "Notes and routine results"), $prefs.notes, id: "notes")
                }
                RowDivider()
                SettingsRow(title: String(localized: "Errors"), subtitle: String(localized: "An error stops a bot.")) {
                    toggle(String(localized: "Errors"), $prefs.errors, id: "errors")
                }
                RowDivider()
                SettingsRow(title: String(localized: "Play a sound")) {
                    toggle(String(localized: "Play a sound"), $prefs.sound, id: "sound")
                }
            }
            .disabled(!prefs.enabled)

            SettingsGroup(footer: String(localized: "One bot can be quiet too: in its own settings, under Profile.")) {
                SettingsRow(title: Self.badgeTitle, subtitle: String(localized: "The number of open approvals and unread notes.")) {
                    toggle(Self.badgeTitle, $prefs.badge, id: "badge")
                }
            }

            BotsWithOwn(what: .notifications)
            if store.maySetUp { SettingsGroup(String(localized: "When Acorn is closed")) { SettingsPageLink(section: .ntfy) } }

            #if os(iOS)
            LiveActivitySetting()
            #endif
        }
        .task { await access?.refresh() }
        .onChange(of: prefs.enabled) { _, on in
            if on { Task { await access?.requestIfNeeded() } }
        }
        .onReceive(NotificationCenter.default.publisher(for: Self.becameActive)) { _ in
            // Back from System Settings: show the new answer.
            Task { await access?.refresh() }
        }
    }

    private func toggle(_ title: String, _ isOn: Binding<Bool>, id: String) -> some View {
        Toggle(title, isOn: isOn).labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
            .accessibilityIdentifier("settings.notifications.\(id)")
    }

    @ViewBuilder
    private func permissionRow(_ access: NotificationAccess) -> some View {
        // Beside a button there is no room for the words on a phone.
        let row = PlatformTouch.isTouch ? AnyLayout(VStackLayout(alignment: .leading, spacing: 10)) : AnyLayout(HStackLayout(spacing: Space.m))
        row {
            if !PlatformTouch.isTouch { SymbolTile("bell.slash.fill", tint: AcornColor.amber) }
            Text(access.status == .denied
                 ? "\(Self.system) blocks notifications from Acorn. Allow them in \(Self.settings)."
                 : "Acorn needs your permission to show notifications.")
                .font(.acornCallout).foregroundStyle(AcornColor.ink)
                .fixedSize(horizontal: false, vertical: true)
            if !PlatformTouch.isTouch { Spacer(minLength: Space.s) }
            if access.status == .denied {
                Button(Self.openTitle) { access.openSystemSettings() }
                    .buttonStyle(.acornSecondary(small: true))
                    .accessibilityIdentifier("settings.notifications.openSystemSettings")
            } else {
                Button("Allow") { Task { await access.request() } }
                    .buttonStyle(.acornPrimary(small: true))
                    .accessibilityIdentifier("settings.notifications.allow")
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.horizontal, PlatformTouch.isTouch ? PageMetrics.rowInset : 14).padding(.vertical, 12)
    }

    #if os(macOS)
    static let system = "macOS"
    static let badgeTitle = String(localized: "Badge on the Dock icon")
    static let openTitle = String(localized: "Open System Settings")
    static let settings = String(localized: "System Settings")
    static let becameActive = NSApplication.didBecomeActiveNotification
    #else
    static let system = "iOS"
    static let badgeTitle = String(localized: "Badge on the app icon")
    static let openTitle = String(localized: "Open Settings")
    static let settings = String(localized: "the Settings app")
    static let becameActive = UIApplication.didBecomeActiveNotification
    #endif
}

/// Bot Settings › Profile: this bot's notifications, on every device.
struct BotNotificationsGroup: View {
    var bot: Bot
    @AppStorage(NotificationPrefs.key) private var prefs = NotificationPrefs()
    @Environment(AcornStore.self) private var store

    var body: some View {
        SettingsGroup(String(localized: "Notifications"), footer: prefs.enabled ? String(localized: "Applies at once, on all your devices.") : String(localized: "Notifications are off for all bots in Settings › Notifications.")) {
            SettingsRow(title: String(localized: "Notifications"), subtitle: String(localized: "Tell me when \(bot.name) needs me or has news.")) {
                Toggle("Notifications", isOn: Binding(get: { !store.isMuted(bot.id) }, set: { on in
                    Task { do { try await store.setMuted(bot.id, !on) } catch { store.report(error) } }
                }))
                    .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                    .accessibilityIdentifier("bot.notifications")
            }
            BotOwnNote(what: .notifications, bot: bot)
        }
    }
}
