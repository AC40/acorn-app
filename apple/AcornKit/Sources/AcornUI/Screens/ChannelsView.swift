import SwiftUI

extension ChannelState {
    var color: Color {
        switch self {
        case .connected: return AcornColor.moss
        case .needsLink, .needsSignIn: return AcornColor.amber
        case .error: return AcornColor.rust
        case .connecting, .off, .unknown: return AcornColor.inkTertiary
        }
    }
    var label: String {
        switch self {
        case .connected: return "Connected"
        case .connecting: return "Connecting"
        case .needsLink: return "Waiting for a chat"
        case .needsSignIn: return "Sign in again"
        case .error: return "Error"
        case .off: return "Off"
        case .unknown: return "Not checked"
        }
    }
}

extension Channel {
    var symbol: String { kind == .telegram ? "paperplane.fill" : "envelope.fill" }
    var tint: Color { kind == .telegram ? AcornColor.sky : AcornColor.amber }
    /// The line under the name: who is linked, or which mailbox is read.
    var detail: String {
        switch kind {
        case .telegram:
            guard let t = telegram, !t.chats.isEmpty else { return "No chat linked yet" }
            return "Linked with " + t.chats.map { $0.name.isEmpty ? "chat \($0.id)" : $0.name }.joined(separator: ", ")
        case .email:
            guard let e = email else { return "Email" }
            return "Zoho Mail · " + e.accountAddress
        case .unknown:
            return ""
        }
    }
}

/// Settings › Channels: talk to bots from Telegram, and let them read mail
/// sent to them.
public struct ChannelsView: View {
    @Environment(AcornStore.self) private var store
    @State private var addingTelegram = false
    @State private var editingEmail: EmailSheetRequest?

    struct EmailSheetRequest: Identifiable {
        var channel: Channel?
        var id: String { channel?.id ?? "new" }
    }

    public init() {}

    public var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            Text("Talk to a bot from Telegram, or let it read the mail sent to it. Messages land in the bot's thread, and its answers go back the same way.")
                .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                .fixedSize(horizontal: false, vertical: true)
            if store.channelsUnsupported {
                EmptyStateView(symbol: "bubble.left.and.bubble.right", title: "Not on this server yet",
                               message: "Update the Acorn server to use Telegram and email.")
                    .frame(minHeight: 220)
            } else if store.channels.isEmpty {
                EmptyStateView(symbol: "bubble.left.and.bubble.right", title: "No channels yet",
                               message: "Add a Telegram bot to chat from your phone, or a mailbox for mail to your bots.") {
                    HStack(spacing: 8) { addButtons(primary: true) }
                }
                .frame(minHeight: 260)
            } else {
                ForEach(store.channels) { c in
                    ChannelCard(channelId: c.id, onEdit: { editingEmail = EmailSheetRequest(channel: $0) })
                        .transition(.reveal)
                }
                HStack(spacing: 8) { addButtons(primary: false) }
            }
        }
        .animation(Motion.gentle(Motion.standard), value: store.channels.map(\.id))
        .task {
            await store.refreshChannels()
            await store.refreshSecrets()
        }
        .sheet(isPresented: $addingTelegram) { TelegramSetupSheet() }
        .sheet(item: $editingEmail) { req in EmailSetupSheet(channel: req.channel) }
        .navigationTitle("Channels")
    }

    @ViewBuilder func addButtons(primary: Bool) -> some View {
        Button { addingTelegram = true } label: { Label("Add Telegram", systemImage: "paperplane") }
            .buttonStyle(.acornSecondary(small: true))
            .accessibilityIdentifier("channels.addTelegram")
        Button { editingEmail = EmailSheetRequest(channel: nil) } label: { Label("Add Email", systemImage: "envelope") }
            .buttonStyle(.acornSecondary(small: true))
            .accessibilityIdentifier("channels.addEmail")
    }
}

// MARK: - Card

struct ChannelCard: View {
    var channelId: String
    var onEdit: (Channel) -> Void
    @Environment(AcornStore.self) private var store
    @State private var busy = false
    @State private var result: ChannelTestResult?
    @State private var error: AcornError?
    @State private var confirmRemove = false
    @State private var signingIn = false

    var channel: Channel? { store.channels.first { $0.id == channelId } }

