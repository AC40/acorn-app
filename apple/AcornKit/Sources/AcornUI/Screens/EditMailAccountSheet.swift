import AuthenticationServices
import SwiftUI

/// Changes a mail account: its password, names and servers, and which bots may use it.
struct EditMailAccountSheet: View {
    var account: MailAccount

    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @Environment(\.webAuthenticationSession) private var webAuth

    @State private var form: MailAccountForm
    /// Where the provider explains passwords, and the link for an administrator.
    @State private var lookup: MailLookup?
    @State private var showsServer = false
    @State private var checking = false
    @State private var confirmsRemove = false
    @State private var signedIn: MailAdded?
    @State private var work = MailWork()

    init(account: MailAccount) {
        self.account = account
        _form = State(initialValue: MailAccountForm(account))
    }

    /// The account as it is now: its state goes on changing under the sheet.
    private var current: MailAccount { store.mail?.account(account.id) ?? account }

    var body: some View {
        SheetScaffold(String(localized: "Mail Account"), size: CGSize(width: 520, height: 600), cancelTitle: signedIn != nil ? nil : String(localized: "Close"), confirm: confirm) {
            Group {
                if let signedIn {
                    MailAddedPage(added: signedIn, title: String(localized: "Signed in to \(signedIn.account.address)")).transition(.opacity)
                } else { fields.transition(.opacity) }
            }
        }
        .task {
            // Only the help for the sign-in is missing without it.
            lookup = try? await store.api.mailLookup(address: account.address)
        }
        .interactiveDismissDisabled(work.isRunning)
    }

    private var confirm: SheetConfirm {
        if signedIn != nil { return SheetConfirm(String(localized: "Done")) { dismiss() } }
        return SheetConfirm(work.isRunning ? String(localized: "Checking…") : String(localized: "Save"), disabled: work.isRunning || form == MailAccountForm(current), action: save)
    }

    private var fields: some View {
        Form {
            MailProblem(work: work, adminUrl: lookup?.adminUrl) { form.sends = false; save() }
            state(current)
            MailBots(isEmpty: store.bots(with: .mail(account.id)).isEmpty) {
                if store.bots.isEmpty { Text("No bots yet.").foregroundStyle(AcornColor.inkSecondary) }
                AccessToggles(item: .mail(account.id))
            }
            details
            MailServers(form: $form, isOpen: $showsServer, imap: current.imap, smtp: current.smtp, user: lookup?.user ?? account.address)
            Section {
                Button(role: .destructive) { confirmsRemove = true } label: { RowLabel(String(localized: "Remove Account…")) }.buttonStyle(.borderless).foregroundStyle(AcornColor.rust)
                    .confirmationDialog("Remove \(account.address)?", isPresented: $confirmsRemove, titleVisibility: .visible) {
                        Button("Remove", role: .destructive, action: remove)
                    } message: { Text(removeText) }
            }
        }
        .formStyle(.grouped)
        .disabled(work.isRunning)
        // Return in any field is the main button.
        .onSubmit { if !confirm.disabled { confirm.action() } }
    }

    @ViewBuilder private func state(_ a: MailAccount) -> some View {
        Section {
            HStack(spacing: Space.m) {
                IconTile(symbol: a.status.state.symbol, tint: a.status.state.tint)
                VStack(alignment: .leading, spacing: 2) {
                    Text(a.address).font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink).lineLimit(1).truncationMode(.middle).textSelection(.enabled)
                    Text(a.statusLine).font(.acornCaption).foregroundStyle(a.status.state == .signIn ? AcornColor.rust : AcornColor.inkSecondary)
                        .fixedSize(horizontal: false, vertical: true)
                    if let at = a.status.checked {
                        Text("Last checked \(at.formatted(.relative(presentation: .named)))").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                    }
                }
                Spacer(minLength: Space.s)
                if checking { ProgressView().controlSize(.small) } else {
                    Button("Check") { check(a) }.buttonStyle(.acornSecondary(small: true)).accessibilityLabel("Check the account now")
                }
            }
            if a.auth == .microsoft {
                if a.needsAdmin, work.error == nil, let link = lookup?.adminUrl { MailApproval(link: link) }
                Button(action: signIn) { RowLabel(String(localized: "Sign In Again…")) }.buttonStyle(.borderless)
            } else {
                SecureField("New password", text: $form.password, prompt: Text("Leave empty to keep it")).phoneLabel(String(localized: "New password"))
            }
        } footer: {
            if a.sending == .blocked {
                Text(a.provider == "Outlook.com" ? "Microsoft disabled SMTP sending for this account. Searching, reading, and drafts still work."
                     : "Your organization disabled SMTP sending. An admin can enable **Authenticated SMTP**. Then click **Check**. Searching, reading, and drafts still work.")
            } else if a.status.state == .signIn, a.auth == .password {
                Text(lookup?.passwordUrl == nil ? "Password changed? Enter the new one here." : "App passwords expire when you change your main password. Create a new one and enter it here.")
                if let link = lookup?.passwordUrl.flatMap(URL.init(string:)) { Link("Open App Passwords", destination: link).foregroundStyle(AcornColor.accent) }
            }
        }
    }

    private var details: some View {
        Section {
            TextField("Name", text: $form.name, prompt: Text("Work")).phoneLabel(String(localized: "Name"))
            TextField("Your name", text: $form.fromName, prompt: Text("Anna Muster")).phoneLabel(String(localized: "Your name"))
        } footer: { Text("“Name” labels this account in Acorn. “Your name” appears as the sender name.") }
    }

    // MARK: Work

    private func save() {
        work.run {
            let changes = try form.changes(from: current)
            if changes != MailAccountInput() { try await store.updateMailAccount(account.id, changes) }
            dismiss()
        }
    }

    private func signIn() {
        work.run {
            let r = try await MailSignIn.microsoft(MailAccountInput(address: account.address), store: store, webAuth: webAuth)
            if r.notice == nil { dismiss() } else { withAnimation(Motion.page) { signedIn = r } }
        }
    }

    private func check(_ a: MailAccount) {
        checking = true
        Task {
            do { try await store.checkMailAccount(a.id); work.error = nil } catch { work.show(error) }
            checking = false
        }
    }

    private var removeText: String {
        let n = store.routines.count { $0.triggers.contains { $0.event?.accountId == account.id } }
        let more = n == 0 ? "" : n == 1 ? " " + String(localized: "1 routine will stop triggering.") : " " + String(localized: "\(n) routines will stop triggering.")
        return String(localized: "Deletes saved credentials and local cache. Your emails stay with your provider.") + more
    }

    private func remove() {
        work.run { try await store.deleteMailAccount(account.id); dismiss() }
    }
}
