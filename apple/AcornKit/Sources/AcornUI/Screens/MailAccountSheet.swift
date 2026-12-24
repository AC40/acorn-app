import AuthenticationServices
import SwiftUI

/// Adds a mail account, or changes one. The address is enough in most cases:
/// the server finds the rest, tries reading and sending, and only then saves.
struct MailAccountSheet: View {
    var account: MailAccount?
    /// Opened by a trigger that needs one account: closes when it is there.
    var added: ((MailAccount) -> Void)?

    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @Environment(\.webAuthenticationSession) private var webAuth

    @State private var address = ""
    @State private var password = ""
    @State private var name = ""
    @State private var fromName = ""
    @State private var user = ""
    @State private var imap = ServerFields(security: .tls)
    @State private var smtp = ServerFields(security: .tls)
    @State private var sends = true
    @State private var chosen: Set<String> = []
    @State private var lookup: MailLookup?
    @State private var looking = false
    @State private var showsServer = false
    @State private var saving = false
    @State private var checking = false
    @State private var error: AcornError?
    @State private var done: MailAdded?
    @State private var count = 0
    @State private var confirmsRemove = false
    @State private var settingUp = false
    /// The browser window for Microsoft was closed before an answer came.
    @State private var stopped = false
    @State private var filled = false
    @FocusState private var focus: Field?

    private enum Field { case address, password }

    init(account: MailAccount? = nil, added: ((MailAccount) -> Void)? = nil) {
        self.account = account
        self.added = added
    }

    /// One server as the user types it; empty fields stay with what Acorn found.
    struct ServerFields: Equatable {
        var host = ""
        var port = ""
        var security: MailSecurity

        init(security: MailSecurity) { self.security = security }
        init(_ s: MailServer) { host = s.host; port = String(s.port); security = s.security }

        func server(usual: (tls: Int, starttls: Int), found: MailServer?) -> MailServer? {
            let typed = host.trimmingCharacters(in: .whitespaces), number = port.trimmingCharacters(in: .whitespaces)
            // Only another port or encryption: for the server that Acorn found.
            let h = typed.isEmpty && (!number.isEmpty || security != (found?.security ?? .tls)) ? found?.host ?? "" : typed
            guard !h.isEmpty else { return nil }
            return MailServer(host: h, port: Int(number) ?? (security == .tls ? usual.tls : usual.starttls), security: security)
        }
    }

    /// The account as it is now: its state goes on changing under the sheet.
    private var current: MailAccount? { account.map { a in store.mail?.account(a.id) ?? a } }
    private var isMicrosoft: Bool { (current?.auth ?? lookup?.auth) == .microsoft }
    private var isEditing: Bool { account != nil }
    private var hasAppId: Bool { store.mail?.microsoft?.ready == true }

    var body: some View {
        SheetScaffold(isEditing ? "Mail Account" : "Add Mail Account", size: CGSize(width: 520, height: 600),
                      cancelTitle: done != nil ? nil : isEditing ? "Close" : count > 0 ? "Done" : "Cancel", confirm: confirm) {
            Group {
                if let done { result(done).transition(.opacity) } else { form.transition(.opacity) }
            }
        }
        // Once the app ID is there, the address can go on.
        .task(id: address + (hasAppId ? "+" : "")) { await look() }
        .sheet(isPresented: $settingUp) { MailMicrosoftSheet() }
        .onAppear(perform: fill)
        .task { if store.mail == nil { try? await store.refreshMail() } }
        .interactiveDismissDisabled(saving)
        .confirmationDialog("Remove \(account?.address ?? "")?", isPresented: $confirmsRemove, titleVisibility: .visible) {
            Button("Remove", role: .destructive, action: remove)
        } message: { Text(removeText) }
    }

    private var confirm: SheetConfirm? {
        if done != nil { return SheetConfirm("Done") { dismiss() } }
        if isEditing { return SheetConfirm(saving ? "Checking…" : "Save", disabled: saving || !changed, action: { save() }) }
        if isMicrosoft { return SheetConfirm(saving ? "Waiting…" : "Sign In", disabled: saving || !isAddress || lookup?.problem != nil, action: signIn) }
        let title = lookup?.existing == nil ? "Add" : "Sign In Again"
        return SheetConfirm(saving ? "Checking…" : title, disabled: saving || !isAddress || trimmed(password).isEmpty || lookup?.problem != nil, action: { save() })
    }