    var body: some View {
        if let c = channel {
            VStack(alignment: .leading, spacing: Space.s) {
                VStack(alignment: .leading, spacing: 0) {
                    header(c)
                    if let msg = c.status.message, !msg.isEmpty {
                        Text(msg).font(.acornCaption)
                            .foregroundStyle(c.status.state == .error || c.status.state == .needsSignIn ? c.status.state.color : AcornColor.inkSecondary)
                            .fixedSize(horizontal: false, vertical: true)
                            .padding(.horizontal, Space.m).padding(.bottom, Space.s + 2)
                            .padding(.leading, 40)
                    }
                    RowDivider()
                    botRow(c)
                    RowDivider()
                    SettingsRow(title: "On", subtitle: "Turn it off to pause without losing the setup.") {
                        Toggle("On", isOn: Binding(get: { c.enabled }, set: { save(c, ChannelInput(enabled: $0)) }))
                            .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                            .accessibilityIdentifier("channels.enabled")
                    }
                    if c.kind == .telegram, let t = c.telegram {
                        TelegramCardRows(channel: c, info: t)
                    } else if c.kind == .email, let e = c.email {
                        EmailCardRows(channel: c, info: e)
                    }
                    RowDivider()
                    actions(c)
                }
                .acornSurface()
                if let result {
                    Label(result.message, systemImage: result.ok ? "checkmark.circle" : "exclamationmark.triangle")
                        .font(.acornCaption).foregroundStyle(result.ok ? AcornColor.moss : AcornColor.rust)
                        .fixedSize(horizontal: false, vertical: true)
                        .padding(.horizontal, Space.xs)
                        .transition(.reveal)
                }
                if let error { ErrorMessageView(error).transition(.reveal) }
            }
            .accessibilityIdentifier("channels.card.\(c.id)")
            .confirmationDialog("Remove \(c.name)?", isPresented: $confirmRemove, titleVisibility: .visible) {
                Button("Remove", role: .destructive) { remove(c) }
            } message: {
                Text(c.kind == .telegram
                     ? "Acorn stops reading this Telegram bot. The bot's thread stays."
                     : "Acorn stops reading this mailbox. Mail that was moved stays in its folder.")
            }
            .sheet(isPresented: $signingIn) { ZohoSignInSheet(channel: c) }
        }
    }

    func header(_ c: Channel) -> some View {
        HStack(spacing: Space.m) {
            IconTile(symbol: c.symbol, tint: c.tint, size: 28)
            VStack(alignment: .leading, spacing: 2) {
                Text(c.name).font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink)
                Text(c.detail).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1).truncationMode(.middle)
            }
            Spacer(minLength: Space.s)
            VStack(alignment: .trailing, spacing: 2) {
                HStack(spacing: 5) {
                    Circle().fill(c.enabled ? c.status.state.color : AcornColor.inkTertiary).frame(width: 6, height: 6)
                    Text(c.enabled ? c.status.state.label : "Off")
                }
                .font(.acornCaption.weight(.medium)).foregroundStyle(AcornColor.inkSecondary)
                if let last = c.status.lastMessageAt {
                    Text("Last message " + last.formatted(.relative(presentation: .named)))
                        .font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
                }
            }
        }
        .padding(.horizontal, Space.m).padding(.vertical, Space.s + 2)
    }

    func botRow(_ c: Channel) -> some View {
        SettingsRow(title: "Bot", subtitle: c.kind == .telegram ? "Messages go to this bot's thread." : "Mail goes to this bot's thread.") {
            PopUpPicker("Bot", selection: Binding(get: { c.botId }, set: { id in save(c, ChannelInput(botId: id)) })) {
                ForEach(store.bots) { b in Text(b.name).tag(b.id) }
                if store.bot(c.botId) == nil { Text("Deleted bot").tag(c.botId) }
            }
            .labelsHidden().fixedSize()
            .accessibilityIdentifier("channels.bot")
        }
    }

    func actions(_ c: Channel) -> some View {
        HStack(spacing: 8) {
            if c.kind == .email && c.status.state == .needsSignIn {
                Button("Sign In Again…") { signingIn = true }
                    .buttonStyle(.acornPrimary(small: true))
            }
            // A test message needs a chat to go to.
            if c.kind != .telegram || c.telegram?.chats.isEmpty == false {
                Button(c.kind == .telegram ? "Send Test" : "Check Now") { test(c) }
                    .buttonStyle(.acornSecondary(small: true))
                    .disabled(busy || !c.enabled)
            }
            if c.kind == .email {
                Button("Edit…") { onEdit(c) }.buttonStyle(.acornSecondary(small: true))
            }
            if busy { ProgressView().controlSize(.small) }
            Spacer()
            Button("Remove…") { confirmRemove = true }
                .buttonStyle(.acornSecondary(small: true, tint: AcornColor.rust))
        }
        .padding(.horizontal, Space.m).padding(.vertical, Space.s + 2)
    }

    func save(_ c: Channel, _ input: ChannelInput) {
        Task {
            do {
                try await store.saveChannel(id: c.id, input)
                Motion.toggle(opening: false) { error = nil }
            } catch { show(AcornError.from(error)) }
        }
    }

    func test(_ c: Channel) {
        busy = true
        Task {
            do {
                let r = try await store.testChannel(c.id)
                withAnimation(Motion.gentle(Motion.expand)) { result = r; error = nil }
                if r.ok { Haptics.success() } else { Haptics.warning() }
            } catch { show(AcornError.from(error)) }
            busy = false
        }
    }

    func remove(_ c: Channel) {
        Task {
            do { try await store.deleteChannel(c.id) } catch { show(AcornError.from(error)) }
        }
    }

    func show(_ e: AcornError) {
        withAnimation(Motion.gentle(Motion.expand)) { error = e; result = nil }
    }
}

