import SwiftUI

struct SettingsHero: View {
    var section: SettingsSection
    static let height: CGFloat = 96

    var body: some View {
        if let purpose = section.purpose {
            VStack(spacing: 4) {
                IconTile(symbol: section.symbol, tint: section.tint, size: 52).padding(.bottom, 8)
                Text(section.title).font(.acornTitle).foregroundStyle(AcornColor.ink).accessibilityAddTraits(.isHeader)
                Text(purpose).font(.acornBody).foregroundStyle(AcornColor.inkSecondary)
                    .multilineTextAlignment(.center).fixedSize(horizontal: false, vertical: true)
            }
            .frame(maxWidth: .infinity)
        }
    }
}

struct SettingsTroubleDot: View {
    var body: some View {
        Circle().fill(AcornColor.rust).frame(width: 7, height: 7).accessibilityLabel("Needs attention")
    }
}

struct SettingsPageLink: View {
    var section: SettingsSection
    var value: String?
    @Environment(AppModel.self) private var app

    var body: some View {
        Button { app.openSettings(.init(section)) } label: {
            SettingsRow(title: section.title) {
                HStack(spacing: 6) {
                    if let value { Text(value).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary) }
                    RowChevron()
                }
            }
        }
        .buttonStyle(.acornRow)
        .accessibilityIdentifier("settings.page.\(section.rawValue)")
    }
}

public struct SettingsSectionView: View {
    public var section: SettingsSection
    public init(_ section: SettingsSection) { self.section = section }

    public var body: some View {
        switch section {
        case .general: GeneralSettings()
        case .server: ServerSettings()
        case .addresses: ServerAddressSettings()
        case .troubleshooting: TroubleshootingSettings()
        case .devices: DeviceSettingsView()
        case .agents: AgentsAndKeysView()
        case .voice: FeatureSettings(feature: .voice) { VoiceSettingsView() }
        case .features: FeaturesView()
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
        case .storage: StorageSettings()
        case .deleted: DeletedView()
        case .about: AboutView()
        }
    }
}

struct ThisMacSettings: View {
    @Environment(\.computerSettingsView) private var computerSettingsView

    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            if let computerSettingsView { computerSettingsView() }
            AccessPicker(item: .ability(.computer))
        }
    }
}