    // MARK: Form

    private var form: some View {
        Form {
            if let error { Section { problem(error) }.transition(.opacity) }
            if stopped, error == nil, let link = lookup?.adminUrl { Section { approval(link, asks: true) }.transition(.opacity) }
            if let current { state(current) } else { newAccount }
            if isEditing || lookup != nil && lookup?.problem == nil { bots }
            if isEditing { details }
            if isEditing || lookup != nil && lookup?.problem == nil { servers }
            if isEditing {
                Section {
                    Button(role: .destructive) { confirmsRemove = true } label: { RowLabel("Remove Account…") }.buttonStyle(.borderless).foregroundStyle(AcornColor.rust)
                }
            } else {
                Section {
                    Label(isMicrosoft ? "The sign-in is stored encrypted on your server. Bots never see it." : "Stored encrypted on your server. Bots never see the password.", systemImage: "lock.shield")
                        .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                }
            }
        }
        .formStyle(.grouped)
        .disabled(saving)
        // Return in any field is the main button.
        .onSubmit { if let confirm, !confirm.disabled { confirm.action() } }
    }

    @ViewBuilder private func problem(_ e: AcornError) -> some View {
        ErrorMessageView(e)
        if e.code == "sending" {
            Button { sends = false; save() } label: { RowLabel("Use for Reading Only") }.buttonStyle(.borderless)
        }
        if e.code == MailAccount.adminApproval, let link = lookup?.adminUrl { approval(link) }
    }