// MARK: - Telegram rows

struct TelegramCardRows: View {
    var channel: Channel
    var info: TelegramInfo
    @Environment(AcornStore.self) private var store
    @State private var error: AcornError?

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if !info.chats.isEmpty {
                RowDivider()
                ForEach(Array(info.chats.enumerated()), id: \.element.id) { idx, chat in
                    if idx > 0 { RowDivider(inset: 52) }
                    SettingsRow(icon: "person.crop.circle", iconTint: AcornColor.sky, title: chat.name.isEmpty ? "Chat \(chat.id)" : chat.name,
                                subtitle: chat.linkedAt.map { "Linked " + $0.formatted(.relative(presentation: .named)) }) {
                        Button("Unlink") { unlink(chat) }.buttonStyle(.acornSecondary(small: true))
                    }
                }
            }
            RowDivider()
            TelegramLinkArea(channel: channel, info: info)
            if let error { ErrorMessageView(error).padding(Space.m) }
            RowDivider()
            toggle("Send notifications to Telegram", "Bot notifications and routine results.", \.sendNotifications) { TelegramInput(sendNotifications: $0) }
            RowDivider()
            toggle("Send approvals to Telegram", "Also for work you started in the app. Approvals for messages from Telegram always go there.", \.sendApprovals) { TelegramInput(sendApprovals: $0) }
            RowDivider()
            toggle("Mirror the whole conversation", "Also send what you write in the app and the bot's answers to it.", \.mirrorAll) { TelegramInput(mirrorAll: $0) }
            RowDivider()
            toggle("Notifications from all bots", "Not only from \(store.bot(channel.botId)?.name ?? "this bot").", \.notifyAllBots) { TelegramInput(notifyAllBots: $0) }
        }
    }

    func toggle(_ title: String, _ subtitle: String, _ key: KeyPath<TelegramInfo, Bool>, input: @escaping (Bool) -> TelegramInput) -> some View {
        SettingsRow(title: title, subtitle: subtitle) {
            Toggle(title, isOn: Binding(get: { info[keyPath: key] }, set: { v in
                Task {
                    do { try await store.saveChannel(id: channel.id, ChannelInput(telegram: input(v))) } catch { self.error = AcornError.from(error) }
                }
            }))
            .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
        }
    }

    func unlink(_ chat: LinkedChat) {
        Task { do { try await store.unlinkChannelChat(channel.id, chatId: chat.id) } catch { self.error = AcornError.from(error) } }
    }
}

// MARK: - Email rows

