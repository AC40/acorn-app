import SwiftUI
#if os(macOS)
import AppKit
#else
import UIKit
#endif

/// Settings › Notifications: what Acorn shows as system notifications while
/// it runs, the sound and the badge. Kept on this device.
struct NotificationSettings: View {
    @AppStorage(NotificationPrefs.key) private var prefs = NotificationPrefs()
    /// Missing in previews and MacShots (no app bundle to ask the system for).
    @Environment(NotificationAccess.self) private var access: NotificationAccess?

    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            SettingsGroup("Notifications") {
                SettingsRow(title: "Show notifications", subtitle: "While Acorn runs, it tells you when a bot needs you or has news.") {
                    toggle("Show notifications", $prefs.enabled, id: "enabled")
                }
                if prefs.enabled, let access, access.status == .denied || access.status == .notAsked {
                    RowDivider()
                    permissionRow(access)
                        .transition(.reveal)
                }
            }
            .animation(Motion.gentle(Motion.standard), value: access?.status)

            SettingsGroup("Notify me about") {
                SettingsRow(title: "Approvals and questions", subtitle: "A bot needs your OK or asks you something.") {
                    toggle("Approvals and questions", $prefs.approvals, id: "approvals")
                }
                RowDivider()
                SettingsRow(title: "Answers", subtitle: "A bot answered your message and you are not in its thread.") {
                    toggle("Answers", $prefs.answers, id: "answers")
                }
                RowDivider()
                SettingsRow(title: "Notes and routine results", subtitle: "A bot or a routine sends you a note.") {
                    toggle("Notes and routine results", $prefs.notes, id: "notes")
                }
                RowDivider()
                SettingsRow(title: "Errors", subtitle: "An error stops a bot.") {
                    toggle("Errors", $prefs.errors, id: "errors")
                }
                RowDivider()
                SettingsRow(title: "Play a sound") {
                    toggle("Play a sound", $prefs.sound, id: "sound")
                }
            }
            .disabled(!prefs.enabled)

            SettingsGroup(footer: "One bot can be quiet too: in its own settings, under Profile.") {
                SettingsRow(title: Self.badgeTitle, subtitle: "The number of open approvals and unread notes.") {
                    toggle(Self.badgeTitle, $prefs.badge, id: "badge")
                }
            }

            BotsWithOwn(what: .notifications)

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
        HStack(spacing: Space.m) {
            SymbolTile("bell.slash.fill", tint: AcornColor.amber)
            Text(access.status == .denied
                 ? "\(Self.system) blocks notifications from Acorn. Allow them in \(Self.settings)."
                 : "Acorn needs your permission to show notifications.")
                .font(.acornCallout).foregroundStyle(AcornColor.ink)
                .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: Space.s)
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
        .padding(.horizontal, 14).padding(.vertical, 12)
    }

    #if os(macOS)
    static let system = "macOS"
    static let badgeTitle = "Badge on the Dock icon"
    static let openTitle = "Open System Settings"
    static let settings = "System Settings"
    static let becameActive = NSApplication.didBecomeActiveNotification
    #else
    static let system = "iOS"
    static let badgeTitle = "Badge on the app icon"
    static let openTitle = "Open Settings"
    static let settings = "the Settings app"
    static let becameActive = UIApplication.didBecomeActiveNotification
    #endif
}

/// Bot Settings › Profile: this bot's notifications, on every device.
struct BotNotificationsGroup: View {
    var bot: Bot
    @AppStorage(NotificationPrefs.key) private var prefs = NotificationPrefs()
    @Environment(AcornStore.self) private var store

    var body: some View {
        SettingsGroup("Notifications", footer: prefs.enabled ? (store.supportsChatList ? "Applies at once, on all your devices." : "Applies at once, on this device only.") : "Notifications are off for all bots in Settings › Notifications.") {
            SettingsRow(title: "Notifications", subtitle: "Tell me when \(bot.name) needs me or has news.") {
                Toggle("Notifications", isOn: Binding(get: { store.supportsChatList ? !store.isMuted(bot.id) : !prefs.isMuted(bot.id) }, set: { on in
                    Task { do { try await store.setMuted(bot.id, !on) } catch { store.report(error) } }
                }))
                    .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                    .accessibilityIdentifier("bot.notifications")
            }
            BotOwnNote(what: .notifications, bot: bot)
        }
    }
}
