import SwiftUI

/// The pages of Settings.
public enum SettingsSection: String, CaseIterable, Identifiable, Hashable, Sendable {
    case overview, access, connections, secrets, agents, rules
    case meetings, voice, channels, thisMac
    case appearance, notifications, ntfy, shortcuts, appLock
    case server, phone, limits, backup, deleted, about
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
        case .phone, .limits: .server
        case .deleted: .backup
        case .ntfy: .notifications
        default: nil
        }
    }

    public var title: String { name.text }

    /// The title before it is translated. Its key is English in every language.
    public var name: LocalizedStringResource {
        switch self {
        case .overview: "Overview"
        case .access: "Access"
        case .connections: "Connections"
        case .secrets: "Secrets"
        case .agents: "Brains"
        case .rules: "Approvals"
        case .meetings: "Meetings"
        case .voice: "Voice"
        case .channels: "Channels"
        case .thisMac: "Computer Use"
        case .appearance: "Appearance"
        case .notifications: "Notifications"
        case .ntfy: "ntfy"
        case .shortcuts: "Shortcuts"
        case .appLock: "App Lock"
        case .server: "Server & Devices"
        case .phone: "iPhone"
        case .limits: "Limits"
        case .backup: "Backup & Storage"
        case .deleted: "Deleted"
        case .about: "About"
        }
    }

    /// One sentence under the title: what this page is for.
    public var purpose: String {
        switch self {
        case .overview: String(localized: "What is on, for whom, and what needs you.")
        case .access: String(localized: "What each bot may use.")
        case .connections: String(localized: "Everything outside Acorn that your bots can work with.")
        case .secrets: String(localized: "Keys and passwords that bots use by name. No model ever sees the value.")
        case .agents: String(localized: "The models your bots think with, and how you pay for them.")
        case .rules: String(localized: "When a bot asks you first. Each bot also has its own level.")
        case .meetings: String(localized: "A bot joins your calls, writes them down, and makes the notes.")
        case .voice: String(localized: "Talk to your bots, dictate, and let them read to you.")
        case .channels: String(localized: "Talk to a bot from Telegram or Slack, or let it answer the mail sent to it.")
        case .thisMac: String(localized: "Let bots see this screen, click and type. You can stop them at any time.")
        case .appearance: String(localized: "How Acorn looks, and how much a chat shows.")
        case .notifications: String(localized: "What Acorn tells you, and how.")
        case .ntfy: String(localized: "Your server tells you the news through the free ntfy app.")
        case .shortcuts: String(localized: "Every key, and the one that works in all apps.")
        case .appLock: String(localized: "Acorn asks who you are before it shows your chats.")
        case .server: String(localized: "Where your bots live, and the devices that can reach them.")
        case .phone: String(localized: "Put Acorn on your iPhone. It is not in the App Store; a free Apple account is enough.")
        case .limits: String(localized: "How much of the server one bot can take, so that it never stops the others.")
        case .backup: String(localized: "Copies of everything, and the room on the server.")
        case .deleted: String(localized: "Deleted things stay here for 30 days. A bot comes back with its chat, routines, memory and files.")
        case .about: ""
        }
    }

    /// The settings of the page count for this device only.
    public var isLocal: Bool {
        switch self {
        case .appearance, .notifications, .shortcuts, .appLock, .thisMac: true
        default: false
        }
    }

    /// The colour of the section's icon tile.
    var tint: Color {
        switch self {
        case .overview, .about: AcornColor.accent
        case .agents, .connections, .meetings: AcornColor.plum
        case .voice, .notifications, .ntfy: AcornColor.rust
        case .channels, .appearance, .limits: AcornColor.sky
        case .secrets: AcornColor.amber
        case .access, .rules, .appLock, .phone, .backup: AcornColor.moss
        case .server, .thisMac, .shortcuts, .deleted: AcornColor.inkSecondary
        }
    }

    public var symbol: String {
        switch self {
        case .overview: "square.grid.2x2"
        case .access: "person.badge.key"
        case .server: "server.rack"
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
        case .backup: "externaldrive.badge.timemachine"
        case .deleted: "trash"
        case .about: "info.circle"
        }
    }
}
