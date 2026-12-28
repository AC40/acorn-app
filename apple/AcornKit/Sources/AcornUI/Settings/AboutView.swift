import SwiftUI

struct AboutView: View {
    var body: some View {
        VStack(spacing: 12) {
            AcornAppIcon(style: .macOS, choice: AppIconSetting.shared.current).frame(width: 110, height: 110)
            Text("Acorn").font(.acornDisplay(28))
            Text("Version \(DeviceFacts.appVersion) (\(DeviceFacts.build))")
                .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
            Text("Free software under the AGPL. [Source code](\(AcornRelease.source.absoluteString)) · [Licenses](\(AcornRelease.source.appendingPathComponent("blob/main/THIRD-PARTY.txt").absoluteString))")
                .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).tint(AcornColor.accent).multilineTextAlignment(.center)
            #if os(macOS)
            AppUpdateGroup().padding(.top, Space.l)
            #endif
            HelpAcornGroup().padding(.top, Space.s)
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 24)
    }
}

#if os(macOS)
struct AppUpdateGroup: View {
    var update = AppUpdate.shared
    @AppStorage(AppUpdate.settingKey) private var looks = true

    var body: some View {
        VStack(alignment: .leading, spacing: Space.m) {
            SettingsGroup(String(localized: "Software update")) {
                let new = update.newer(than: DeviceFacts.appVersion)
                SettingsRow(title: new.map { String(localized: "Acorn \($0) is available") } ?? String(localized: "Acorn \(DeviceFacts.appVersion)"),
                            subtitle: new == nil ? (update.latest == nil ? nil : String(localized: "Up to date")) : update.isWaiting ? AppUpdate.waitingText : String(localized: "Acorn restarts automatically.")) {
                    if new != nil {
                        Button(update.isInstalling ? "Installing…" : "Update Now") { Task { await update.install() } }
                            .buttonStyle(.acornSecondary(small: true)).disabled(update.isInstalling)
                    } else {
                        Button(update.isLooking ? "Checking…" : "Check Now") { Task { await update.look() } }
                            .buttonStyle(.acornSecondary(small: true)).disabled(update.isLooking)
                    }
                }
                RowDivider()
                SettingsRow(title: String(localized: "Check automatically")) {
                    Toggle("Check automatically", isOn: $looks).labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                }
                RowDivider()
                NightliesOnThisMac(update: update)
            }
            if let error = update.error { ErrorMessageView(error) }
        }
        .multilineTextAlignment(.leading)
    }
}
#endif
