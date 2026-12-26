import SwiftUI

struct AboutView: View {
    @Environment(AcornStore.self) private var store

    var body: some View {
        VStack(spacing: 12) {
            AcornAppIcon(style: .macOS, choice: AppIconSetting.shared.current).frame(width: 110, height: 110)
            Text("Acorn").font(.acornDisplay(28))
            Text("Version \(DeviceFacts.appVersion) (\(DeviceFacts.build))")
                .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
            Text("A self-hosted home for persistent AI bots.\nYour server, your bots, any brain.")
                .font(.acornBody).foregroundStyle(AcornColor.inkSecondary).multilineTextAlignment(.center)
            Text("Free software under the AGPL. [Source code](\(AcornRelease.source.absoluteString)) · [Licenses](\(AcornRelease.source.appendingPathComponent("blob/main/THIRD-PARTY.txt").absoluteString))")
                .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).tint(AcornColor.accent).multilineTextAlignment(.center)
            HelpAcornGroup().padding(.top, Space.l)
            #if os(macOS)
            AppUpdateGroup().padding(.top, Space.s)
            #endif
            if store.maySetUp { PriceRefreshGroup().padding(.top, Space.s) }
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
            SettingsGroup(String(localized: "New versions")) {
                let new = update.newer(than: DeviceFacts.appVersion)
                SettingsRow(icon: "arrow.down.circle", title: new.map { String(localized: "Acorn \($0) is there") } ?? String(localized: "Update"),
                            subtitle: new == nil ? (update.latest == nil ? nil : String(localized: "This is the newest version.")) : String(localized: "Acorn starts again by itself.")) {
                    if new != nil {
                        Button(update.isInstalling ? "Installing…" : "Update Now") { Task { await update.install() } }
                            .buttonStyle(.acornSecondary(small: true)).disabled(update.isInstalling)
                    } else {
                        Button(update.isLooking ? "Looking…" : "Look Now") { Task { await update.look() } }
                            .buttonStyle(.acornSecondary(small: true)).disabled(update.isLooking)
                    }
                }
                RowDivider(inset: 52)
                SettingsRow(icon: "clock", title: String(localized: "Look for new versions"), subtitle: String(localized: "Every hour. Asks the download page for its version number, and sends nothing about you.")) {
                    Toggle("Look for new versions", isOn: $looks).labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                }
            }
            if let error = update.error { ErrorMessageView(error) }
        }
        .multilineTextAlignment(.leading)
    }
}
#endif
