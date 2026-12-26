import AuthenticationServices
import SwiftUI

/// Adds a mail account. The address is enough in most cases: the server finds
/// the rest, tries reading and sending, and only then saves.
struct AddMailAccountSheet: View {
    /// Opened by a trigger that needs one account: closes when it is there.
    var added: ((MailAccount) -> Void)?

    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @Environment(\.webAuthenticationSession) private var webAuth

    @State private var form = MailAccountForm()
    @State private var botIds: [String]? = []
    @State private var lookup = MailAddressLookup()
    @State private var showsServer = false
    @State private var done: MailAdded?
    @State private var count = 0
    @State private var settingUp = false
    @State private var work = MailWork()
    @FocusState private var focus: Field?

    private enum Field { case address, password }

    private var isMicrosoft: Bool { lookup.found?.auth == .microsoft }
    private var hasAppId: Bool { store.mail?.microsoft?.ready == true }

    var body: some View {
        SheetScaffold(String(localized: "Add Mail Account"), size: CGSize(width: 520, height: 600),
                      cancelTitle: done != nil ? nil : count > 0 ? String(localized: "Done") : String(localized: "Cancel"), confirm: confirm) {
            Group {
                if let done { MailAddedPage(added: done, title: String(localized: "\(done.account.address) is added"), another: another).transition(.opacity) } else { fields.transition(.opacity) }
            }
        }
        // Once the app ID is there, the address can go on.
        .task(id: form.address + (hasAppId ? "+" : "")) {
            guard form.hasAddress else { return lookup.clear() }
            // Once typing stops.
            do { try await Task.sleep(for: .milliseconds(350)) } catch { return }
            await look()
        }
        .sheet(isPresented: $settingUp) { MailMicrosoftSheet() }
        .onAppear { focus = .address }
        .task {
            guard store.mail == nil else { return }
            do { try await store.refreshMail() } catch { work.show(error) }
        }
        .interactiveDismissDisabled(work.isRunning)
    }

    private var confirm: SheetConfirm {
        if done != nil { return SheetConfirm(String(localized: "Done")) { dismiss() } }
        let ready = lookup.answer.map { $0.problem == nil && ($0.auth == .microsoft || !form.password.trimmed.isEmpty) } ?? false
        let title = isMicrosoft ? String(localized: "Sign In") : lookup.found?.existing == nil ? String(localized: "Add") : String(localized: "Sign In Again")
        return SheetConfirm(work.isRunning ? isMicrosoft ? String(localized: "Waiting…") : String(localized: "Checking…") : title, disabled: work.isRunning || !ready, action: save)
    }

    // MARK: Form

    private var fields: some View {
        Form {
            MailProblem(work: work, adminUrl: lookup.found?.adminUrl) { form.sends = false; save() }
            newAccount
            if let found = lookup.found, found.problem == nil {
                MailBots(isEmpty: chosen.isEmpty) { BotAccessPicker(botIds: $botIds, canBeForAll: false) }
                MailServers(form: $form, isOpen: $showsServer, imap: found.imap, smtp: found.smtp, user: found.user ?? form.address.trimmed)
            }
            Section {
                Label(isMicrosoft ? "The sign-in is stored encrypted on your server. Bots never see it." : "Stored encrypted on your server. Bots never see the password.", systemImage: "lock.shield")
                    .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
            }
        }
        .formStyle(.grouped)
        .disabled(work.isRunning)
        // Return in any field is the main button.
        .onSubmit { if !confirm.disabled { confirm.action() } }
    }

    private var newAccount: some View {
        Section {
            TextField("Address", text: $form.address, prompt: Text("anna@example.com"))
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
            if let found = lookup.found, found.auth == .password, found.problem == nil {
                SecureField(found.passwordUrl == nil ? "Password" : "App password", text: $form.password, prompt: Text(found.passwordUrl == nil ? "Password" : "Paste it here"))
                    .focused($focus, equals: .password)
                    .accessibilityIdentifier("mail.password")
            }
        } footer: {
            VStack(alignment: .leading, spacing: 8) {
                switch lookup.state {
                case .looking(nil): HStack(spacing: 6) { ProgressView().controlSize(.mini); Text("Looking for the mail server…") }
                case .found(let l), .looking(let l?): advice(l)
                case .failed(let e): ErrorMessageView(e) { Task { await look() } }
                case .idle: if form.address.trimmed.isEmpty { Text("Type the address. Acorn finds the mail server.") }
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
            if !l.steps.isEmpty { NumberedSteps(l.steps) } else if let note = l.note { Text(note) }
            Link("Open the page for app passwords", destination: link).font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.accent)
        } else {
            Text(l.found ? "Found: \(l.provider)." : "Acorn does not know this provider and tries the usual server names.")
            if let note = l.note { Text(note) }
        }
    }

    // MARK: Work

    private var chosen: [String] { store.bots.map(\.id).filter { botIds?.contains($0) ?? true } }

    /// What the server knows about the address.
    private func look() async {
        let before = lookup.found
        await lookup.look(form.address.trimmed, api: store.api)
        guard let l = lookup.answer else { return }
        withAnimation(Motion.quick) {
            if before?.address != l.address { work.stopped = false }
            work.error = nil
            if form.imap.host.isEmpty, form.imap.port.isEmpty, let s = l.imap { form.imap.security = s.security }
            if form.smtp.host.isEmpty, form.smtp.port.isEmpty, let s = l.smtp { form.smtp.security = s.security }
            if !l.found, l.auth == .password { showsServer = true }
        }
        if let old = store.mail?.account(l.existing) { botIds = Array(Set(chosen + old.botIds)) }
    }

    private func save() {
        guard let found = lookup.answer else { return }
        work.run {
            let input = try form.input(lookup: found, botIds: chosen)
            finish(isMicrosoft ? try await MailSignIn.microsoft(input, store: store, webAuth: webAuth)
                   : MailAdded(account: try await store.addMailAccount(input)))
        }
    }

    private func finish(_ r: MailAdded) {
        form.password = ""
        added?(r.account)
        if added != nil, r.notice == nil { return dismiss() }
        count += 1
        withAnimation(Motion.page) { done = r }
    }

    /// The next address: the same bots, all else empty.
    private func another() {
        withAnimation(Motion.standard) {
            done = nil
            (form, showsServer, work.error) = (MailAccountForm(), false, nil)
        }
        focus = .address
    }
}

/// Asks the server what it knows about a mail address.
@MainActor @Observable
final class MailAddressLookup {
    enum State {
        case idle
        /// Holds the last answer, so that the form does not jump while typing.
        case looking(MailLookup?), found(MailLookup), failed(AcornError)
    }

    private(set) var state = State.idle
    private var asked = ""

    /// What the form shows.
    var found: MailLookup? {
        switch state {
        case .found(let l): l
        case .looking(let l): l
        case .idle, .failed: nil
        }
    }

    /// The last answer, once no new one is on the way.
    var answer: MailLookup? { if case .found(let l) = state { l } else { nil } }

    func clear() {
        asked = ""
        set(.idle)
    }

    func look(_ address: String, api: APIClient) async {
        asked = address
        set(.looking(found))
        let next: State
        do { next = .found(try await api.mailLookup(address: address)) } catch { next = .failed(AcornError.from(error)) }
        guard !Task.isCancelled, asked == address else { return }
        set(next)
    }

    private func set(_ next: State) { withAnimation(Motion.quick) { state = next } }
}
