import SwiftUI

/// Settings › Server: the server this app uses, its updates, and the ways to
/// another one.
struct ServerSettings: View {
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @State private var confirmSignOut = false
    /// Why the sign-in could not be taken out.
    @State private var error: AcornError?

    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            SettingsGroup {
                SettingsRow(icon: "server.rack", title: store.serverInfo?.name ?? store.account.serverName, subtitle: ServerAddress.display(store.addressInUse ?? store.account.serverURL)) {
                    ServerStatusBadge()
                }
            }
            if store.maySetUp { ServerUpdateGroup() }
            SettingsGroup {
                if store.maySetUp {
                    SettingsPageLink(section: .limits)
                    RowDivider()
                }
                // The addresses are kept on this device: every device has them.
                SettingsPageLink(section: .addresses, value: store.allAddresses.count.formatted())
                if store.maySetUp {
                    RowDivider()
                    SettingsPageLink(section: .troubleshooting)
                }
            }
            if app.accounts.count > 1 { OtherServersGroup() }
            HStack {
                Button("Add Another Server…") {
                    app.onboarding = OnboardingModel()
                    app.onboarding.step = .connect
                    app.isOnboarding = true
                }
                .buttonStyle(.acornSecondary(small: true))
                .settingsMark(String(localized: "Add Another Server…"))
                Spacer()
                Button("Sign Out…") { confirmSignOut = true }
                    .buttonStyle(.acornSecondary(small: true, tint: AcornColor.rust))
                    .settingsMark(String(localized: "Sign Out…"))
                    .confirmationDialog("Sign out of \(store.account.serverName)?", isPresented: $confirmSignOut, titleVisibility: .visible) {
                        Button("Sign Out", role: .destructive) {
                            do { try app.signOut(store.account) } catch { self.error = AcornError.from(error) }
                        }
                    } message: {
                        Text("Removes this server from this device. Your bots keep running.")
                    }
            }
            if let error { ErrorMessageView(error) }
        }
    }
}

/// Settings › Server › Troubleshooting: is the server well, and what to send
/// when it is not.
struct TroubleshootingSettings: View {
    @Environment(AcornStore.self) private var store

    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            ServerCheckGroup()
            DiagnosticsGroup()
            // Not known while the server is away.
            if let info = store.serverInfo, !info.hostname.isEmpty {
                SettingsGroup(String(localized: "Details")) {
                    fact(String(localized: "Version"), info.version)
                    RowDivider()
                    fact(String(localized: "Host"), "\(info.hostname) · \(info.os)/\(info.arch)")
                    RowDivider()
                    fact(String(localized: "Uptime"), Duration.seconds(info.uptimeSeconds).formatted(.units(allowed: [.days, .hours, .minutes], width: .abbreviated, maximumUnitCount: 2)))
                }
            }
        }
    }

    private func fact(_ title: String, _ value: String) -> some View {
        SettingsRow(title: title) {
            Text(value).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).textSelection(.enabled).multilineTextAlignment(.trailing)
        }
    }
}

private struct OtherServersGroup: View {
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @State private var forgetting: ServerAccount?
    /// Why a sign-in could not be taken out.
    @State private var error: AcornError?

    var body: some View {
        SettingsGroup(String(localized: "Other servers")) {
            ForEach(app.accounts.filter { $0.id != store.account.id }) { a in
                SettingsRow(icon: "server.rack", title: a.serverName, subtitle: ServerAddress.display(a.serverURL)) {
                    HStack(spacing: 6) {
                        Button("Forget…", role: .destructive) { forgetting = a }
                            .buttonStyle(.acornSecondary(small: true))
                            .accessibilityLabel("Forget \(a.serverName)")
                            .confirmationDialog("Forget \(a.serverName)?", isPresented: $forgetting.holds(a), titleVisibility: .visible) {
                                Button("Forget", role: .destructive) {
                                    do { try app.signOut(a); error = nil } catch { self.error = AcornError.from(error) }
                                }
                            } message: {
                                Text("Disconnects this device from this server. Your bots keep running, and you can pair again anytime.")
                            }
                        Button("Switch") { app.activate(a) }.buttonStyle(.acornSecondary(small: true))
                    }
                    .lineLimit(1).fixedSize()
                }
            }
            if let error { ErrorMessageView(error).groupRow(vertical: 12) }
        }
    }
}

struct ServerStatusBadge: View {
    @Environment(AcornStore.self) private var store

    var body: some View {
        let connected = store.streamState == .connected
        Chip(connected ? String(localized: "Live") : String(localized: "Offline"), tint: connected ? AcornColor.moss : AcornColor.rust)
    }
}
