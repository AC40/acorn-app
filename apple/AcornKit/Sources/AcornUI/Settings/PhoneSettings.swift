#if os(macOS)
import AcornKit
import AppKit
import SwiftUI
import UniformTypeIdentifiers

public struct PhoneSettings: View {
    @Environment(AcornStore.self) private var store
    private let given: PhoneSetup?
    @State private var saveError: AcornError?

    public init(_ setup: PhoneSetup? = nil) { given = setup }
    private var setup: PhoneSetup { given ?? .shared }

    public var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            if let installed = setup.installed { onPhone(installed) }
            needs
            install
            withoutXcode
        }
        .task { await setup.watch() }
    }

    private var needs: some View {
        SettingsGroup(String(localized: "Requirements")) {
            xcodeRow
            RowDivider(inset: 52)
            accountRow
            RowDivider(inset: 52)
            phoneRow
            if let phone = setup.phone, phone.paired {
                RowDivider(inset: 52)
                SettingsRow(icon: "hammer", title: String(localized: "Developer Mode"),
                            subtitle: phone.developerMode ? nil : String(localized: "On iPhone: Settings › Privacy & Security › Developer Mode (at the bottom). Requires a restart.")) {
                    if phone.developerMode { Done() } else { Waiting() }
                }
            }
        }
    }

    @ViewBuilder private var xcodeRow: some View {
        switch setup.xcode {
        case nil:
            SettingsRow(icon: "wrench.and.screwdriver", title: String(localized: "Xcode"), subtitle: String(localized: "Checking…")) { Waiting() }
        case .missing:
            SettingsRow(icon: "wrench.and.screwdriver", title: String(localized: "Xcode"), subtitle: String(localized: "Apple’s free tool for signing apps. Large download.")) {
                Button("Get Xcode") { open("macappstore://apps.apple.com/app/id497799835") }.buttonStyle(.acornSecondary(small: true))
            }
        case .needsOpening:
            SettingsRow(icon: "wrench.and.screwdriver", title: String(localized: "Xcode"), subtitle: String(localized: "Open once, accept the license, and select iOS when prompted.")) {
                Button("Open Xcode") { openXcode() }.buttonStyle(.acornSecondary(small: true))
            }
        case .ready(let version):
            SettingsRow(icon: "wrench.and.screwdriver", title: String(localized: "Xcode"), subtitle: String(localized: "Version \(version)")) { Done() }
        }
    }

    @ViewBuilder private var accountRow: some View {
        if let team = setup.team {
            SettingsRow(icon: "person.crop.circle", title: String(localized: "Apple account"), subtitle: team.isFree ? String(localized: "\(team.name) · free") : team.name) {
                if setup.teams.count > 1 {
                    PopUpPicker(String(localized: "Apple account"), selection: Binding(get: { team.id }, set: { setup.teamId = $0 })) {
                        ForEach(setup.teams) { Text($0.isFree ? String(localized: "\($0.name) (free)") : $0.name).tag($0.id) }
                    }
                    .fixedSize()
                } else { Done() }
            }
        } else {
            SettingsRow(icon: "person.crop.circle", title: String(localized: "Apple account"), subtitle: setup.hasAccount
                ? String(localized: "Signed in, but Xcode has not loaded your team yet. Try this in Xcode: Settings › Apple Accounts › your account › your team › Manage Certificates.")
                : String(localized: "In Xcode: sign in under Settings › Apple Accounts. Acorn never sees your password.")) {
                Button("Open Xcode") { openXcode() }.buttonStyle(.acornSecondary(small: true)).disabled(!hasXcode)
            }
        }
    }

    @ViewBuilder private var phoneRow: some View {
        if let phone = setup.phone {
            SettingsRow(icon: "iphone", title: phone.name, subtitle: phoneState(phone)) {
                if setup.phones.count > 1 {
                    PopUpPicker("iPhone", selection: Binding(get: { phone.id }, set: { setup.phoneId = $0 })) {
                        ForEach(setup.phones) { Text($0.name).tag($0.id) }
                    }
                    .fixedSize()
                } else if phone.reachable { Done() } else { Waiting() }
            }
        } else {
            SettingsRow(icon: "iphone", title: "iPhone", subtitle: String(localized: "Connect it with a cable, unlock it, and tap Trust.")) { Waiting() }
        }
    }

    private func phoneState(_ phone: ApplePhone) -> String {
        if !phone.paired { return String(localized: "Unlock it and tap Trust.") }
        if !phone.reachable { return String(localized: "Unreachable. Unlock and connect via cable or the same Wi-Fi.") }
        return "\(phone.model) · iOS \(phone.system)"
    }

    private var hasXcode: Bool { if case .missing? = setup.xcode { false } else { setup.xcode != nil } }

    private var install: some View {
        VStack(alignment: .leading, spacing: Space.m) {
            if let error = setup.error { ErrorMessageView(error) }
            HStack(spacing: Space.m) {
                Button { Task { await setup.install() } } label: {
                    HStack(spacing: 8) {
                        if setup.step != nil { ProgressView().controlSize(.small).tint(AcornColor.onAccent) }
                        Text(setup.step.map(Self.words) ?? (setup.installed == nil ? String(localized: "Install Acorn on iPhone") : String(localized: "Install Again"))).fixedSize()
                    }
                }
                .buttonStyle(.acornPrimary)
                .disabled(!setup.isReady || setup.isBusy)
                .accessibilityIdentifier("phone.install")
                if setup.step != nil {
                    Text("Takes about a minute. Keep iPhone unlocked.").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                }
            }
        }
        .settingsMark(String(localized: "Install Acorn on iPhone"))
    }

    static func words(_ step: PhoneInstaller.Step) -> String {
        switch step {
        case .unpacking: String(localized: "Preparing…")
        case .profile(let n, let all): String(localized: "Signing profile \(n) of \(all)…")
        case .signing: String(localized: "Signing…")
        case .installing: String(localized: "Installing…")
        }
    }

    private func onPhone(_ i: PhoneInstall) -> some View {
        SettingsGroup(String(localized: "On \(i.phone.name)"), footer: i.team.isFree
            ? String(localized: "Free Apple signing expires after a few days. No data is lost, just reinstall. This Mac re-signs automatically while Acorn runs on the same network.")
            : nil) {
            if !i.opened {
                SettingsRow(icon: "hand.tap", title: String(localized: "Trust your account on the iPhone"),
                            subtitle: String(localized: "On iPhone: Settings › General › VPN & Device Management › your Apple account › Trust. Then open Acorn from here to connect automatically.")) {
                    openButton
                }
            } else {
                SettingsRow(icon: "iphone", iconTint: AcornColor.moss, title: String(localized: "Acorn \(i.version)"), subtitle: until(i)) { openButton }
            }
            RowDivider(inset: 52)
            SettingsRow(icon: "arrow.triangle.2.circlepath", title: String(localized: "Auto-renew and update"), subtitle: String(localized: "Re-signs before expiry and installs updates")) {
                Toggle("Auto-renew and update", isOn: Binding(get: { i.keepsFresh }, set: { setup.setKeepsFresh($0) })).labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
            }
        }
    }

    private var openButton: some View {
        Button { Task { await setup.open(with: store) } } label: {
            HStack(spacing: 6) {
                if setup.isOpening { ProgressView().controlSize(.small) }
                Text(setup.isOpening ? "Opening…" : "Open on iPhone")
            }
        }
        .buttonStyle(.acornSecondary(small: true)).disabled(setup.isBusy)
    }

    private func until(_ i: PhoneInstall) -> String {
        i.expires < .now ? String(localized: "Expired \(i.expires.formatted(date: .long, time: .omitted)). Reinstall to continue.")
            : String(localized: "Valid until \(i.expires.formatted(date: .long, time: .omitted))")
    }

    private var withoutXcode: some View {
        SettingsGroup(String(localized: "Without Xcode"), footer: String(localized: "Sideload with tools like AltStore or Sideloadly using your Apple account.")) {
            SettingsRow(icon: "doc.zipper", title: String(localized: "iOS app package"), subtitle: "Acorn-iOS.ipa") {
                Button("Save…") { saveFile() }.buttonStyle(.acornSecondary(small: true))
            }
            if let saveError { ErrorMessageView(saveError).padding(Space.m) }
            RowDivider()
            // A row of its own: in the wrapped note VoiceOver could get no place for the link.
            SettingsRow(icon: "book", title: String(localized: "How it works")) {
                Link("Open Guide", destination: AcornRelease.guides.appendingPathComponent("IPHONE.md")).buttonStyle(.acornSecondary(small: true))
            }
        }
    }

    private func saveFile() {
        saveError = nil
        let panel = NSSavePanel()
        panel.nameFieldStringValue = "Acorn-iOS.ipa"
        guard panel.runModal() == .OK, let to = panel.url else { return }
        Task {
            do {
                let from = try await setup.appFile()
                try await FileExport.put(from, at: to)
            } catch { saveError = AcornError.from(error) }
        }
    }

    private func open(_ address: String) { if let url = URL(string: address) { NSWorkspace.shared.open(url) } }
    private func openXcode() {
        guard let app = NSWorkspace.shared.urlForApplication(withBundleIdentifier: "com.apple.dt.Xcode") else { return }
        NSWorkspace.shared.openApplication(at: app, configuration: .init())
    }

    private struct Done: View {
        var body: some View {
            Image(systemName: "checkmark.circle.fill").font(.system(size: 17)).foregroundStyle(AcornColor.moss).accessibilityLabel("Ready")
        }
    }

    private struct Waiting: View {
        var body: some View {
            Image(systemName: "circle.dotted").font(.system(size: 17)).foregroundStyle(AcornColor.inkTertiary).accessibilityLabel("Not ready yet")
        }
    }
}
#endif
