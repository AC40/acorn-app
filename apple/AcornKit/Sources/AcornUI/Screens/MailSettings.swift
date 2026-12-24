import SwiftUI

/// Settings › Mail: the user's mail accounts, each entered once and used by
/// the triggers and by the bots the user chose.
struct MailSettings: View {
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @State private var adding = false
    @State private var editing: MailAccount?
    @State private var settingUp = false
    @State private var error: AcornError?

    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            Text("Add each address once. Bots you choose can search and read its mail, sort it and write for you. Nothing is sent before you have seen it.")
                .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
            if let error { ErrorMessageView(error) { Task { await load() } } }
            if let mail = store.mail {
                accounts(mail)
                copy(mail)
                if let m = mail.microsoft { microsoft(m) }
            } else if error == nil {
                HStack { Spacer(); ProgressView().controlSize(.small).accessibilityLabel("Loading"); Spacer() }.padding(.vertical, 24)
            }
        }
        .task { await load() }
        .onAppear(perform: takeRequest)
        .onChange(of: app.addsMailAccount, takeRequest)
        .sheet(isPresented: $adding) { MailAccountSheet() }
        .sheet(item: $editing) { MailAccountSheet(account: $0) }
        .sheet(isPresented: $settingUp) { MailMicrosoftSheet() }
    }

    private func load() async {
        do { try await store.refreshMail(); error = nil } catch {
            // The list stays as it was; the page says why it is not fresh.
            let e = AcornError.from(error)
            if e.code != "cancelled" { self.error = e }
        }
    }

    /// "Add Mail Account…" from the menu or the command palette.
    private func takeRequest() {
        guard app.addsMailAccount else { return }
        app.addsMailAccount = false
        adding = true
    }

    private func accounts(_ mail: MailOverview) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            SettingsGroup("Your mail accounts") {
                if mail.accounts.isEmpty {
                    VStack(alignment: .leading, spacing: 4) {
                        Text("No account yet").font(.acornHeadline).foregroundStyle(AcornColor.ink)
                        Text("iCloud, Gmail, Outlook, or any address your provider lets a mail program read. It takes about a minute.")
                            .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                    }
                    .padding(14)
                }
                ForEach(Array(mail.accounts.enumerated()), id: \.element.id) { i, a in
                    if i > 0 { RowDivider(inset: 52) }
                    Button { editing = a } label: { MailAccountRow(account: a) }.buttonStyle(.acornRow)
                }
            }
            .animation(Motion.gentle(Motion.standard), value: mail.accounts.map(\.id))
            Button { adding = true } label: { Label("Add Mail Account", systemImage: "plus") }
                .buttonStyle(.acornSecondary(small: true))
                .accessibilityIdentifier("mail.add")
        }
    }

    private func copy(_ mail: MailOverview) -> some View {
        SettingsGroup("Search", footer: "Your server keeps this mail, so that a search is fast in all accounts at once. Older mail is still found, but slower. The copy is not in backups: Acorn loads it again.") {
            SettingsRow(title: "Mail kept on the server", subtitle: nil) {
                PopUpPicker("Mail kept on the server", selection: Binding(get: { mail.keepDays }, set: { days in
                    save { try await store.setMailSettings(keepDays: days) }
                })) {
                    ForEach(choices(mail), id: \.self) { Text($0 == 365 ? "1 year" : "\($0) days").tag($0) }
                }
                .labelsHidden().fixedSize()
            }
        }
    }

    private func choices(_ mail: MailOverview) -> [Int] {
        mail.keepChoices.contains(mail.keepDays) ? mail.keepChoices : (mail.keepChoices + [mail.keepDays]).sorted()
    }

    private func microsoft(_ m: MailMicrosoft) -> some View {
        SettingsGroup("Outlook and Microsoft 365") {
            SettingsRow(icon: "building.2", iconTint: m.ready ? AcornColor.moss : AcornColor.inkSecondary, title: "Sign-in at Microsoft",
                        subtitle: m.ready ? "Ready. Add your address above and sign in in the browser."
                            : "Needs an app ID that you make once at Microsoft. Other providers work without it.") {
                if !m.fixed {
                    Button(m.ready ? "Change…" : "Set Up…") { settingUp = true }.buttonStyle(.acornSecondary(small: true))
                        .accessibilityLabel(m.ready ? "Change the app ID for Microsoft" : "Set up the sign-in at Microsoft")
                }
            }
        }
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

/// An account in the list: its state in words, and the bots that may use it.
struct MailAccountRow: View {
    var account: MailAccount
    @Environment(AcornStore.self) private var store

    var body: some View {
        let bots = store.bots.filter { account.botIds.contains($0.id) }
        HStack(spacing: Space.m) {
            IconTile(symbol: account.status.state.symbol, tint: account.status.state.tint)
            VStack(alignment: .leading, spacing: 2) {
                Text(account.title).font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink).lineLimit(1).truncationMode(.middle)
                if account.title != account.address {
                    Text(account.address).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1).truncationMode(.middle)
                }
                Text(account.statusLine).font(.acornCaption)
                    .foregroundStyle(account.status.state == .signIn ? AcornColor.rust : AcornColor.inkSecondary)
                    .fixedSize(horizontal: false, vertical: true).multilineTextAlignment(.leading)
                    .contentTransition(.opacity)
            }
            .animation(Motion.gentle(Motion.quick), value: account.status.state)
            Spacer(minLength: Space.s)
            if bots.isEmpty {
                Text("No bot").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
            } else {
                HStack(spacing: -6) {
                    ForEach(bots.prefix(4)) { BlobView(avatar: $0.avatar, animated: false).frame(width: 22, height: 22) }
                    if bots.count > 4 { Text("+\(bots.count - 4)").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).padding(.leading, 10) }
                }
            }
            RowChevron()
        }
        .padding(.horizontal, Space.m).padding(.vertical, Space.s + 2)
        .contentShape(Rectangle())
        .accessibilityElement(children: .ignore)
        .accessibilityLabel([account.title, account.title == account.address ? nil : account.address, account.statusLine,
                             bots.isEmpty ? "No bot may use it" : "For " + bots.map(\.name).formatted(.list(type: .and).locale(Locale(identifier: "en")))]
            .compactMap { $0 }.joined(separator: ". "))
        .accessibilityAddTraits(.isButton)
    }
}

