import SwiftUI

/// Settings › Server & Devices.
struct ServerSettings: View {
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @State private var confirmSignOut = false
    /// Why the sign-in could not be taken out.
    @State private var error: AcornError?

    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            if store.maySetUp, let disk = store.disk, disk.level != .ok { LowDiskCard(disk: disk) }
            server
            ServerAddressGroup()
            if store.maySetUp {
                ServerUpdateGroup()
                ServerCheckGroup()
                DiagnosticsGroup()
            }
            ThisDeviceRightsGroup()
            if store.maySetUp { PairDeviceGroup() }
            #if os(macOS)
            if store.maySetUp { SettingsGroup { SettingsPageLink(section: .phone) } }
            #endif
            if store.maySetUp { SettingsGroup { SettingsPageLink(section: .limits) } }
            DevicesGroup()
            IdleDevicesGroup()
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
                        Text("This device forgets the server. Your bots keep running.")
                    }
            }
            if let error { ErrorMessageView(error) }
        }
        .task {
            await store.refreshDevices()
            guard store.maySetUp else { return }
            try? await store.refreshBackups()
        }
    }

    private var server: some View {
        SettingsGroup(String(localized: "Server")) {
            SettingsRow(icon: "server.rack", title: store.serverInfo?.name ?? store.account.serverName, subtitle: ServerAddress.display(store.addressInUse ?? store.account.serverURL)) {
                ServerStatusBadge()
            }
            if let info = store.serverInfo {
                RowDivider(inset: 52)
                SettingsRow(title: String(localized: "Version"), subtitle: nil) { fact(info.version) }
                // Not known while the server is away.
                if !info.hostname.isEmpty {
                    RowDivider()
                    SettingsRow(title: String(localized: "Host"), subtitle: nil) { fact("\(info.hostname) · \(info.os)/\(info.arch)") }
                    RowDivider()
                    SettingsRow(title: String(localized: "Up for"), subtitle: nil) {
                        fact(Duration.seconds(info.uptimeSeconds).formatted(.units(allowed: [.days, .hours, .minutes], width: .abbreviated, maximumUnitCount: 2)))
                    }
                }
            }
            if store.maySetUp, let disk = store.disk {
                RowDivider()
                Button { app.openSettings(.init(.backup, group: String(localized: "Disk of the server"))) } label: {
                    SettingsRow(title: String(localized: "Disk"), subtitle: nil) {
                        HStack(spacing: 6) {
                            fact(String(localized: "\(BackupSettingsView.size(disk.free)) free"), tint: disk.level == .ok ? AcornColor.inkSecondary : AcornColor.rust)
                            RowChevron()
                        }
                    }
                }
                .buttonStyle(.acornRow)
                .accessibilityHint("Opens Backup & Storage")
            }
        }
    }

    private func fact(_ text: String, tint: Color = AcornColor.inkSecondary) -> some View {
        Text(text).font(.acornCallout).foregroundStyle(tint)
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
                                Text("This device stops connecting to it. Bots on that server keep running; you can add it again with a pairing code.")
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
