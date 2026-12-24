import SwiftUI

extension EventApp {
    var symbol: String {
        switch self {
        case .email: return "envelope"
        case .github: return "arrow.triangle.pull"
        case .linear: return "checklist"
        case .calendar: return "calendar"
        }
    }

    /// "When something happens in GitHub", as a menu entry.
    var addTitle: String {
        switch self {
        case .email: return "New mail"
        case .github: return "GitHub"
        case .linear: return "Linear"
        case .calendar: return "Calendar"
        }
    }

    var connectTitle: String {
        switch self {
        case .email: return "Connect a Mailbox"
        case .github: return "Connect GitHub"
        case .linear, .calendar: return "Connect Linear"
        }
    }
}

/// Signs in to an app whose events start routines: a mailbox with the same
/// sheet as in Settings › Mail, the others with a token.
struct EventAccountSheet: View {
    var app: EventApp
    /// The id of the account.
    var connected: (String) -> Void

    var body: some View {
        if app == .email { MailAccountSheet { connected($0.id) } } else { EventTokenSheet(app: app, connected: connected) }
    }
}

/// The token goes to the server once and never comes back.
private struct EventTokenSheet: View {
    var app: EventApp
    var connected: (String) -> Void
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss

    @State private var secret = ""
    @State private var secretId = ""
    @State private var saving = false
    @State private var error: AcornError?

    var body: some View {
        SheetScaffold(app.connectTitle, size: CGSize(width: 500, height: 440),
                      confirm: SheetConfirm(saving ? "Checking…" : "Connect", disabled: !complete || saving, action: connect)) {
            Form {
                if let error { Section { ErrorMessageView(error) } }
                key
                Section {
                    Label("Stored encrypted on your server. Acorn only reads with it. Bots never see it.", systemImage: "lock.shield")
                        .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                }
            }
            .formStyle(.grouped)
            .disabled(saving)
        }
        .task { await store.refreshSecrets() }
    }

    private var complete: Bool { !trimmed(secret).isEmpty || !secretId.isEmpty }

    // MARK: Token

    private var tokenHelp: (words: String, link: String, url: String) {
        app == .github
            ? ("Make a fine-grained token on GitHub. Give it read access to Contents, Issues, Pull requests and Actions of the repositories you want.",
               "Open GitHub's token page", "https://github.com/settings/personal-access-tokens/new")
            : ("Make a personal API key in Linear under Settings › Security & access. Read access is enough.",
               "Open Linear's settings", "https://linear.app/settings/account/security")
    }

    @ViewBuilder private var key: some View {
        let word = app == .github ? "Token" : "API key"
        Section {
            if secretId.isEmpty {
                SecureField(word, text: $secret, prompt: Text(app == .github ? "github_pat_…" : "lin_api_…")).font(.acornMono)
            }
            if !store.secrets.isEmpty {
                PopUpPicker("Saved secret", selection: $secretId) {
                    Text("None").tag("")
                    ForEach(store.secrets) { Text($0.name).tag($0.id) }
                }
            }
        } footer: {
            VStack(alignment: .leading, spacing: 6) {
                Text(tokenHelp.words)
                if let u = URL(string: tokenHelp.url) { Link(tokenHelp.link, destination: u).foregroundStyle(AcornColor.accent) }
            }
        }
    }

    private func trimmed(_ s: String) -> String { s.trimmingCharacters(in: .whitespacesAndNewlines) }

    private func connect() {
        let input = secretId.isEmpty ? EventAccountInput(source: app.rawValue, secret: trimmed(secret)) : EventAccountInput(source: app.rawValue, secretId: secretId)
        saving = true
        error = nil
        Task {
            do {
                let a = try await store.connectEventAccount(input)
                secret = ""
                Haptics.success()
                connected(a.id)
                dismiss()
            } catch {
                withAnimation(Motion.gentle(Motion.quick)) { self.error = AcornError.from(error) }
                Haptics.error()
            }
            saving = false
        }
    }
}

/// The connected accounts of the apps that start routines, with a way out.
struct EventAccountsGroup: View {
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @State private var connecting: EventApp?
    @State private var removing: EventAccount?
    @State private var error: AcornError?

    var body: some View {
        let accounts = store.eventCatalog?.accounts ?? []
        VStack(alignment: .leading, spacing: 10) {
            SettingsGroup("Accounts that start routines") {
                if accounts.isEmpty {
                    Text("Connect a mailbox, GitHub or Linear, and new mail or a new issue can start a routine.")
                        .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).padding(14)
                }
                ForEach(Array(accounts.enumerated()), id: \.element.id) { idx, a in
                    if idx > 0 { RowDivider(inset: 52) }
                    row(a)
                }
            }
            if let error { Text(error.message).font(.acornCaption).foregroundStyle(AcornColor.rust) }
            Menu {
                ForEach([EventApp.email, .github, .linear], id: \.self) { kind in
                    Button(kind == .email ? "Mailbox" : kind.addTitle, systemImage: kind.symbol) { connecting = kind }
                }
            } label: { Label("Connect an Account", systemImage: "plus") }
            .menuStyle(.button)
            .buttonStyle(.acornSecondary(small: true))
            .fixedSize()
        }
        .task { await store.refreshEventCatalog() }
        .sheet(item: $connecting) { EventAccountSheet(app: $0) { _ in } }
        .confirmationDialog("Disconnect \(removing?.name ?? "")?", isPresented: Binding(get: { removing != nil }, set: { if !$0 { removing = nil } }),
                            titleVisibility: .visible, presenting: removing) { a in
            Button("Disconnect", role: .destructive) {
                Task { do { try await store.deleteEventAccount(a.id); error = nil } catch { self.error = AcornError.from(error) } }
            }
        } message: { a in
            Text(used(a) == 0 ? "The stored sign-in is deleted." : "The stored sign-in is deleted. \(used(a) == 1 ? "One routine" : "\(used(a)) routines") will stop starting from it.")
        }
    }

    private func used(_ a: EventAccount) -> Int {
        store.routines.count { $0.triggers.contains { $0.event?.accountId == a.id } }
    }

    private func row(_ a: EventAccount) -> some View {
        HStack(spacing: 12) {
            if let logo = BrandLogos.service(name: a.source, detail: nil) {
                LogoMark(logo: logo, size: 30, lightTile: true)
            } else {
                IconTile(symbol: EventApp(rawValue: a.source)?.symbol ?? "bolt", tint: AcornColor.sky)
            }
            VStack(alignment: .leading, spacing: 2) {
                Text(a.name).font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink).lineLimit(1).truncationMode(.middle)
                Text([store.eventCatalog?.source(a.source)?.label ?? a.source, used(a) == 0 ? "not used yet" : used(a) == 1 ? "1 routine" : "\(used(a)) routines"].joined(separator: " · "))
                    .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
            }
            Spacer()
            if a.source == EventApp.email.rawValue {
                // The mail account has more uses than this one: it has its own page.
                Button("Manage") { app.openSettings(.init(.mail)) }.buttonStyle(.borderless).font(.acornCaption.weight(.medium))
                    .accessibilityLabel("Manage \(a.name) in the mail settings")
            } else {
                Button("Disconnect") { removing = a }.buttonStyle(.borderless).font(.acornCaption.weight(.medium))
            }
        }
        .padding(.horizontal, 12).padding(.vertical, 10)
    }
}

extension EventApp: Identifiable {
    public var id: String { rawValue }
}