    /// At work, only an administrator can approve a program that reads mail.
    @ViewBuilder private func approval(_ link: String, asks: Bool = false) -> some View {
        VStack(alignment: .leading, spacing: Space.s) {
            if asks {
                Text("Did Microsoft ask for an administrator?").font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink)
                Text("Most organizations let only an administrator approve a program that reads mail. Send them this link. When they have approved Acorn, sign in again.")
                    .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
            }
            CopyButton(text: link, title: "Copy Approval Link").buttonStyle(.acornSecondary(small: true))
            Text("It opens a page at Microsoft that approves Acorn for your organization. After that, their browser shows a page that does not load. That is fine.")
                .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
        }
        .fixedSize(horizontal: false, vertical: true)
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private var newAccount: some View {
        Section {
            TextField("Address", text: $address, prompt: Text("anna@example.com"))
                .autocorrectionDisabled()
                .textContentType(.username)
                .focused($focus, equals: .address)
                .onSubmit { focus = .password }
                .accessibilityIdentifier("mail.address")
                #if os(iOS)
                .textInputAutocapitalization(.never)
                .keyboardType(.emailAddress)
                .submitLabel(.next)
                #endif
            if let lookup, lookup.auth == .password, lookup.problem == nil {
                SecureField(lookup.passwordUrl == nil ? "Password" : "App password", text: $password, prompt: Text(lookup.passwordUrl == nil ? "Password" : "Paste it here"))
                    .focused($focus, equals: .password)
                    .accessibilityIdentifier("mail.password")
            }
        } footer: {
            VStack(alignment: .leading, spacing: 8) {
                if looking, lookup == nil {
                    HStack(spacing: 6) { ProgressView().controlSize(.mini); Text("Looking for the mail server…") }
                } else if let l = lookup {
                    advice(l)
                } else if trimmed(address).isEmpty {
                    Text("Type the address. Acorn finds the mail server.")
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    @ViewBuilder private func advice(_ l: MailLookup) -> some View {
        if l.existing != nil {
            Text("This address is added already. Sign in again to give it a new password; its bots and routines stay.")
        }
        if let why = l.problem {
            Text(why).foregroundStyle(AcornColor.rust).fixedSize(horizontal: false, vertical: true)
            if l.auth == .microsoft, !hasAppId, store.mail?.microsoft?.fixed != true {
                Button("Set Up Microsoft…") { settingUp = true }.buttonStyle(.acornSecondary(small: true))
            }
        } else if l.auth == .microsoft {
            Text("\(l.provider) opens in the browser. Sign in there with this address.")
            if let note = l.note { Text(note) }
        } else if let link = l.passwordUrl.flatMap(URL.init(string:)) {
            Text("\(l.provider) needs an app password: a second password only for Acorn. You can take it back at any time.")
            if !l.steps.isEmpty { MailSteps(l.steps) } else if let note = l.note { Text(note) }
            Link("Open the page for app passwords", destination: link).font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.accent)
        } else {
            Text(l.found ? "Found: \(l.provider)." : "Acorn does not know this provider and tries the usual server names.")
            if let note = l.note { Text(note) }
        }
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
                        Text("Last in contact \(at.formatted(.relative(presentation: .named)))").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                    }
                }
                Spacer(minLength: Space.s)
                if checking { ProgressView().controlSize(.small) } else {
                    Button("Check") { check(a) }.buttonStyle(.acornSecondary(small: true)).accessibilityLabel("Check the account now")
                }
            }
            if a.auth == .microsoft {
                if a.needsAdmin, error == nil, let link = lookup?.adminUrl { approval(link) }
                Button(action: signIn) { RowLabel("Sign In Again…") }.buttonStyle(.borderless)
            } else {
                SecureField("New password", text: $password, prompt: Text("Leave empty to keep it")).focused($focus, equals: .password).phoneLabel("New password")
            }
        } footer: {
            if a.sendingBlocked {
                Text(a.provider == "Outlook.com" ? "Microsoft has switched off sending from other programs for this account. Searching, reading and drafts work."
                     : "Your organization has switched off sending for this mailbox. An administrator can switch on **Authenticated SMTP** for it. Acorn then sends without another sign-in; **Check** looks at once. Searching, reading and drafts work.")
            } else if a.status.state == .signIn, a.auth == .password {
                Text(lookup?.passwordUrl == nil ? "Did the password change? Enter the new one here." : "App passwords end when you change your main password. Make a new one and enter it here.")
                if let link = lookup?.passwordUrl.flatMap(URL.init(string:)) { Link("Open the page for app passwords", destination: link).foregroundStyle(AcornColor.accent) }
            }
        }
    }

    private var details: some View {
        Section {
            TextField("Name", text: $name, prompt: Text("Work")).phoneLabel("Name")
            TextField("Your name", text: $fromName, prompt: Text("Anna Muster")).phoneLabel("Your name")
        } footer: { Text("“Name” is for you and your bots. “Your name” is what people see in mail from this account.") }
    }

    private var bots: some View {
        Section {
            if store.bots.isEmpty { Text("You have no bots yet.").foregroundStyle(AcornColor.inkSecondary) }
            if store.bots.count > 1 {
                AllBotsToggle(chosen: Array(chosen)) { chosen = Set($0 ? store.bots.map(\.id) : []) }
            }
            ForEach(store.bots) { bot in
                Toggle(isOn: Binding(get: { chosen.contains(bot.id) }, set: { if $0 { chosen.insert(bot.id) } else { chosen.remove(bot.id) } })) {
                    HStack(spacing: 8) {
                        BlobView(avatar: bot.avatar, animated: false).frame(width: 20, height: 20)
                        Text(bot.name)
                    }
                }
                .tint(AcornColor.moss)
            }
        } header: { Text("Bots that may use it") } footer: {
            Text(chosen.isEmpty ? "No bot reads this account until you choose one. New mail can still start a routine."
                 : "They can search, read and sort its mail. Before a mail goes out, you see it and decide.")
        }
    }

    @ViewBuilder private var servers: some View {
        if showsServer {
            Section { serverFields($imap, "imap.example.com", current?.imap ?? lookup?.imap, usual: (993, 143)) } header: { Text("Server for reading (IMAP)") }
            Section {
                Toggle("Send from this account", isOn: $sends).tint(AcornColor.moss)
                if sends { serverFields($smtp, "smtp.example.com", current?.smtp ?? lookup?.smtp, usual: (465, 587)) }
            } header: { Text("Server for sending (SMTP)") }
            Section {
                TextField("User name", text: $user, prompt: Text(lookup?.user ?? (isEditing ? account?.address ?? "" : trimmed(address).isEmpty ? "The address" : trimmed(address))))
                    .autocorrectionDisabled()
                    #if os(iOS)
                    .textInputAutocapitalization(.never)
                    #endif
                    .phoneLabel("User name")
            } footer: { Text("Only if your provider gave you another name for the sign-in.") }
        } else {
            Section {
                Button { Motion.toggle(opening: true) { showsServer = true } } label: { RowLabel("Servers and Sending…") }.buttonStyle(.borderless)
            }
        }
    }

    @ViewBuilder private func serverFields(_ s: Binding<ServerFields>, _ example: String, _ found: MailServer?, usual: (tls: Int, starttls: Int)) -> some View {
        MonoField("Server", text: s.host, prompt: found?.host ?? example)
            .autocorrectionDisabled()
            #if os(iOS)
            .textInputAutocapitalization(.never)
            .keyboardType(.URL)
            #endif
        TextField("Port", text: s.port, prompt: Text(String(s.wrappedValue.host.isEmpty ? found?.port ?? usual.tls : s.wrappedValue.security == .tls ? usual.tls : usual.starttls)))
            #if os(iOS)
            .keyboardType(.numberPad)
            #endif
            .phoneLabel("Port")
        PopUpPicker("Encryption", selection: Binding(get: { s.wrappedValue.security }, set: { new in
            // The usual port goes with the choice; a port of the user's own stays.
            let old = s.wrappedValue.security == .tls ? usual.tls : usual.starttls
            if s.wrappedValue.port == String(old) { s.wrappedValue.port = String(new == .tls ? usual.tls : usual.starttls) }
            s.wrappedValue.security = new
        })) {
            Text("TLS").tag(MailSecurity.tls)
            Text("STARTTLS").tag(MailSecurity.starttls)
        }
    }

    // MARK: Result

    private func result(_ r: MailAdded) -> some View {
        ScrollView {
            VStack(spacing: 14) {
                IconTile(symbol: "checkmark", tint: AcornColor.moss, size: 44)
                VStack(spacing: 5) {
                    Text(isEditing ? "\(r.account.address) is signed in again" : "\(r.account.address) is added").font(.acornTitle).foregroundStyle(AcornColor.ink).multilineTextAlignment(.center)
                    Text(resultLine(r.account)).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).multilineTextAlignment(.center)
                }
                .fixedSize(horizontal: false, vertical: true)
                if let notice = r.notice, !notice.isEmpty {
                    ErrorMessageView(AcornError(code: "sending", message: notice))
                }
                if !isEditing {
                    Button { another() } label: { Label("Add Another", systemImage: "plus") }
                        .buttonStyle(.acornSecondary(small: true)).padding(.top, 6)
                        .accessibilityIdentifier("mail.another")
                }
            }
            .frame(maxWidth: 380)
            .padding(.horizontal, 24).padding(.vertical, 56)
            .frame(maxWidth: .infinity)
        }
        .background(AcornColor.canvas)
        .accessibilityElement(children: .contain)
    }

    private func resultLine(_ a: MailAccount) -> String {
        let names = store.bots.filter { a.botIds.contains($0.id) }.map(\.name)
        let who = names.isEmpty ? "No bot may use it yet." : "\(names.formatted(.list(type: .and).locale(Locale(identifier: "en")))) can use it now."
        return who + (a.readsOnly ? " It is for reading only." : a.sending != "on" ? " It cannot send yet." : "") + " Acorn loads the mail of the last \(store.mail?.keepDays ?? 90) days in the background."
    }

    /// The next address: the same bots, all else empty.
    private func another() {
        withAnimation(Motion.gentle(Motion.standard)) {
            done = nil
            (address, password, user, name, fromName, lookup, error) = ("", "", "", "", "", nil, nil)
            (imap, smtp, sends, showsServer) = (ServerFields(security: .tls), ServerFields(security: .tls), true, false)
        }
        focus = .address
    }

    // MARK: Work

    private func trimmed(_ s: String) -> String { s.trimmingCharacters(in: .whitespacesAndNewlines) }

    private var isAddress: Bool {
        let parts = trimmed(address).split(separator: "@", omittingEmptySubsequences: false)
        return parts.count == 2 && !parts[0].isEmpty && parts[1].contains(".") && !parts[1].hasSuffix(".") && !parts[1].hasPrefix(".")
    }

    private func fill() {
        guard !filled else { return }
        filled = true
        guard let a = account else { focus = .address; return }
        address = a.address
        (name, fromName, user) = (a.name ?? "", a.fromName ?? "", a.user ?? "")
        (imap, smtp, sends, chosen) = (ServerFields(a.imap), ServerFields(a.smtp), !a.readsOnly, Set(a.botIds))
    }

    /// What the server knows about the address, once typing stops.
    private func look() async {
        guard isAddress else {
            looking = false
            withAnimation(Motion.gentle(Motion.quick)) { lookup = nil }
            return
        }
        if !isEditing { try? await Task.sleep(for: .milliseconds(350)) }
        guard !Task.isCancelled else { return }
        looking = true
        do {
            let l = try await store.api.mailLookup(address: trimmed(address))
            guard !Task.isCancelled else { return }
            looking = false
            withAnimation(Motion.gentle(Motion.quick)) {
                if lookup?.address != l.address { stopped = false }
                lookup = l
                error = nil
                if !isEditing {
                    if imap.host.isEmpty, imap.port.isEmpty, let s = l.imap { imap.security = s.security }
                    if smtp.host.isEmpty, smtp.port.isEmpty, let s = l.smtp { smtp.security = s.security }
                }
                if !isEditing, !l.found, l.auth == .password { showsServer = true }
            }
            if !isEditing, let old = store.mail?.account(l.existing) { chosen.formUnion(old.botIds) }
        } catch {
            guard !Task.isCancelled else { return }
            looking = false
            guard !isEditing else { return }
            let e = AcornError.from(error)
            withAnimation(Motion.gentle(Motion.quick)) {
                self.error = e.status == 404 ? AcornError(code: "old_server", message: "This server does not know mail accounts yet.", hint: "Update the server to use them.") : e
            }
        }
    }

    /// Only what the user changed: a new server or password is tried before it is saved.
    private var changes: MailAccountInput {
        guard let a = current else { return MailAccountInput() }
        var i = MailAccountInput()
        if trimmed(name) != (a.name ?? "") { i.name = trimmed(name) }
        if trimmed(fromName) != (a.fromName ?? "") { i.fromName = trimmed(fromName) }
        if trimmed(user) != (a.user ?? "") { i.user = trimmed(user) }
        if !trimmed(password).isEmpty { i.password = password }
        if let s = imap.server(usual: (993, 143), found: nil), s != a.imap { i.imap = s }
        if sends, let s = smtp.server(usual: (465, 587), found: nil), s != a.smtp { i.smtp = s }
        if sends == a.readsOnly { i.sending = sends ? "on" : "off" }
        if chosen != Set(a.botIds) { i.botIds = store.bots.map(\.id).filter(chosen.contains) }
        return i
    }

    private var changed: Bool { changes != MailAccountInput() }

    private var newInput: MailAccountInput {
        MailAccountInput(address: trimmed(address), user: trimmed(user).isEmpty ? nil : trimmed(user),
                         password: isMicrosoft ? nil : password, imap: imap.server(usual: (993, 143), found: lookup?.imap),
                         smtp: sends ? smtp.server(usual: (465, 587), found: lookup?.smtp) : nil, sending: sends ? nil : "off",
                         botIds: store.bots.map(\.id).filter(chosen.contains))
    }

    private func save() {
        run {
            if let account {
                try await store.updateMailAccount(account.id, changes)
                password = ""
                dismiss()
            } else {
                finish(MailAdded(account: try await store.addMailAccount(newInput)))
            }
        }
    }

    private func signIn() {
        run {
            var input = newInput
            if let account { input = MailAccountInput(address: account.address) }
            let r = try await MailSignIn.microsoft(input, store: store, webAuth: webAuth)
            if isEditing, r.notice == nil { dismiss() } else { finish(r) }
        }
    }

    private func run(_ work: @escaping () async throws -> Void) {
        guard !saving else { return }
        saving = true
        withAnimation(Motion.gentle(Motion.quick)) { error = nil; stopped = false }
        Task {
            do { try await work(); Haptics.success() } catch let e as ASWebAuthenticationSessionError where e.code == .canceledLogin {
                // The user closed the browser window, perhaps because Microsoft wants an administrator.
                withAnimation(Motion.gentle(Motion.quick)) { stopped = true }
            } catch {
                withAnimation(Motion.gentle(Motion.quick)) { self.error = AcornError.from(error) }
                Haptics.error()
            }
            saving = false
        }
    }

    private func finish(_ r: MailAdded) {
        password = ""
        if let added, r.notice == nil {
            added(r.account)
            dismiss()
            return
        }
        added?(r.account)
        count += 1
        withAnimation(Motion.gentle(Motion.page)) { done = r }
    }

    private func check(_ a: MailAccount) {
        checking = true
        Task {
            do { try await store.checkMailAccount(a.id); error = nil } catch {
                withAnimation(Motion.gentle(Motion.quick)) { self.error = AcornError.from(error) }
            }
            checking = false
        }
    }

    private var removeText: String {
        let n = store.routines.count { $0.triggers.contains { $0.event?.accountId == account?.id } }
        let more = n == 0 ? "" : n == 1 ? " One routine will stop starting from it." : " \(n) routines will stop starting from it."
        return "Acorn deletes the sign-in and its copy of the mail. The mail itself stays with your provider." + more
    }

    private func remove() {
        guard let account else { return }
        run { try await store.deleteMailAccount(account.id); dismiss() }
    }
}