/// Bot settings: the mail accounts this bot may use.
struct BotMailGroup: View {
    var bot: Bot
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @State private var error: AcornError?

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            if let mail = store.mail {
                SettingsGroup("Mail accounts", footer: "\(bot.name) can search, read and sort the mail of an account that is on. It always asks before it sends.") {
                    if mail.accounts.isEmpty {
                        HStack(spacing: Space.m) {
                            Text("No mail account yet.").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                            Spacer(minLength: Space.s)
                            Button("Add…") { app.botSettings = nil; app.addMailAccount() }.buttonStyle(.acornSecondary(small: true))
                                .accessibilityLabel("Add a mail account")
                        }
                        .padding(12)
                    }
                    ForEach(Array(mail.accounts.enumerated()), id: \.element.id) { i, a in
                        if i > 0 { RowDivider(inset: 52) }
                        SettingsRow(icon: "envelope", iconTint: a.status.state.tint, title: a.title, subtitle: a.title == a.address ? a.statusLine : a.address) {
                            Toggle(a.title, isOn: Binding(get: { a.botIds.contains(bot.id) }, set: { set(a, $0) }))
                                .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                        }
                    }
                }
            }
            if let error { ErrorMessageView(error) }
        }
        // An older server has no accounts: then there is nothing to show here.
        .task { try? await store.refreshMail() }
    }

    private func set(_ a: MailAccount, _ on: Bool) {
        error = nil
        Task { do { try await store.setMailAccount(a.id, bot: bot.id, on: on) } catch { self.error = AcornError.from(error) } }
    }
}

extension AppModel {
    /// Opens Settings › Mail with the sheet for a new account.
    func addMailAccount() {
        addsMailAccount = true
        openSettings(.init(.mail))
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
        SheetScaffold("Sign-in at Microsoft", size: CGSize(width: 520, height: 560),
                      confirm: SheetConfirm(saving ? "Saving…" : "Save", disabled: saving || !changed, action: save)) {
            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    Text("Microsoft wants to know which program reads the mail. So Acorn needs an app ID of your own. It is free, and one ID is enough for all your addresses.")
                        .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                    if let error { ErrorMessageView(error) }
                    MailSteps([
                        "Open the app registrations at Microsoft and choose **New registration**.",
                        "Name it **Acorn**. For the account types, choose **this organizational directory only** when you need it only at work. Choose **any organizational directory and personal Microsoft accounts** for Outlook.com too.",
                        "Under **Redirect URI** choose **Public client (mobile & desktop)** and enter the address below. Then choose **Register**.",
                        "Copy the **Application (client) ID** and paste it here. For one organization, copy the **Directory (tenant) ID** too.",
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
                        LabeledField("App ID") {
                            TextField("App ID", text: $clientId, prompt: Text("1a2b3c4d-1111-2222-3333-444455556666"))
                                .labelsHidden().textFieldStyle(.plain).font(.acornMono).autocorrectionDisabled()
                                #if os(iOS)
                                .textInputAutocapitalization(.never)
                                #endif
                        }
                        RowDivider()
                        LabeledField("Tenant ID") {
                            TextField("Tenant ID", text: $tenant, prompt: Text("Empty for every account"))
                                .labelsHidden().textFieldStyle(.plain).font(.acornMono).autocorrectionDisabled()
                                #if os(iOS)
                                .textInputAutocapitalization(.never)
                                #endif
                        }
                    }
                    Link("Open the app registrations", destination: Self.page).font(.acornCallout).foregroundStyle(AcornColor.accent)
                    Text("At work, an administrator usually has to approve Acorn once. You get a link for them when you add the address. The two IDs are not secret.")
                        .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).fixedSize(horizontal: false, vertical: true)
                }
                .padding(20)
            }
            .background(AcornColor.canvas)
            .disabled(saving)
        }
        .onAppear { (clientId, tenant) = (store.mail?.microsoft?.clientId ?? "", store.mail?.microsoft?.tenant ?? "") }
    }

    private func save() {
        saving = true
        Task {
            do {
                try await store.setMailSettings(microsoftClientId: trimmed, microsoftTenant: trimmedTenant)
                Haptics.success()
                dismiss()
            } catch {
                withAnimation(Motion.gentle(Motion.quick)) { self.error = AcornError.from(error) }
                Haptics.error()
            }
            saving = false
        }
    }
}

/// Numbered steps, one line each.
struct MailSteps: View {
    var steps: [String]
    init(_ steps: [String]) { self.steps = steps }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            ForEach(Array(steps.enumerated()), id: \.offset) { i, step in
                HStack(alignment: .firstTextBaseline, spacing: 10) {
                    Text("\(i + 1)").font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.accent).frame(width: textScaled(16), alignment: .leading)
                    Text(LocalizedStringKey(step)).font(.acornCallout).foregroundStyle(AcornColor.ink).fixedSize(horizontal: false, vertical: true)
                    Spacer(minLength: 0)
                }
                .accessibilityElement(children: .combine)
            }
        }
    }
}
