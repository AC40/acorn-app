import SwiftUI

/// What a page is for, and whether it counts only here.
struct SettingsPurpose: View {
    var section: SettingsSection

    var body: some View {
        if !section.purpose.isEmpty {
            Text(section.purpose + (section.isLocal ? " " + String(localized: "Only on this \(AuthKind.device).") : ""))
                .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
        }
    }
}

/// The row on a page that opens the page under it.
struct SettingsPageLink: View {
    var section: SettingsSection
    @Environment(AppModel.self) private var app

    var body: some View {
        Button { app.openSettings(.init(section)) } label: {
            SettingsRow(icon: section.symbol, iconTint: section.tint, title: section.title, subtitle: section.purpose) { RowChevron() }
        }
        .buttonStyle(.acornRow)
        .accessibilityIdentifier("settings.page.\(section.rawValue)")
    }
}

/// One settings section, shared by the Mac Settings window and iPhone.
public struct SettingsSectionView: View {
    public var section: SettingsSection
    public init(_ section: SettingsSection) { self.section = section }

    public var body: some View {
        switch section {
        case .server: ServerSettings()
        case .agents: AgentsAndKeysView()
        case .voice: FeatureSettings(feature: .voice) { VoiceSettingsView() }
        case .overview: OverviewView()
        case .access: AccessView()
        case .connections: ConnectionsPage()
        case .channels: FeatureSettings(feature: .channels) { ChannelsView() }
        case .meetings: FeatureSettings(feature: .meetings) { MeetingSettingsView() }
        case .secrets: SecretsView()
        case .rules: ApprovalSettingsView()
        case .notifications: NotificationSettings()
        case .ntfy: NtfySettingsView()
        case .appLock: AppLockSettingsView()
        case .thisMac: ThisMacSettings()
        case .phone:
            #if os(macOS)
            PhoneSettings()
            #else
            EmptyView()
            #endif
        case .appearance: AppearanceSettings()
        case .shortcuts:
            #if os(macOS)
            ShortcutsEditor(twoColumns: false)
            #else
            EmptyView()
            #endif
        case .limits: LimitSettingsView()
        case .backup: BackupSettingsView()
        case .deleted: DeletedView()
        case .about: AboutView()
        }
    }
}

/// Settings › Computer Use. The Mac app brings the switches of this Mac.
struct ThisMacSettings: View {
    @Environment(\.computerSettingsView) private var computerSettingsView

    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            if let computerSettingsView { computerSettingsView() }
            AccessPicker(item: .ability(.computer), title: String(localized: "Bots that may use a Mac"))
        }
    }
}
