import SwiftUI

/// Make a Slack app from Acorn's manifest, paste its two tokens (or pick
/// vault secrets), then link the own Slack account with a code.
struct SlackSetupSheet: View {
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @Environment(\.openURL) private var openURL
    @State private var botId = ""
    @State private var manifest: SlackManifest?
    @State private var fromVault = false
    @State private var botToken = ""
    @State private var appToken = ""
    @State private var botSecret = ""
    @State private var appSecret = ""
    @State private var saving = false
    @State private var error: AcornError?
    @State private var manifestError: AcornError?
    @State private var createdId: String?

    /// Pictures: the channel is made.
    init(createdId: String? = nil) { _createdId = State(initialValue: createdId) }

    var created: Channel? { createdId.flatMap { id in store.channels.first { $0.id == id } } }
    var usesVault: Bool { fromVault && !store.secrets.isEmpty }
    var canConnect: Bool {
        !saving && !botId.isEmpty && (usesVault ? !botSecret.isEmpty && !appSecret.isEmpty
                                                : Self.fits(botToken, "xoxb-") && Self.fits(appToken, "xapp-"))
    }

    static func fits(_ token: String, _ start: String) -> Bool { token.trimmed.hasPrefix(start) && token.trimmed.count > start.count }

    var body: some View {
        SheetScaffold(String(localized: "Add Slack"), size: CGSize(width: 540, height: 680), cancelTitle: created == nil ? String(localized: "Cancel") : nil,
                      confirm: created == nil
                        ? SheetConfirm(saving ? String(localized: "Connecting…") : String(localized: "Connect"), disabled: !canConnect, action: connect)
                        : SheetConfirm(created?.hasChat == true ? String(localized: "Done") : String(localized: "Finish Later")) { dismiss() }) {
            if let c = created, let s = c.slack {
                linkStep(c, s)
            } else {
                form
            }
        }
        .onAppear { if botId.isEmpty { botId = store.bots.first?.id ?? "" } }
        .task(id: botId) { await loadManifest() }
    }

    var form: some View {
        Form {
            Section {
                if store.bots.isEmpty {
                    Text("Make a bot in Acorn first, then come back.")
                        .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                } else {
                    PopUpPicker(String(localized: "Bot"), selection: $botId) { ForEach(store.bots) { Text($0.name).tag($0.id) } }
                }
            } header: { Text("1. Choose who answers") } footer: {
                Text("What you write to the app in Slack goes to this bot's thread. The app gets its name.")
            }
            Section {
                VStack(alignment: .leading, spacing: Space.s) {
                    step("Acorn has filled in the whole app. Slack asks for your workspace and shows what the app may do: read and answer its own direct messages, nothing else. Press Create, then Install to Workspace.")
                    if let manifestError {
                        ErrorMessageView(manifestError, retry: { Task { await loadManifest() } })
                    }
                    FlowLayout(spacing: Space.s) {
                        Button("Create the App in Slack") { if let url = manifest.flatMap({ URL(string: $0.createUrl) }) { openURL(url) } }
                            .buttonStyle(.acornPrimary(small: true))
                            .accessibilityIdentifier("slack.create")
                        CopyButton(text: manifest?.manifest ?? "", title: String(localized: "Copy Manifest")).buttonStyle(.acornSecondary(small: true))
                    }
                    .disabled(manifest == nil)
                }
            } header: { Text("2. Make an app in Slack") } footer: {
                Text("Is the page empty? Choose “From a manifest” there and paste the copied manifest as JSON.")
            }
            Section {
                if !store.secrets.isEmpty {
                    SegmentedChoice(String(localized: "Where they are"), selection: $fromVault, options: [false, true], showsTitle: true) { $0 ? String(localized: "In the vault") : String(localized: "I paste them") }
                }
                if usesVault {
                    vaultPicker(String(localized: "Bot token"), $botSecret)
                    vaultPicker(String(localized: "App-level token"), $appSecret)
                } else {
                    step("In Slack, open OAuth & Permissions and copy the Bot User OAuth Token.")
                    tokenField(String(localized: "Bot token"), $botToken, "xoxb-")
                    step("Open Basic Information, go to App-Level Tokens and press Generate Token and Scopes. Add the scope connections:write, press Generate and copy the token.")
                    tokenField(String(localized: "App-level token"), $appToken, "xapp-")
                }
            } header: { Text("3. Give Acorn its two tokens") } footer: {
                Text("Acorn keeps them in the vault and never shows them again. Give them to nobody else: they control the app.")
            }
            if let error { Section { ErrorMessageView(error) } }
        }
        .formStyle(.grouped)
        .disabled(saving)
    }

