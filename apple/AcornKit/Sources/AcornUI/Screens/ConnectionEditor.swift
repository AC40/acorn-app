import AuthenticationServices
import SwiftUI

/// Add from the catalog, add a custom server, or edit one.
///
/// The sheet has two steps. First the form: for a custom server one field
/// takes whatever the server's instructions give (a URL, a command, a JSON
/// config) and fills the rest. Then the connection is saved, checked, and
/// signed in to when it asks for that, all in this sheet, so the user sees
/// "Connected" with the tools, or the reason it failed with a way to fix it.
struct ConnectionEditor: View {
    var source: ConnectionSetup.Source
    @Environment(AcornStore.self) private var store

    init(_ source: ConnectionSetup.Source) { self.source = source }

    var body: some View { ConnectionSetupSheet(setup: ConnectionSetup(source, store: store)) }
}

private struct ConnectionSetupSheet: View {
    @State var setup: ConnectionSetup
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @Environment(\.webAuthenticationSession) private var webAuth

    var body: some View {
        SheetScaffold(title, size: CGSize(width: 560, height: 620), cancelTitle: cancelTitle, confirm: confirm) {
            if case .form(let error) = setup.phase {
                ConnectionForm(setup: setup, error: error)
            } else {
                ConnectionResult(setup: setup)
            }
        }
        .interactiveDismissDisabled(setup.phase == .checking || setup.phase == .signingIn)
        .onChange(of: setup.phase) { if setup.phase == .connected { Haptics.success() } }
    }

    private var title: String {
        switch setup.source {
        case .edit(let c): String(localized: "Edit \(c.name)")
        case .template(let t): String(localized: "Add \(t.name)")
        case .own: String(localized: "Add a Server")
        }
    }

    private var cancelTitle: String? {
        switch setup.phase {
        case .form: String(localized: "Cancel")
        case .checking, .signingIn, .connected: nil
        case .failed: String(localized: "Close")
        }
    }

    private var confirm: SheetConfirm {
        switch setup.phase {
        case .form: SheetConfirm(setup.isNew ? String(localized: "Add") : String(localized: "Save"), disabled: !setup.isValid) { Task { await setup.save(signIn: signIn) } }
        case .checking, .signingIn: SheetConfirm(String(localized: "Connecting…"), disabled: true) {}
        case .connected: SheetConfirm(String(localized: "Done")) { dismiss() }
        case .failed: SheetConfirm(setup.saved?.status == .needsAuth ? String(localized: "Sign In…") : String(localized: "Try Again")) { Task { await setup.retry(signIn: signIn) } }
        }
    }

    private func signIn(_ id: String) async throws { try await ConnectionSignIn.run(id, store: store, webAuth: webAuth) }
}

// MARK: - The form

private struct ConnectionForm: View {
    @Bindable var setup: ConnectionSetup
    var error: AcornError?
    @Environment(AcornStore.self) private var store

    var body: some View {
        Form {
            if case .template(let t) = setup.source { templateFields(t) } else { ownFields }
            Section("Bots") { BotAccessPicker(botIds: $setup.botIds) }
            if let error { Section { ErrorMessageView(error) } }
        }
        .formStyle(.grouped)
        .task { await store.refreshSecrets() }
    }

    // MARK: From the catalog

    @ViewBuilder private func templateFields(_ template: ConnectionTemplate) -> some View {
        Section {
            HStack(spacing: 12) {
                ConnectionIcon(template, size: 40)
                VStack(alignment: .leading, spacing: 2) {
                    Text(template.name).font(.acornTitle)
                    Text(template.description).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                }
            }
            if let docs = template.docsUrl, let u = URL(string: docs) { Link("Documentation", destination: u).foregroundStyle(AcornColor.accent) }
        }
        if !template.inputNeeds.isEmpty {
            Section {
                ForEach(template.inputNeeds, id: \.id) { n in
                    TextField(n.label, text: $setup.inputs[text: n.id ?? ""], prompt: Text(n.label))
                        .autocorrectionDisabled()
                }
            } footer: {
                Text(template.inputNeeds.map(\.description).filter { !$0.isEmpty }.joined(separator: " "))
            }
        }
        if !template.secrets.isEmpty {
            Section {
                ForEach(template.secrets, id: \.self) { secret in
                    if setup.isInVault(secret) {
                        LabeledContent {
                            Label("In your vault", systemImage: "checkmark.seal.fill").foregroundStyle(AcornColor.moss)
                        } label: {
                            Text(secret).font(.acornMono)
                        }
                    } else {
                        SecureField(secret, text: $setup.secrets[text: secret], prompt: Text(template.label(ofSecret: secret) ?? String(localized: "Paste the value")))
                    }
                }
            } footer: {
                Text("Saved as secrets on the server. Bots never see the values.")
            }
        }
        if template.auth == .oauth {
            Section { Label("After you press Add, a browser window opens for you to sign in to \(template.name).", systemImage: "person.badge.key").foregroundStyle(AcornColor.inkSecondary) }
        }
    }

