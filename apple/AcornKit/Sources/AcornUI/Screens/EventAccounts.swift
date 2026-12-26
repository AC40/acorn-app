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
        case .email: return String(localized: "New mail")
        case .github: return "GitHub"
        case .linear: return "Linear"
        case .calendar: return String(localized: "Calendar")
        }
    }

    /// The account its events need. Nil: none of its own.
    var account: EventAccountKind? {
        switch self {
        case .email: .mailbox
        case .github: .token(.github)
        case .linear: .token(.linear)
        case .calendar: nil
        }
    }
}

enum EventAccountKind {
    case mailbox, token(TokenApp)

    var connectTitle: String {
        switch self {
        case .mailbox: String(localized: "Connect a Mailbox")
        case .token(let app): app.title
        }
    }
}

/// An app Acorn signs in to with a token the user makes there.
struct TokenApp {
    /// As the server calls it.
    var source: String
    var title: String
    /// What the app calls the token, and how one starts.
    var word: String
    var prompt: String
    var help: String
    var link: String
    var page: URL

    static var github: TokenApp { TokenApp(
        source: "github", title: String(localized: "Connect GitHub"), word: String(localized: "Token"), prompt: "github_pat_…",
        help: String(localized: "Make a fine-grained token on GitHub. Give it read access to Contents, Issues, Pull requests and Actions of the repositories you want."),
        link: String(localized: "Open GitHub's token page"), page: URL(string: "https://github.com/settings/personal-access-tokens/new")!) }
    static var linear: TokenApp { TokenApp(
        source: "linear", title: String(localized: "Connect Linear"), word: String(localized: "API key"), prompt: "lin_api_…",
        help: String(localized: "Make a personal API key in Linear under Settings › Security & access. Read access is enough."),
        link: String(localized: "Open Linear's settings"), page: URL(string: "https://linear.app/settings/account/security")!) }
}

/// Signs in to an app whose events start routines: a mailbox with the same
/// sheet as in Settings › Connections, the others with a token.
struct EventAccountSheet: View {
    var account: EventAccountKind
    /// The id of the account.
    var connected: (String) -> Void

    init(_ account: EventAccountKind, connected: @escaping (String) -> Void) {
        self.account = account
        self.connected = connected
    }

    var body: some View {
        switch account {
        case .mailbox: AddMailAccountSheet { connected($0.id) }
        case .token(let app): EventTokenSheet(app: app, connected: connected)
        }
    }
}

/// The token goes to the server once and never comes back.
private struct EventTokenSheet: View {
    var app: TokenApp
    var connected: (String) -> Void
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss

    @State private var secret = ""
    @State private var secretId = ""
    @State private var saving = false
    @State private var error: AcornError?

    var body: some View {
        SheetScaffold(app.title, size: CGSize(width: 500, height: 440),
                      confirm: SheetConfirm(saving ? String(localized: "Checking…") : String(localized: "Connect"), disabled: !complete || saving, action: connect)) {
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

    private var complete: Bool { !secret.trimmed.isEmpty || !secretId.isEmpty }

    private var key: some View {
        Section {
            if secretId.isEmpty {
                SecureField(app.word, text: $secret, prompt: Text(app.prompt)).font(.acornMono)
            }
            if !store.secrets.isEmpty {
                PopUpPicker(String(localized: "Saved secret"), selection: $secretId) {
                    Text(String(localized: "None (secret)", defaultValue: "None")).tag("")
                    ForEach(store.secrets) { Text($0.name).tag($0.id) }
                }
            }
        } footer: {
            VStack(alignment: .leading, spacing: 6) {
                Text(app.help)
                Link(app.link, destination: app.page).foregroundStyle(AcornColor.accent)
            }
        }
    }

    private func connect() {
        let input = secretId.isEmpty ? EventAccountInput(source: app.source, secret: secret.trimmed) : EventAccountInput(source: app.source, secretId: secretId)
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
                withAnimation(Motion.quick) { self.error = AcornError.from(error) }
                Haptics.error()
            }
            saving = false
        }
    }
}

/// The tokens for GitHub and Linear, whose events start routines, with a way
/// out. A mailbox does it too, but it is a mail account and stands there.
struct EventAccountsGroup: View {
    @Environment(AcornStore.self) private var store
    @State private var connecting: EventApp?
    @State private var removing: EventAccount?
    @State private var error: AcornError?

    var body: some View {
        let accounts = (store.eventCatalog?.accounts ?? []).filter { $0.source != EventApp.email.rawValue }
        VStack(alignment: .leading, spacing: 10) {
            SettingsGroup(String(localized: "Accounts that start routines"), footer: String(localized: "New mail can start a routine too: that needs only a mail account.")) {
                if accounts.isEmpty {
                    Text("Connect GitHub or Linear, and a new issue or pull request can start a routine.")
                        .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).padding(14)
                }
                ForEach(Array(accounts.enumerated()), id: \.element.id) { idx, a in
                    if idx > 0 { RowDivider(inset: 52) }
                    row(a)
                }
            }
            if let error { Text(error.message).font(.acornCaption).foregroundStyle(AcornColor.rust) }
            Menu {
                ForEach([EventApp.github, .linear], id: \.self) { kind in
                    Button(kind.addTitle, systemImage: kind.symbol) { connecting = kind }
                }
            } label: { Label("Connect an Account", systemImage: "plus") }
            .menuStyle(.button)
            .buttonStyle(.acornSecondary(small: true))
            .fixedSize()
        }
        .task { await store.refreshEventCatalog() }
        .sheet(item: $connecting) { app in if let account = app.account { EventAccountSheet(account) { _ in } } }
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
                Text([store.eventCatalog?.source(a.source)?.label ?? a.source, used(a) == 0 ? String(localized: "not used yet") : used(a) == 1 ? String(localized: "1 routine") : String(localized: "\(used(a)) routines")].joined(separator: " · "))
                    .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
            }
            Spacer()
            Button("Disconnect") { removing = a }.buttonStyle(.borderless).font(.acornCaption.weight(.medium))
                .confirmationDialog("Disconnect \(removing?.name ?? "")?", isPresented: $removing.holds(a),
                                    titleVisibility: .visible, presenting: removing) { a in
                    Button("Disconnect", role: .destructive) {
                        Task { do { try await store.deleteEventAccount(a.id); error = nil } catch { self.error = AcornError.from(error) } }
                    }
                } message: { a in
                    Text(used(a) == 0 ? String(localized: "The stored sign-in is deleted.") : String(localized: "The stored sign-in is deleted.") + " " + (used(a) == 1 ? String(localized: "One routine will stop starting from it.") : String(localized: "\(used(a)) routines will stop starting from it.")))
                }
        }
        .groupRow(vertical: 10)
    }
}

extension EventApp: Identifiable {
    public var id: String { rawValue }
}
