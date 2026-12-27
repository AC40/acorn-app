import SwiftUI

/// The pages of Settings, in the order of the list.
public enum SettingsSection: String, CaseIterable, Identifiable, Hashable, Sendable {
    case general, appearance, notifications, ntfy, shortcuts, appLock
    case agents, access, connections, secrets, rules
    case features, meetings, voice, channels, thisMac
    case server, addresses, limits, troubleshooting, devices, phone, backup, storage, deleted
    case about
    public var id: String { rawValue }

    public static var visible: [SettingsSection] {
        #if os(macOS)
        return allCases
        #else
        return allCases.filter { ![.thisMac, .phone, .shortcuts].contains($0) }
        #endif
    }

    /// The page this one is a part of. It has a row there, not in the list.
    public var parent: SettingsSection? {
        switch self {
        case .addresses, .limits, .troubleshooting: .server
        case .phone: .devices
        case .deleted: .storage
        case .ntfy: .notifications
        default: nil
        }
    }

    public var title: String { name.text }

    /// The title before it is translated. Its key is English in every language.
    public var name: LocalizedStringResource {
        switch self {
        case .general: "General"
        case .appearance: "Appearance"
        case .notifications: "Notifications"
        case .ntfy: "ntfy"
        case .shortcuts: "Shortcuts"
        case .appLock: "App Lock"
        case .agents: "Brains"
        case .access: "Access"
        case .connections: "Connections"
        case .secrets: "Secrets"
        case .rules: "Approvals"
        case .features: "Features"
        case .meetings: "Meetings"
        case .voice: "Voice"
        case .channels: "Channels"
        case .thisMac: "Computer Use"
        case .server: "Server"
        case .addresses: "Addresses"
        case .limits: "Bot Limits"
        case .troubleshooting: "Troubleshooting"
        case .devices: "Devices"
        case .phone: "Acorn for iPhone"
        case .backup: "Backups"
        case .storage: "Storage"
        case .deleted: "Recently Deleted"
        case .about: "About"
        }
    }

    /// What the page is for. Only where its name does not say it: the page then
    /// begins with its picture, its name and this line.
    public var purpose: String? {
        switch self {
        case .meetings: String(localized: "Bots join your calls and take notes.")
        case .voice: String(localized: "Call your bots, dictate, and have answers read aloud.")
        case .channels: String(localized: "Message your bots on Telegram, Slack, and email.")
        case .thisMac: String(localized: "Let bots see the screen, click and type on this Mac.")
        case .ntfy: String(localized: "Get notifications via the free ntfy app when Acorn is closed.")
        case .phone: String(localized: "Install Acorn on your iPhone with a free Apple account.")
        default: nil
        }
    }

    /// The page that a text of the server names ("Settings › Connections"). The server
    /// writes English, and an older one uses names from before.
    static func named(in text: String) -> SettingsSection? {
        let before: [(String, SettingsSection)] = [("Backup & Storage › Deleted", .deleted), ("Backup & Storage", .backup), ("Server & Devices", .server), ("Overview", .features)]
        if let old = before.first(where: { text.contains("Settings › " + $0.0) }) { return old.1 }
        return allCases.first { text.contains("Settings › \($0.name.key)") }
    }

    /// The colour of the section's icon tile.
    var tint: Color {
        switch self {
        case .about, .features: AcornColor.accent
        case .agents, .connections, .meetings: AcornColor.plum
        case .voice, .notifications, .ntfy: AcornColor.rust
        case .channels, .appearance, .limits, .addresses: AcornColor.sky
        case .secrets: AcornColor.amber
        case .access, .rules, .appLock, .phone, .backup: AcornColor.moss
        case .general, .server, .devices, .thisMac, .shortcuts, .storage, .deleted, .troubleshooting: AcornColor.inkSecondary
        }
    }

    public var symbol: String {
        switch self {
        case .general: "gearshape"
        case .features: "square.grid.2x2"
        case .access: "person.badge.key"
        case .server: "server.rack"
        case .addresses: "network"
        case .troubleshooting: "stethoscope"
        case .devices: "laptopcomputer.and.iphone"
        case .agents: "brain"
        case .voice: "waveform"
        case .connections: "puzzlepiece.extension"
        case .channels: "bubble.left.and.bubble.right"
        case .meetings: "person.wave.2"
        case .secrets: "key"
        case .rules: "checkmark.shield"
        case .notifications: "bell.badge"
        case .ntfy: "antenna.radiowaves.left.and.right"
        case .appLock: "lock"
        case .thisMac: "desktopcomputer"
        case .phone: "iphone"
        case .appearance: "paintpalette"
        case .shortcuts: "keyboard"
        case .limits: "gauge.with.needle"
        case .backup: "clock.arrow.circlepath"
        case .storage: "internaldrive"
        case .deleted: "trash"
        case .about: "info.circle"
        }
    }
}
