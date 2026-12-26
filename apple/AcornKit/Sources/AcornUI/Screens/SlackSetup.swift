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

    /// Pictures: the manifest is there, or the channel is made.
    init(manifest: SlackManifest? = nil, createdId: String? = nil) {
        _manifest = State(initialValue: manifest)
        _createdId = State(initialValue: createdId)
    }

    var created: Channel? { createdId.flatMap { id in store.channels.first { $0.id == id } } }
    var usesVault: Bool { fromVault && !store.secrets.isEmpty }
    var canConnect: Bool {
        !saving && !botId.isEmpty && (usesVault ? !botSecret.isEmpty && !appSecret.isEmpty
                                                : Self.fits(botToken, "xoxb-") && Self.fits(appToken, "xapp-"))
    }

    static func trimmed(_ token: String) -> String { token.trimmingCharacters(in: .whitespacesAndNewlines) }
    static func fits(_ token: String, _ start: String) -> Bool { trimmed(token).hasPrefix(start) && trimmed(token).count > start.count }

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
        if !Self.trimmed(token.wrappedValue).isEmpty, !Self.fits(token.wrappedValue, start) {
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
                    SlackLinkArea(channel: c, info: s).acornGroup()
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
        do {
            manifest = try await store.api.slackManifest(botId: botId)
            manifestError = nil
        } catch {
            if !Task.isCancelled { manifestError = AcornError.from(error) }
        }
    }

    func connect() {
        guard canConnect else { return }
        let input = usesVault ? SlackInput(botTokenSecret: botSecret, appTokenSecret: appSecret)
                              : SlackInput(botToken: Self.trimmed(botToken), appToken: Self.trimmed(appToken))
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

/// The one-time code that links a Slack account, or a button for a new one
/// when there is none or when it has run out.
struct SlackLinkArea: View {
    var channel: Channel
    var info: SlackInfo
    @Environment(AcornStore.self) private var store
    @Environment(\.openURL) private var openURL
    @State private var ranOut = false
    @State private var busy = false
    @State private var error: AcornError?

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if let code = info.linkCode, !ranOut {
                codeView("link " + code).transition(.reveal)
            } else {
                SettingsRow(title: ranOut ? String(localized: "The code has run out") : info.user == nil ? String(localized: "No Slack account is linked") : String(localized: "Link another account"),
                            subtitle: ranOut ? String(localized: "A code works for 30 minutes and only once.") : info.user == nil ? String(localized: "The bot answers only the linked account.") : String(localized: "It takes the place of the one that is linked now.")) {
                    Button("New Code") { newCode() }.buttonStyle(.acornSecondary(small: true)).disabled(busy)
                }
            }
            if let error { ErrorMessageView(error).groupRow(vertical: Space.m) }
        }
        .animation(Motion.expand, value: info.linkCode)
        .task(id: info.linkExpiresAt) {
            ranOut = false
            guard let end = info.linkExpiresAt else { return }
            let left = end.timeIntervalSinceNow
            if left > 0 { try? await Task.sleep(for: .seconds(left)) }
            if !Task.isCancelled { ranOut = true }
        }
    }

    private func codeView(_ message: String) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            Text("Send this message to the app in Slack")
                .font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink)
                .fixedSize(horizontal: false, vertical: true)
            Text(message).font(.acornMono).foregroundStyle(AcornColor.sky).textSelection(.enabled)
            FlowLayout(spacing: Space.s) {
                CopyButton(text: message, title: String(localized: "Copy Message")).buttonStyle(.acornPrimary(small: true))
                if let url = info.openUrl.flatMap(URL.init(string:)) {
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
        if let end = info.linkExpiresAt { s += " " + String(localized: "The code works until \(end.formatted(date: .omitted, time: .shortened)), and only once.") }
        return s
    }

    private func newCode() {
        busy = true
        Task {
            do { try await store.newChannelLink(channel.id); error = nil } catch { self.error = AcornError.from(error) }
            busy = false
        }
    }
}

/// The rows of a Slack channel in its card.
struct SlackCardRows: View {
    var channel: Channel
    var info: SlackInfo
    @Environment(AcornStore.self) private var store
    @State private var error: AcornError?

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if let user = info.user {
                RowDivider()
                SettingsRow(icon: "person.crop.circle", iconTint: AcornColor.plum, title: String(localized: "Your Slack account"),
                            subtitle: user.linkedAt.map { String(localized: "Linked \($0.formatted(.relative(presentation: .named)))")}) {
                    Button("Unlink") { unlink(user) }.buttonStyle(.acornSecondary(small: true))
                }
            }
            RowDivider()
            SlackLinkArea(channel: channel, info: info)
            if let error { ErrorMessageView(error).groupRow(vertical: Space.m) }
            RowDivider()
            toggle(String(localized: "Send notifications to Slack"), String(localized: "Bot notifications and routine results, while no Acorn app is online."), \.sendNotifications) { SlackInput(sendNotifications: $0) }
            RowDivider()
            toggle(String(localized: "Send approvals to Slack"), String(localized: "Also for work you started in the app. Approvals for messages from Slack always go there."), \.sendApprovals) { SlackInput(sendApprovals: $0) }
            RowDivider()
            toggle(String(localized: "Send answers from the app"), String(localized: "Also the bot's answers to what you write in the app."), \.mirrorAll) { SlackInput(mirrorAll: $0) }
            RowDivider()
            toggle(String(localized: "Notifications from all bots"), String(localized: "Not only from \(store.bot(channel.botId)?.name ?? String(localized: "this bot"))."), \.notifyAllBots) { SlackInput(notifyAllBots: $0) }
        }
    }

    private func toggle(_ title: String, _ subtitle: String, _ key: KeyPath<SlackInfo, Bool>, input: @escaping (Bool) -> SlackInput) -> some View {
        SettingsRow(title: title, subtitle: subtitle) {
            Toggle(title, isOn: Binding(get: { info[keyPath: key] }, set: { v in
                Task {
                    do { try await store.saveChannel(id: channel.id, ChannelInput(slack: input(v))) } catch { self.error = AcornError.from(error) }
                }
            }))
            .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
        }
    }

    private func unlink(_ user: LinkedChat) {
        Task { do { try await store.unlinkChannelChat(channel.id, chatId: user.id) } catch { self.error = AcornError.from(error) } }
    }
}