struct EmailCardRows: View {
    var channel: Channel
    var info: EmailInfo
    @Environment(AcornStore.self) private var store
    @State private var error: AcornError?

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            RowDivider()
            SettingsRow(title: "Check for new mail", subtitle: info.status(channel)) {
                Text("Every \(PollChoice.label(info.pollSeconds))").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
            }
            RowDivider()
            SettingsRow(title: info.matchAll ? "Every mail in \(info.watchFolder)" : "Mail to the bot in \(info.watchFolder)",
                        subtitle: info.matchAll ? "For a mailbox that belongs to the bot alone." : info.botAddresses.joined(separator: ", "))
            RowDivider()
            SettingsRow(title: "Move bot mail to \(info.folder)", subtitle: info.move ? "Mail for the bot leaves \(info.watchFolder) at once. Other mail is never touched." : "Mail stays where it is.") {
                Toggle("Move bot mail", isOn: Binding(get: { info.move }, set: { v in
                    Task {
                        do { try await store.saveChannel(id: channel.id, ChannelInput(email: EmailInput(move: v))) } catch { self.error = AcornError.from(error) }
                    }
                }))
                .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
            }
            if !info.allowedSenders.isEmpty {
                RowDivider()
                SettingsRow(title: "Only from", subtitle: info.allowedSenders.joined(separator: ", "))
            }
            if let note = stats {
                RowDivider()
                Text(note).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.horizontal, Space.m).padding(.vertical, Space.s + 2)
            }
            if let fromNote = info.fromNote {
                RowDivider()
                HStack(alignment: .top, spacing: 8) {
                    Image(systemName: "info.circle").foregroundStyle(AcornColor.amber)
                    Text(fromNote).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                }
                .font(.acornCaption)
                .padding(.horizontal, Space.m).padding(.vertical, Space.s + 2)
            } else if let from = info.fromAddress {
                RowDivider()
                SettingsRow(title: "Replies from", subtitle: from + " · each mail asks for your approval")
            }
            if let error { ErrorMessageView(error).padding(Space.m) }
        }
    }

    var stats: String? {
        var parts: [String] = []
        if let n = info.movedAtStart, n > 0 {
            parts.append(n == 1 ? "1 mail that was already there was moved to \(info.folder) without delivery."
                                : "\(n) mails that were already there were moved to \(info.folder) without delivery.")
        }
        if info.delivered > 0 { parts.append("\(info.delivered) delivered.") }
        if info.skipped > 0 {
            let who = info.lastSkippedFrom.map { ", last from \($0)" } ?? ""
            parts.append("\(info.skipped) skipped because the sender is not allowed\(who).")
        }
        return parts.isEmpty ? nil : parts.joined(separator: " ")
    }
}

extension EmailInfo {
    /// When the mailbox was last checked.
    func status(_ c: Channel) -> String {
        guard let at = c.status.checkedAt else { return "Not checked yet" }
        return "Last checked " + at.formatted(.relative(presentation: .named))
    }
}

enum PollChoice {
    static let options = [30, 60, 120, 300, 900]
    static func label(_ seconds: Int) -> String {
        seconds < 60 ? "\(seconds) s" : seconds % 60 == 0 ? (seconds == 60 ? "minute" : "\(seconds / 60) min") : "\(seconds) s"
    }
    static func title(_ seconds: Int) -> String {
        seconds < 60 ? "Every \(seconds) seconds" : seconds == 60 ? "Every minute" : "Every \(seconds / 60) minutes"
    }
}

// MARK: - Add or edit email

/// The Zoho Mail form. Zoho (through its API) is the only provider today.
struct EmailSetupSheet: View {
    var channel: Channel?
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss

    @State private var botId = ""
    @State private var dataCenter: ZohoDataCenter = .eu
    @State private var clientId = ""
    @State private var secretFromVault = false
    @State private var clientSecret = ""
    @State private var clientSecretName = ""
    @State private var grantCode = ""
    @State private var accountAddress = ""
    @State private var botAddresses = ""
    @State private var matchAll = false
    @State private var watchFolder = "Inbox"
    @State private var move = true
    @State private var folder = "Acorn"
    @State private var pollSeconds = 60
    @State private var allowedSenders = ""
    @State private var saving = false
    @State private var error: AcornError?

    var isNew: Bool { channel == nil }

    static func list(_ s: String) -> [String] {
        s.split(whereSeparator: { $0 == "," || $0 == "\n" || $0 == " " || $0 == ";" })
            .map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
    }

