import SwiftUI

/// Settings › Connections: how much mail the server keeps, and the sign-in at
/// Microsoft. Only once there is an account, or for somebody who needs it.
struct MailOptionsGroup: View {
    var setUp: () -> Void
    @Environment(AcornStore.self) private var store
    @State private var error: AcornError?

    var body: some View {
        if let mail = store.mail {
            VStack(alignment: .leading, spacing: 8) {
                SettingsGroup(String(localized: "Mail options"), footer: String(localized: "A search in the kept mail is fast. Older mail is still found, but slower.")) {
                    SettingsRow(icon: "tray.full", iconTint: AcornColor.sky, title: String(localized: "Mail kept on the server"), subtitle: String(localized: "Not in backups: Acorn loads it again.")) {
                        PopUpPicker(String(localized: "Mail kept on the server"), selection: Binding(get: { mail.keepDays }, set: { days in
                            save { try await store.setMailSettings(keepDays: days) }
                        })) {
                            ForEach(choices(mail), id: \.self) { Text($0 == 365 ? "1 year" : "\($0) days").tag($0) }
                        }
                        .labelsHidden().fixedSize()
                    }
                    if let m = mail.microsoft {
                        RowDivider(inset: 52)
                        SettingsRow(icon: "building.2", iconTint: m.ready ? AcornColor.moss : AcornColor.inkSecondary, title: String(localized: "Sign-in at Microsoft"),
                                    subtitle: m.ready ? String(localized: "Ready for Outlook and Microsoft 365 addresses.")
                                        : String(localized: "Only for Outlook and Microsoft 365: they need an app ID that you make once.")) {
                            if !m.fixed {
                                Button(m.ready ? "Change…" : "Set Up…", action: setUp).buttonStyle(.acornSecondary(small: true)).keepsOneLine()
                                    .accessibilityLabel(m.ready ? "Change the app ID for Microsoft" : "Set up the sign-in at Microsoft")
                            }
                        }
                    }
                }
                if let error { ErrorMessageView(error) }
            }
        }
    }

    private func choices(_ mail: MailOverview) -> [Int] {
        mail.keepChoices.contains(mail.keepDays) ? mail.keepChoices : (mail.keepChoices + [mail.keepDays]).sorted()
    }

    private func save(_ work: @escaping () async throws -> Void) {
        Task { do { try await work(); error = nil } catch { self.error = AcornError.from(error) } }
    }
}

extension MailState {
    var tint: Color {
        switch self {
        case .ok: AcornColor.moss
        case .connecting, .syncing: AcornColor.sky
        case .signIn: AcornColor.rust
        case .offline: AcornColor.amber
        }
    }

    var symbol: String {
        switch self {
        case .ok: "envelope"
        case .connecting, .syncing: "arrow.triangle.2.circlepath"
        case .signIn: "person.badge.key"
        case .offline: "wifi.exclamationmark"
        }
    }
}

extension AppModel {
    /// Opens Settings › Connections with the sheet for a new account.
    func addMailAccount() {
        addsMailAccount = true
        openSettings(.init(.connections))
    }
}

/// The app ID that Microsoft wants from every program that reads mail.
struct MailMicrosoftSheet: View {
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var clientId = ""
    @State private var tenant = ""
    @State private var saving = false
    @State private var error: AcornError?

    private static let page = URL(string: "https://entra.microsoft.com/#view/Microsoft_AAD_RegisteredApps/ApplicationsListBlade")!

    private var redirect: String { store.mail?.microsoft?.redirect ?? "http://localhost/oauth/callback" }
    private var trimmed: String { clientId.trimmingCharacters(in: .whitespacesAndNewlines) }
    private var trimmedTenant: String { tenant.trimmingCharacters(in: .whitespacesAndNewlines) }
    private var changed: Bool { trimmed != (store.mail?.microsoft?.clientId ?? "") || trimmedTenant != (store.mail?.microsoft?.tenant ?? "") }

    var body: some View {
        SheetScaffold(String(localized: "Sign-in at Microsoft"), size: CGSize(width: 520, height: 560),
                      confirm: SheetConfirm(saving ? String(localized: "Saving…") : String(localized: "Save"), disabled: saving || !changed, action: save)) {
            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    Text("Microsoft wants to know which program reads the mail. So Acorn needs an app ID of your own. It is free, and one ID is enough for all your addresses.")
                        .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                    if let error { ErrorMessageView(error) }
                    NumberedSteps([
                        String(localized: "Open the app registrations at Microsoft and choose **New registration**."),
                        String(localized: "Name it **Acorn**. For the account types, choose **this organizational directory only** when you need it only at work. Choose **any organizational directory and personal Microsoft accounts** for Outlook.com too."),
                        String(localized: "Under **Redirect URI** choose **Public client (mobile & desktop)** and enter the address below. Then choose **Register**."),
                        String(localized: "Copy the **Application (client) ID** and paste it here. For one organization, copy the **Directory (tenant) ID** too."),
                    ])
                    SettingsGroup {
                        HStack(spacing: Space.m) {
                            VStack(alignment: .leading, spacing: 2) {
                                Text("Redirect URI").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                                Text(redirect).font(.acornMono).foregroundStyle(AcornColor.ink).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
                            }
                            Spacer(minLength: Space.s)
                            CopyButton(text: redirect)
                        }
                        .padding(Space.m)
                        RowDivider()
                        idField(String(localized: "App ID"), $clientId, prompt: "1a2b3c4d-1111-2222-3333-444455556666")
                        RowDivider()
                        idField(String(localized: "Tenant ID"), $tenant, prompt: String(localized: "Empty for every account"))
                    }
                    Link("Open the app registrations", destination: Self.page).font(.acornCallout).foregroundStyle(AcornColor.accent)
                    Text("At work, an administrator usually has to approve Acorn once. You get a link for them when you add the address. The two IDs are not secret.")
                        .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).fixedSize(horizontal: false, vertical: true)
                }
                .padding(20)
            }
            .disabled(saving)
        }
        .onAppear { (clientId, tenant) = (store.mail?.microsoft?.clientId ?? "", store.mail?.microsoft?.tenant ?? "") }
    }

    private func idField(_ title: String, _ text: Binding<String>, prompt: String) -> some View {
        LabeledField(title) {
            TextField(title, text: text, prompt: Text(prompt))
                .labelsHidden().textFieldStyle(.plain).font(.acornMono).autocorrectionDisabled()
                #if os(iOS)
                .textInputAutocapitalization(.never)
                #endif
        }
    }

    private func save() {
        saving = true
        Task {
            do {
                try await store.setMailSettings(microsoftClientId: trimmed, microsoftTenant: trimmedTenant)
                Haptics.success()
                dismiss()
            } catch {
                withAnimation(Motion.quick) { self.error = AcornError.from(error) }
                Haptics.error()
            }
            saving = false
        }
    }
}