    // MARK: The user's own server

    @ViewBuilder private var ownFields: some View {
        if setup.isNew {
            Section {
                TextField("Paste", text: $setup.pasted, prompt: Text("https://mcp.example.com/mcp, npx -y some-mcp-server, or a JSON config"), axis: .vertical)
                    .labelsHidden()
                    .lineLimit(1...6)
                    .font(.acornMono)
                    .autocorrectionDisabled()
                    #if os(iOS)
                    .textInputAutocapitalization(.never)
                    #endif
                    .accessibilityIdentifier("connection.paste")
                    .onChange(of: setup.pasted) { setup.readPasted() }
            } header: {
                Text("Paste what the server's instructions give you")
            } footer: {
                pasteNote
            }
        }
        Section {
            TextField("Name", text: $setup.name, prompt: Text(setup.derivedName ?? String(localized: "My server")))
            SegmentedChoice(String(localized: "Type"), selection: $setup.transport, options: [ConnectionTransport.http, .stdio], showsTitle: true) { $0 == .stdio ? String(localized: "Command on the server") : String(localized: "Web address") }
            if setup.transport == .http {
                TextField("URL", text: $setup.url, prompt: Text("https://example.com/mcp"))
                    .autocorrectionDisabled()
                    #if os(iOS)
                    .textInputAutocapitalization(.never).keyboardType(.URL)
                    #endif
            } else {
                TextField("Command", text: $setup.command, prompt: Text("npx"))
                    .autocorrectionDisabled()
                    .font(.acornMono)
                TextField("Arguments", text: $setup.args, prompt: Text("-y @playwright/mcp@latest"))
                    .autocorrectionDisabled()
                    .font(.acornMono)
            }
        } footer: {
            Text(setup.transport == .http
                 ? "If the server asks for a sign-in, a browser window opens after you press \(setup.isNew ? String(localized: "Add") : String(localized: "Save"))."
                 : "The command runs on your Acorn server, not on this device.")
        }
        Section {
            ConnectionEntries(entries: setup.transport == .http ? $setup.headers : $setup.env, namePrompt: setup.transport == .http ? String(localized: "Header") : "VARIABLE")
        } header: {
            Text(setup.transport == .http ? "Headers (for an API key)" : "Environment")
        } footer: {
            Text("Pick a secret instead of typing a value to keep it out of sight.")
        }
    }

    @ViewBuilder private var pasteNote: some View {
        if setup.pasted.trimmed.isEmpty {
            Text("A web address, a command, or the JSON block for Claude, Cursor or VS Code. Acorn fills in the fields below.")
        } else if let found = ConnectionPaste.parse(setup.pasted) {
            Label(found.transport == .http ? "Read as a web address: \(found.name)" : "Read as a command: \(found.name)", systemImage: "checkmark.circle.fill")
                .foregroundStyle(AcornColor.moss)
        } else {
            Label("Acorn could not read this. Fill in the fields below.", systemImage: "questionmark.circle")
                .foregroundStyle(AcornColor.amber)
        }
    }
}

/// Edits headers or variables; values can come from secrets.
private struct ConnectionEntries: View {
    @Binding var entries: [ConnectionSetup.Entry]
    var namePrompt: String
    @Environment(AcornStore.self) private var store

    var body: some View {
        ForEach($entries) { $entry in
            HStack(spacing: 8) {
                // Two plain fields side by side; a form label on each would
                // push the text to the right edge and break the columns.
                TextField("Name", text: $entry.name, prompt: Text(namePrompt)).labelsHidden()
                    .textFieldStyle(.plain).multilineTextAlignment(.leading)
                    .font(.acornMono).frame(width: textScaled(190), alignment: .leading)
                Divider().frame(height: 16)
                if let secret = entry.secret {
                    Chip(String(localized: "secret: \(secret)"), icon: "key.fill", isOn: true)
                    Spacer()
                } else {
                    TextField("Value", text: Binding(get: { entry.value ?? "" }, set: { entry.value = $0 }), prompt: Text("Value")).labelsHidden()
                        .textFieldStyle(.plain).multilineTextAlignment(.leading)
                        .font(.acornMono).frame(maxWidth: .infinity, alignment: .leading)
                }
                Menu {
                    Button("Plain Value") { entry.secret = nil }
                    if !store.secrets.isEmpty { Divider() }
                    ForEach(store.secrets) { s in Button(s.name) { entry.secret = s.name; entry.value = nil } }
                } label: { Image(systemName: "key").foregroundStyle(entry.secret == nil ? AcornColor.inkSecondary : AcornColor.accent) }
                    .menuStyle(.button).buttonStyle(.plain).menuIndicator(.hidden).fixedSize()
                    .help("Use a secret for this value")
                    .accessibilityLabel("Use a secret")
                Button { entries.removeAll { $0.id == entry.id } } label: { Image(systemName: "minus.circle.fill").foregroundStyle(AcornColor.rust) }
                    .buttonStyle(.plain)
                    .accessibilityLabel("Remove")
            }
        }
        Button { entries.append(.init()) } label: { Label("Add", systemImage: "plus") }
    }
}