    var canSave: Bool {
        guard !saving, !botId.isEmpty, !clientId.trimmingCharacters(in: .whitespaces).isEmpty else { return false }
        if !matchAll && Self.list(botAddresses).isEmpty { return false }
        if isNew {
            if secretFromVault ? clientSecretName.isEmpty : clientSecret.isEmpty { return false }
            if grantCode.trimmingCharacters(in: .whitespaces).isEmpty { return false }
        }
        return true
    }

    var body: some View {
        SheetScaffold(isNew ? "Add Email" : "Edit Email", size: CGSize(width: 560, height: 680),
                      confirm: SheetConfirm(isNew ? "Connect" : "Save", disabled: !canSave, action: save)) {
            Form {
                Section {
                    PopUpPicker("Bot", selection: $botId) { ForEach(store.bots) { Text($0.name).tag($0.id) } }
                    LabeledContent("Service", value: "Zoho Mail")
                    PopUpPicker("Data center", selection: $dataCenter) {
                        ForEach(ZohoDataCenter.allCases) { Text($0.title).tag($0) }
                    }
                } footer: {
                    Text("Pick where your Zoho account lives. Accounts made in Germany are usually in Europe.")
                }
                Section {
                    TextField("Client ID", text: $clientId, prompt: Text("1000.ABC…")).autocorrectionDisabled()
                    SegmentedChoice("Client secret", selection: $secretFromVault, options: [false, true], showsTitle: true) { $0 ? "From the vault" : "Paste" }
                    if secretFromVault {
                        PopUpPicker("Secret", selection: $clientSecretName) {
                            Text("Choose…").tag("")
                            ForEach(store.secrets) { s in Text(s.name).tag(s.name) }
                        }
                    } else {
                        SecureField("Client secret", text: $clientSecret, prompt: Text(isNew ? "Paste the client secret" : "Leave empty to keep it"))
                    }
                    SecureField(isNew ? "Code" : "New code", text: $grantCode, prompt: Text(isNew ? "1000.…" : "Only to sign in again"))
                } header: {
                    Text("Sign in")
                } footer: {
                    VStack(alignment: .leading, spacing: 6) {
                        Text("In the Zoho API Console, add a Self Client and copy its client ID and secret. Under Generate Code, enter the scopes below, choose 10 minutes, and paste the code here within those 10 minutes.")
                        HStack(spacing: 6) {
                            Text(ZohoDataCenter.scopes).font(.acornMono).textSelection(.enabled).lineLimit(1).truncationMode(.middle)
                            Button("Copy") { Clipboard.copy(ZohoDataCenter.scopes); Haptics.success() }
                                .buttonStyle(.acornSecondary(small: true))
                        }
                        Link("Open the Zoho API Console", destination: dataCenter.consoleURL)
                    }
                }
                Section {
                    TextField("Account", text: $accountAddress, prompt: Text("Main address of the Zoho login"))
                        .autocorrectionDisabled()
                    Toggle("Every mail in this mailbox", isOn: $matchAll).tint(AcornColor.moss)
                    if !matchAll {
                        FormTextArea("Bot addresses", text: $botAddresses, prompt: "bot@example.com", lines: 1...3)
                    }
                    TextField("Watch folder", text: $watchFolder, prompt: Text("Inbox"))
                    Toggle("Move bot mail to a folder", isOn: $move).tint(AcornColor.moss)
                    if move {
                        TextField("Folder", text: $folder, prompt: Text("Acorn"))
                    }
                    PopUpPicker("Check", selection: $pollSeconds) {
                        ForEach(PollChoice.options + (PollChoice.options.contains(pollSeconds) ? [] : [pollSeconds]), id: \.self) {
                            Text(PollChoice.title($0)).tag($0)
                        }
                    }
                } header: {
                    Text("Mail")
                } footer: {
                    Text(matchAll
                         ? "Only for a mailbox that belongs to the bot alone: every new mail goes to the bot."
                         : "New mail to these addresses goes to the bot, also plus-addresses like bot+news@…. Use * for many, like *@bots.example.com. Other mail is never touched. At the first check, mail that is already there is moved but not delivered.")
                }
                Section {
                    FormTextArea("Only from", text: $allowedSenders, prompt: "Leave empty to accept mail from anyone", lines: 1...3)
                } footer: {
                    Text("Senders whose mail is delivered, like you@example.com or *@example.com. Other mail for the bot is moved but not delivered. Answers always ask for your approval.")
                }
                if let error { Section { ErrorMessageView(error) } }
            }
            .formStyle(.grouped)
        }
        .onAppear(perform: load)
    }