    private func step(_ text: LocalizedStringKey) -> some View {
        Text(text).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
    }

    private func vaultPicker(_ title: String, _ name: Binding<String>) -> some View {
        PopUpPicker(title, selection: name) {
            Text("Choose…").tag("")
            ForEach(store.secrets) { s in Text(s.name).tag(s.name) }
        }
    }

    @ViewBuilder private func tokenField(_ title: String, _ token: Binding<String>, _ start: String) -> some View {
        SecureField(title, text: token, prompt: Text(start + "…"))
            .autocorrectionDisabled()
            .accessibilityIdentifier("slack." + start)
        if !token.wrappedValue.trimmed.isEmpty, !Self.fits(token.wrappedValue, start) {
            Label("That is not this token. It starts with \(start)", systemImage: "exclamationmark.triangle")
                .font(.acornCaption).foregroundStyle(AcornColor.rust)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    func linkStep(_ c: Channel, _ s: SlackInfo) -> some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                if s.user != nil {
                    Label("Linked with your Slack account", systemImage: "checkmark.circle.fill")
                        .font(.acornHeadline).foregroundStyle(AcornColor.moss)
                        .transition(.pop)
                    Text("Write to the app in Slack. \(store.bot(c.botId)?.name ?? String(localized: "The bot")) answers there.")
                        .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                } else {
                    step("The app is connected to \(s.team). One step is left: link your own Slack account. The bot answers only you, so nobody else in the workspace can use it.")
                    ChatLinkArea(channel: c, info: s).acornGroup()
                    if let message = c.status.message, c.status.state == .error {
                        Label(message, systemImage: "exclamationmark.triangle")
                            .font(.acornCaption).foregroundStyle(AcornColor.rust)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    Text("You can close this window. The code stays in Settings › Channels.")
                        .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                }
            }
            .padding(24)
            .frame(maxWidth: .infinity, alignment: .leading)
            .animation(Motion.standard, value: s.user)
        }
    }

    private func loadManifest() async {
        guard !botId.isEmpty, created == nil else { return }
        // The one there is belongs to another bot: its name would go into Slack.
        manifest = nil
        manifestError = nil
        let asked = botId
        do {
            let answer = try await store.api.slackManifest(botId: asked)
            // The user may have chosen another bot meanwhile, also after Try Again.
            if asked == botId { manifest = answer }
        } catch {
            if !Task.isCancelled, asked == botId { manifestError = AcornError.from(error) }
        }
    }

    func connect() {
        guard canConnect else { return }
        let input = usesVault ? SlackInput(botTokenSecret: botSecret, appTokenSecret: appSecret)
                              : SlackInput(botToken: botToken.trimmed, appToken: appToken.trimmed)
        saving = true
        Task {
            do {
                let c = try await store.saveChannel(id: nil, ChannelInput(kind: .slack, botId: botId, slack: input))
                botToken = ""
                appToken = ""
                Haptics.success()
                withAnimation(Motion.page) { createdId = c.id; error = nil }
            } catch { self.error = AcornError.from(error) }
            saving = false
        }
    }
}

/// The one-time code that links a Slack account.
struct SlackLinkView: View {
    var code: String
    var expiresAt: Date?
    var openUrl: String?
    @Environment(\.openURL) private var openURL

    var body: some View {
        let message = "link " + code
        VStack(alignment: .leading, spacing: 6) {
            Text("Send this message to the app in Slack")
                .font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink)
                .fixedSize(horizontal: false, vertical: true)
            Text(message).font(.acornMono).foregroundStyle(AcornColor.sky).textSelection(.enabled)
            FlowLayout(spacing: Space.s) {
                CopyButton(text: message, title: String(localized: "Copy Message")).buttonStyle(.acornPrimary(small: true))
                if let url = openUrl.flatMap(URL.init(string:)) {
                    Button("Open in Slack") { openURL(url) }.buttonStyle(.acornSecondary(small: true))
                }
            }
            .padding(.vertical, 2)
            Text(hint)
                .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                .fixedSize(horizontal: false, vertical: true)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .groupRow(vertical: Space.m)
    }

    private var hint: String {
        var s = String(localized: "The app is in Slack under Apps.")
        if let expiresAt { s += " " + String(localized: "The code works until \(expiresAt.formatted(date: .omitted, time: .shortened)), and only once.") }
        return s
    }
}
