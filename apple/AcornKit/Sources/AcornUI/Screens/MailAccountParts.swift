import AuthenticationServices
import SwiftUI

// What the sheets for a new and for an existing mail account share.

/// The request that a mail sheet waits for, and what went wrong with it.
@MainActor @Observable
final class MailWork {
    private(set) var isRunning = false
    var error: AcornError?
    /// The browser window for Microsoft was closed before an answer came.
    var stopped = false

    func run(_ work: @escaping () async throws -> Void) {
        guard !isRunning else { return }
        isRunning = true
        withAnimation(Motion.quick) { error = nil; stopped = false }
        Task {
            do { try await work(); Haptics.success() } catch let e as ASWebAuthenticationSessionError where e.code == .canceledLogin {
                // The user closed the browser window, perhaps because Microsoft wants an administrator.
                withAnimation(Motion.quick) { stopped = true }
            } catch {
                show(error)
                Haptics.error()
            }
            isRunning = false
        }
    }

    func show(_ error: any Error) {
        withAnimation(Motion.quick) { self.error = AcornError.from(error) }
    }
}

/// What went wrong, with the way out of it.
struct MailProblem: View {
    var work: MailWork
    var adminUrl: String?
    var readOnly: () -> Void

    var body: some View {
        if let e = work.error {
            Section {
                ErrorMessageView(e)
                if e.code == "sending" {
                    Button(action: readOnly) { RowLabel(String(localized: "Use for Reading Only")) }.buttonStyle(.borderless)
                }
                if e.code == MailAccount.adminApproval, let adminUrl { MailApproval(link: adminUrl) }
            }
            .transition(.opacity)
        } else if work.stopped, let adminUrl {
            Section { MailApproval(link: adminUrl, asks: true) }.transition(.opacity)
        }
    }
}

/// At work, only an administrator can approve a program that reads mail.
struct MailApproval: View {
    var link: String
    var asks = false

    var body: some View {
        VStack(alignment: .leading, spacing: Space.s) {
            if asks {
                Text("Admin approval required?").font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink)
                Text("Most organizations require an admin to approve mail apps. Send them this link, then sign in again once approved.")
                    .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
            }
            CopyButton(text: link, title: String(localized: "Copy Approval Link")).buttonStyle(.acornSecondary(small: true))
            Text("Opens Microsoft’s consent page for your organization. A blank or failed redirect page afterward is normal.")
                .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
        }
        .fixedSize(horizontal: false, vertical: true)
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

/// The bots of an account, with the switches of the sheet.
struct MailBots<Switches: View>: View {
    var isEmpty: Bool
    @ViewBuilder var switches: Switches

    var body: some View {
        Section { switches } header: { Text("Allowed bots") } footer: {
            Text(isEmpty ? "No bots have access yet. New emails can still trigger routines."
                 : "Selected bots can search, read, and organize mail. Outgoing emails always require your approval.")
        }
    }
}

struct MailServers: View {
    @Binding var form: MailAccountForm
    @Binding var isOpen: Bool
    /// Shown in empty fields.
    var imap: MailServer?
    var smtp: MailServer?
    var user: String

    var body: some View {
        if isOpen {
            Section { fields($form.imap, "imap.example.com", imap) } header: { Text("Incoming mail (IMAP)") }
            Section {
                Toggle("Send from this account", isOn: $form.sends).tint(AcornColor.moss)
                if form.sends { fields($form.smtp, "smtp.example.com", smtp) }
            } header: { Text("Outgoing mail (SMTP)") }
            Section {
                TextField("Username", text: $form.user, prompt: Text(user))
                    .autocorrectionDisabled()
                    #if os(iOS)
                    .textInputAutocapitalization(.never)
                    #endif
                    .phoneLabel(String(localized: "Username"))
            } footer: { Text("Only needed if different from your email address.") }
        } else {
            Section {
                Button { Motion.toggle(opening: true) { isOpen = true } } label: { RowLabel(String(localized: "Server Settings…")) }.buttonStyle(.borderless)
            }
        }
    }

    @ViewBuilder private func fields(_ s: Binding<MailAccountForm.Server>, _ example: String, _ found: MailServer?) -> some View {
        let server = s.wrappedValue
        MonoField(String(localized: "Server"), text: s.host, prompt: found?.host ?? example)
            #if os(iOS)
            .keyboardType(.URL)
            #endif
        TextField("Port", text: s.port, prompt: Text(String(server.host.isEmpty ? found?.port ?? server.usualPort(.tls) : server.usualPort(server.security))))
            #if os(iOS)
            .keyboardType(.numberPad)
            #endif
            .phoneLabel(String(localized: "Port"))
        PopUpPicker(String(localized: "Encryption"), selection: Binding(get: { server.security }, set: { s.wrappedValue.choose($0) })) {
            Text("TLS").tag(MailSecurity.tls)
            Text("STARTTLS").tag(MailSecurity.starttls)
        }
    }
}

/// The page after a sign-in: what the account can do now.
struct MailAddedPage: View {
    var added: MailAdded
    var title: String
    /// Nil: this was not a new account.
    var another: (() -> Void)?
    @Environment(AcornStore.self) private var store

    var body: some View {
        ScrollView {
            VStack(spacing: 14) {
                IconTile(symbol: "checkmark", tint: AcornColor.moss, size: 44)
                VStack(spacing: 5) {
                    Text(title).font(.acornTitle).foregroundStyle(AcornColor.ink).multilineTextAlignment(.center)
                    Text(line(added.account)).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).multilineTextAlignment(.center)
                }
                .fixedSize(horizontal: false, vertical: true)
                if let notice = added.notice, !notice.isEmpty {
                    ErrorMessageView(AcornError(code: "sending", message: notice))
                }
                if let another {
                    Button(action: another) { Label("Add Another", systemImage: "plus") }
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

    private func line(_ a: MailAccount) -> String {
        let names = store.bots.filter { a.botIds.contains($0.id) }.map(\.name)
        let who = names.isEmpty ? String(localized: "No bots have access yet.") : String(localized: "\(names.allOf) can use it now.")
        let sending = a.readsOnly ? String(localized: "Read-only.") : a.sending != .on ? String(localized: "Sending unavailable.") : nil
        return [who, sending, String(localized: "Syncing the last \(store.mail?.keepDays ?? 90) days in the background.")].compactMap(\.self).joined(separator: " ")
    }
}

/// The title of a button that is a whole row. On the phone the whole row takes the tap.
struct RowLabel: View {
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

extension View {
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
        guard let url = URL(string: start.url) else { throw AcornError(code: "bad_url", message: String(localized: "The server sent an invalid sign-in link.")) }
        _ = try await webAuth.authenticate(using: url, callbackURLScheme: "acorn", preferredBrowserSession: .shared)
        guard let result = outcome.value else { throw AcornError(code: "microsoft", message: String(localized: "Sign-in didn’t complete."), hint: String(localized: "Try again.")) }
        let added = try result.get()
        // The account is there. A list that cannot be read now comes with the next event.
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
