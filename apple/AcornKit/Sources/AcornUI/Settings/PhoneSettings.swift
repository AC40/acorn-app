#if os(macOS)
import AcornKit
import AppKit
import SwiftUI
import UniformTypeIdentifiers

/// Settings › iPhone on the Mac: puts Acorn on the user's own iPhone.
public struct PhoneSettings: View {
    @Environment(AcornStore.self) private var store
    private let given: PhoneSetup?
    @State private var saveError: AcornError?

    public init(_ setup: PhoneSetup? = nil) { given = setup }
    private var setup: PhoneSetup { given ?? .shared }

    public var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            Text("Acorn is not in the App Store. This Mac can put it on your iPhone, signed with your own Apple account. A free account is enough.")
                .font(.acornBody).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
            if let installed = setup.installed { onPhone(installed) }
            needs
            install
            withoutXcode
        }
        .task { await setup.watch() }
    }

    // MARK: What it needs

    private var needs: some View {
        SettingsGroup("What it needs") {
            xcodeRow
            RowDivider(inset: 52)
            accountRow
            RowDivider(inset: 52)
            phoneRow
            if let phone = setup.phone, phone.paired {
                RowDivider(inset: 52)
                SettingsRow(icon: "hammer", title: "Developer Mode",
                            subtitle: phone.developerMode ? nil : "On the iPhone: Settings › Privacy & Security › Developer Mode, at the end of the page. The iPhone restarts once.") {
                    if phone.developerMode { Done() } else { Waiting() }
                }
            }
        }
    }

    @ViewBuilder private var xcodeRow: some View {
        switch setup.xcode {
        case nil:
            SettingsRow(icon: "wrench.and.screwdriver", title: "Xcode", subtitle: "Looking…") { Waiting() }
        case .missing:
            SettingsRow(icon: "wrench.and.screwdriver", title: "Xcode", subtitle: "Apple’s free program that signs apps. The download is large, so take some time for it.") {
                Button("Get Xcode") { open("macappstore://apps.apple.com/app/id497799835") }.buttonStyle(.acornSecondary(small: true))
            }
        case .needsOpening:
            SettingsRow(icon: "wrench.and.screwdriver", title: "Xcode", subtitle: "Open it once. Accept the license, and choose iOS when it asks what to install.") {
                Button("Open Xcode") { openXcode() }.buttonStyle(.acornSecondary(small: true))
            }
        case .ready(let version):
            SettingsRow(icon: "wrench.and.screwdriver", title: "Xcode", subtitle: "Version \(version)") { Done() }
        }
    }

    @ViewBuilder private var accountRow: some View {
        if let team = setup.team {
            SettingsRow(icon: "person.crop.circle", title: "Apple account", subtitle: team.isFree ? "\(team.name) · free" : team.name) {
                if setup.teams.count > 1 {
                    PopUpPicker("Apple account", selection: Binding(get: { team.id }, set: { setup.teamId = $0 })) {
                        ForEach(setup.teams) { Text($0.isFree ? "\($0.name) (free)" : $0.name).tag($0.id) }
                    }
                    .fixedSize()
                } else { Done() }
            }
        } else {
            SettingsRow(icon: "person.crop.circle", title: "Apple account", subtitle: "In Xcode, open Settings › Accounts, press + and sign in. Acorn never sees your password.") {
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
            SettingsRow(icon: "iphone", title: "iPhone", subtitle: "Connect it with a cable, unlock it, and tap Trust.") { Waiting() }
        }
    }

    private func phoneState(_ phone: ApplePhone) -> String {
        if !phone.paired { return "Unlock it and tap Trust." }
        if !phone.reachable { return "Out of reach. Unlock it, and connect it with a cable or bring it into the same Wi-Fi." }
        return "\(phone.model) · iOS \(phone.system)"
    }

    private var hasXcode: Bool { if case .missing? = setup.xcode { false } else { setup.xcode != nil } }

    // MARK: Install

    private var install: some View {
        VStack(alignment: .leading, spacing: Space.m) {
            if let error = setup.error { ErrorMessageView(error) }
            HStack(spacing: Space.m) {
                Button { Task { await setup.install() } } label: {
                    HStack(spacing: 8) {
                        if setup.step != nil { ProgressView().controlSize(.small).tint(AcornColor.onAccent) }
                        Text(setup.step.map(Self.words) ?? (setup.installed == nil ? "Install Acorn on iPhone" : "Install Again")).fixedSize()
                    }
                }
                .buttonStyle(.acornPrimary)
                .disabled(!setup.isReady || setup.isBusy)
                .accessibilityIdentifier("phone.install")
                if setup.step != nil {
                    Text("This takes a minute. Keep the iPhone unlocked.").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                }
            }
        }
        .settingsMark("Install Acorn on iPhone")
    }

    static func words(_ step: PhoneInstaller.Step) -> String {
        switch step {
        case .unpacking: "Preparing…"
        case .profile(let n, let all): "Getting signature \(n) of \(all)…"
        case .signing: "Signing…"
        case .installing: "Installing…"
        }
    }

    // MARK: Installed

    private func onPhone(_ i: PhoneInstall) -> some View {
        SettingsGroup("On \(i.phone.name)", footer: i.team.isFree
            ? "Apple ends the signature of a free account after some days. Then Acorn does not start on the iPhone, and nothing is lost: install it again. This Mac does it in time by itself while Acorn runs here and the iPhone is in the same network."
            : nil) {
            if !i.opened {
                SettingsRow(icon: "hand.tap", title: "Trust your account on the iPhone",
                            subtitle: "On the iPhone: Settings › General › VPN & Device Management › your Apple account › Trust. Then open Acorn from here; it connects to this server by itself.") {
                    openButton
                }
            } else {
                SettingsRow(icon: "iphone", iconTint: AcornColor.moss, title: "Acorn \(i.version)", subtitle: until(i)) { openButton }
            }
            RowDivider(inset: 52)
            SettingsRow(icon: "arrow.triangle.2.circlepath", title: "Keep it working", subtitle: "Sign it again before it ends, and install new versions") {
                Toggle("Keep it working", isOn: Binding(get: { i.keepsFresh }, set: { setup.setKeepsFresh($0) })).labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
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
        i.expires < .now ? "Ended on \(i.expires.formatted(date: .long, time: .omitted)). Install it again."
            : "Works until \(i.expires.formatted(date: .long, time: .omitted))"
    }

    // MARK: Without Xcode

    private var withoutXcode: some View {
        SettingsGroup("Without Xcode", footer: "Free programs such as AltStore and Sideloadly put this file on an iPhone. They ask for your Apple account themselves. [How it works](\(AcornRelease.guides.appendingPathComponent("IPHONE.md").absoluteString))") {
            SettingsRow(icon: "doc.zipper", title: "The iPhone app as a file", subtitle: "Acorn-iOS.ipa") {
                Button("Save…") { saveFile() }.buttonStyle(.acornSecondary(small: true))
            }
            if let saveError { ErrorMessageView(saveError).padding(Space.m) }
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
                if FileManager.default.fileExists(atPath: to.path) { try FileManager.default.removeItem(at: to) } // the panel asked
                try FileManager.default.copyItem(at: from, to: to)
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