/// The title of a button that is a whole row. On the phone the whole row takes the tap.
private struct RowLabel: View {
    let title: String
    init(_ title: String) { self.title = title }
    var body: some View {
        #if os(iOS)
        Text(title).frame(maxWidth: .infinity, alignment: .leading).contentShape(Rectangle())
        #else
        Text(title)
        #endif
    }
}

private extension View {
    /// The phone shows only the example in a field, not what the field is. The Mac shows both.
    @ViewBuilder func phoneLabel(_ title: String) -> some View {
        #if os(iOS)
        LabeledContent(title) { multilineTextAlignment(.trailing).accessibilityLabel(title) }
        #else
        self
        #endif
    }
}

/// The sign-in at Microsoft in the browser. Microsoft sends the answer to
/// this device, and the app hands it to the server.
@MainActor
enum MailSignIn {
    static func microsoft(_ input: MailAccountInput, store: AcornStore, webAuth: WebAuthenticationSession) async throws -> MailAdded {
        let api = store.api
        let outcome = Outcome()
        let done = DeepLink.oauthDone(connectionId: nil).url
        let receiver = try await LoopbackReceiver.start { answer in
            do { outcome.set(.success(try await api.finishMicrosoftMail(answer))) } catch { outcome.set(.failure(AcornError.from(error))) }
            return .redirect(done)
        }
        defer { receiver.stop() }
        var input = input
        input.redirectUri = receiver.redirectURL
        let start = try await api.startMicrosoftMail(input)
        guard let url = URL(string: start.url) else { throw AcornError(code: "bad_url", message: "The server sent an invalid sign-in link.") }
        _ = try await webAuth.authenticate(using: url, callbackURLScheme: "acorn", preferredBrowserSession: .shared)
        guard let result = outcome.value else { throw AcornError(code: "microsoft", message: "The sign-in did not finish.", hint: "Start again.") }
        let added = try result.get()
        try? await store.refreshMail()
        return added
    }

    private nonisolated final class Outcome: @unchecked Sendable {
        private let lock = NSLock()
        private var stored: Result<MailAdded, AcornError>?
        var value: Result<MailAdded, AcornError>? { lock.lock(); defer { lock.unlock() }; return stored }
        func set(_ r: Result<MailAdded, AcornError>) { lock.lock(); stored = r; lock.unlock() }
    }
}