    func load() {
        if let c = channel, let e = c.email {
            botId = c.botId
            dataCenter = ZohoDataCenter(rawValue: e.dataCenter) ?? .eu
            clientId = e.clientId
            clientSecretName = e.clientSecretSecret
            secretFromVault = false
            accountAddress = e.accountAddress
            botAddresses = e.botAddresses.joined(separator: ", ")
            matchAll = e.matchAll
            watchFolder = e.watchFolder.isEmpty ? "Inbox" : e.watchFolder
            move = e.move
            folder = e.folder.isEmpty ? "Acorn" : e.folder
            pollSeconds = e.pollSeconds > 0 ? e.pollSeconds : 60
            allowedSenders = e.allowedSenders.joined(separator: ", ")
        } else if botId.isEmpty {
            botId = store.bots.first?.id ?? ""
        }
    }

    func save() {
        saving = true
        let trimmed = { (s: String) in s.trimmingCharacters(in: .whitespacesAndNewlines) }
        var input = EmailInput(provider: "zoho", dataCenter: dataCenter.rawValue, accountAddress: trimmed(accountAddress).isEmpty ? nil : trimmed(accountAddress),
                               botAddresses: Self.list(botAddresses), matchAll: matchAll,
                               watchFolder: trimmed(watchFolder).isEmpty ? "Inbox" : trimmed(watchFolder), folder: trimmed(folder).isEmpty ? "Acorn" : trimmed(folder),
                               move: move, pollSeconds: pollSeconds, allowedSenders: Self.list(allowedSenders), clientId: trimmed(clientId))
        if secretFromVault {
            input.clientSecretSecret = clientSecretName
        } else if !clientSecret.isEmpty {
            input.clientSecret = trimmed(clientSecret)
        }
        if !trimmed(grantCode).isEmpty { input.grantCode = trimmed(grantCode) }
        Task {
            do {
                if let c = channel {
                    try await store.saveChannel(id: c.id, ChannelInput(botId: botId, email: input))
                } else {
                    try await store.saveChannel(id: nil, ChannelInput(kind: .email, botId: botId, email: input))
                }
                clientSecret = ""; grantCode = ""
                Haptics.success()
                dismiss()
            } catch { self.error = AcornError.from(error) }
            saving = false
        }
    }
}

/// Email: a new Zoho code when the old sign-in stopped working.
struct ZohoSignInSheet: View {
    var channel: Channel
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var grantCode = ""
    @State private var saving = false
    @State private var error: AcornError?

    var dataCenter: ZohoDataCenter { ZohoDataCenter(rawValue: channel.email?.dataCenter ?? "eu") ?? .eu }

    var body: some View {
        SheetScaffold("Sign In Again", size: CGSize(width: 500, height: 380),
                      confirm: SheetConfirm("Sign in", disabled: saving || grantCode.trimmingCharacters(in: .whitespaces).isEmpty, action: signIn)) {
            Form {
                Section {
                    SecureField("Code", text: $grantCode, prompt: Text("1000.…"))
                } footer: {
                    VStack(alignment: .leading, spacing: 6) {
                        Text("Zoho no longer accepts Acorn's sign-in for \(channel.email?.accountAddress ?? "this mailbox"). In the Zoho API Console, open your Self Client, generate a new code with the same scopes, and paste it here.")
                        Text(ZohoDataCenter.scopes).font(.acornMono).textSelection(.enabled)
                        Link("Open the Zoho API Console", destination: dataCenter.consoleURL)
                    }
                }
                if let error { Section { ErrorMessageView(error) } }
            }
            .formStyle(.grouped)
        }
    }

    func signIn() {
        saving = true
        Task {
            do {
                try await store.channelSignIn(channel.id, EmailInput(grantCode: grantCode.trimmingCharacters(in: .whitespacesAndNewlines)))
                grantCode = ""
                Haptics.success()
                dismiss()
            } catch { self.error = AcornError.from(error) }
            saving = false
        }
    }
}