// MARK: - The result

/// How the check goes, and what the bots can use when it worked.
private struct ConnectionResult: View {
    var setup: ConnectionSetup
    @Environment(\.dismiss) private var dismiss

    private var needsSignIn: Bool { setup.saved?.status == .needsAuth }

    private var name: String {
        if let saved = setup.saved { return saved.name }
        if case .template(let t) = setup.source { return t.name }
        return setup.name
    }

    var body: some View {
        ScrollView {
            VStack(spacing: 14) {
                icon
                Text(name).font(.acornTitle).foregroundStyle(AcornColor.ink)
                HStack(spacing: 8) {
                    switch setup.phase {
                    case .form, .checking, .signingIn:
                        ProgressView().controlSize(.small)
                    case .connected:
                        Image(systemName: "checkmark.circle.fill").foregroundStyle(AcornColor.moss)
                    case .failed:
                        Image(systemName: needsSignIn ? "person.badge.key.fill" : "exclamationmark.triangle.fill")
                            .foregroundStyle(needsSignIn ? AcornColor.amber : AcornColor.rust)
                    }
                    Text(statusLine).font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink)
                }
                .accessibilityElement(children: .combine)
                .accessibilityIdentifier("connection.progress")
                switch setup.phase {
                case .form, .checking: EmptyView()
                case .signingIn:
                    Text("A browser window is open. Sign in there, then come back.")
                        .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).multilineTextAlignment(.center)
                case .connected: tools
                case .failed(let error): repair(error)
                }
            }
            .padding(.horizontal, 28).padding(.vertical, 36)
            .frame(maxWidth: .infinity)
        }
    }

    @ViewBuilder private var icon: some View {
        if let saved = setup.saved { ConnectionIcon(saved, size: 56) }
        else if case .template(let t) = setup.source { ConnectionIcon(t, size: 56) }
        else { ConnectionIcon(name: name, size: 56) }
    }

    private var statusLine: String {
        switch setup.phase {
        case .form, .checking: return String(localized: "Checking the connection…")
        case .signingIn: return String(localized: "Waiting for you to sign in…")
        case .connected:
            let n = setup.saved?.tools.count ?? 0
            return n == 0 ? String(localized: "Connected") : n == 1 ? String(localized: "Connected · 1 tool") : String(localized: "Connected · \(n) tools")
        case .failed: return needsSignIn ? String(localized: "Not signed in yet") : String(localized: "Could not connect")
        }
    }

    @ViewBuilder private func repair(_ error: AcornError?) -> some View {
        if let error {
            ErrorMessageView(error).frame(maxWidth: 420)
        } else if let text = setup.saved?.lastError {
            Text(text).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).multilineTextAlignment(.center)
                .frame(maxWidth: 420).textSelection(.enabled)
        }
        HStack(spacing: 10) {
            Button("Change Settings") { setup.changeSettings() }.buttonStyle(.acornSecondary(small: true))
            if setup.createdId != nil {
                Button("Remove", role: .destructive) { Task { if await setup.remove() { dismiss() } } }.buttonStyle(.acornSecondary(small: true))
            }
        }
        Text("The connection is saved. You can also fix it later from the list.")
            .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
    }

    @ViewBuilder private var tools: some View {
        if let tools = setup.saved?.tools, !tools.isEmpty {
            VStack(alignment: .leading, spacing: 8) {
                Text("Your bots can now use").acornSectionLabel()
                FlowLayout(spacing: 6) {
                    ForEach(tools.prefix(14), id: \.name) { Chip($0.name) }
                    if tools.count > 14 { Chip(String(localized: "+ \(tools.count - 14) more")) }
                }
            }
            .frame(maxWidth: 440, alignment: .leading)
            .padding(.top, 6)
        }
    }
}

private extension [String: String] {
    /// For a text field: `default:` does not work in a binding.
    subscript(text key: String) -> String {
        get { self[key] ?? "" }
        set { self[key] = newValue }
    }
}
