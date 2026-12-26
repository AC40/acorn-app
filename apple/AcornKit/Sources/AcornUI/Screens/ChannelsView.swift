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
        case .connected: return String(localized: "Connected")
        case .connecting: return String(localized: "Connecting")
        case .needsLink: return String(localized: "Waiting for a chat")
        case .needsSignIn: return String(localized: "Sign in again")
        case .error: return String(localized: "Error")
        case .off: return String(localized: "Off")
        case .unknown: return String(localized: "Not checked")
        }
    }
}

extension Channel {
    var symbol: String { kind == .telegram ? "paperplane.fill" : kind == .slack ? "number" : "envelope.fill" }
    var tint: Color { kind == .telegram ? AcornColor.sky : kind == .slack ? AcornColor.plum : AcornColor.amber }
    /// The line under the name: who is linked, or which mailbox is read.
    var detail: String {
        switch kind {
        case .telegram:
            guard let t = telegram, !t.chats.isEmpty else { return String(localized: "No chat linked yet") }
            let first = t.chats[0].name.isEmpty ? String(localized: "chat \(t.chats[0].id)") : t.chats[0].name
            return t.chats.count > 1 ? String(localized: "Linked with \(first) and \(t.chats.count - 1) more") : String(localized: "Linked with \(first)")
        case .email:
            guard let e = email else { return String(localized: "Email") }
            return e.onAccount ? e.accountAddress : String(localized: "Zoho Mail") + " · " + e.accountAddress
        case .slack:
            return slack?.user == nil ? String(localized: "No Slack account linked yet") : String(localized: "Slack · linked with your account")
        case .unknown:
            return ""
        }
    }
}

/// Settings › Channels: talk to bots from Telegram and Slack, and let them read mail
/// sent to them.
public struct ChannelsView: View {
    @Environment(AcornStore.self) private var store
    @State private var addingTelegram = false
    @State private var addingSlack = false
    @State private var editingEmail: EmailSheetRequest?

    struct EmailSheetRequest: Identifiable {
        var channel: Channel?
        /// A new channel over the API of Zoho, for a mailbox without IMAP.
        var zoho = false
        var id: String { channel?.id ?? (zoho ? "zoho" : "new") }
    }

    public init() {}

    public var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            if store.channels.isEmpty {
                EmptyStateView(symbol: "bubble.left.and.bubble.right", title: String(localized: "No channels yet"),
                               message: String(localized: "Add a Telegram bot to chat from your phone, or a mailbox for mail to your bots.")) {
                    FlowLayout(spacing: 8) { addButtons }
                }
                .frame(minHeight: 260)
            } else {
                ForEach(store.channels) { c in
                    ChannelCard(channelId: c.id, onEdit: { editingEmail = EmailSheetRequest(channel: $0) })
                        .transition(.reveal)
                }
                FlowLayout(spacing: 8) { addButtons }
            }
        }
        .animation(Motion.standard, value: store.channels.map(\.id))
        .task {
            await store.refreshChannels()
            await store.refreshSecrets()
            try? await store.refreshMail()
        }
        .sheet(isPresented: $addingTelegram) { TelegramSetupSheet() }
        .sheet(isPresented: $addingSlack) { SlackSetupSheet() }
        .sheet(item: $editingEmail) { req in
            if req.zoho || req.channel?.email?.onAccount == false {
                EmailSetupSheet(channel: req.channel)
            } else {
                MailChannelSheet(channel: req.channel) { editingEmail = EmailSheetRequest(zoho: true) }
            }
        }
        .navigationTitle("Channels")
    }

    @ViewBuilder private var addButtons: some View {
        Button { addingTelegram = true } label: { Label("Add Telegram", systemImage: "paperplane") }
            .buttonStyle(.acornSecondary(small: true))
            .accessibilityIdentifier("channels.addTelegram")
        Button { addingSlack = true } label: { Label("Add Slack", systemImage: "number") }
            .buttonStyle(.acornSecondary(small: true))
            .accessibilityIdentifier("channels.addSlack")
        Button { editingEmail = EmailSheetRequest() } label: { Label("Add Email", systemImage: "envelope") }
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
                            .groupRow(vertical: 0).padding(.bottom, Space.s + 2)
                            .padding(.leading, 40)
                    }
                    RowDivider()
                    botRow(c)
                    RowDivider()
                    SettingsRow(title: String(localized: "On"), subtitle: String(localized: "Turn it off to pause without losing the setup.")) {
                        Toggle("On", isOn: Binding(get: { c.enabled }, set: { save(c, ChannelInput(enabled: $0)) }))
                            .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                            .accessibilityIdentifier("channels.enabled")
                    }
                    if c.kind == .telegram, let t = c.telegram {
                        TelegramCardRows(channel: c, info: t)
                    } else if c.kind == .email, let e = c.email {
                        EmailCardRows(channel: c, info: e)
                    } else if c.kind == .slack, let s = c.slack {
                        SlackCardRows(channel: c, info: s)
                    }
                    RowDivider()
                    actions(c)
                }
                .acornGroup()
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
                     : c.kind == .slack ? "Acorn forgets both tokens. The app stays in Slack until you delete it there, and the bot's thread stays."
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
                    Text(c.enabled ? c.status.state.label : String(localized: "Off"))
                }
                .font(.acornCaption.weight(.medium)).foregroundStyle(AcornColor.inkSecondary)
                if let last = c.status.lastMessageAt {
                    Text(String(localized: "Last message \(last.formatted(.relative(presentation: .named)))"))
                        .font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
                }
            }
        }
        .groupRow(vertical: Space.s + 2)
    }

    func botRow(_ c: Channel) -> some View {
        SettingsRow(title: String(localized: "Bot"), subtitle: c.isChat ? String(localized: "Messages go to this bot's thread.") : String(localized: "Mail goes to this bot's thread.")) {
            PopUpPicker(String(localized: "Bot"), selection: Binding(get: { c.botId }, set: { id in save(c, ChannelInput(botId: id)) })) {
                ForEach(store.bots) { b in Text(b.name).tag(b.id) }
                if store.bot(c.botId) == nil { Text("Deleted bot").tag(c.botId) }
            }
            .labelsHidden().lineLimit(1)
            .accessibilityIdentifier("channels.bot")
        }
    }

    func actions(_ c: Channel) -> some View {
        HStack(spacing: 8) {
            if c.kind == .email && c.email?.onAccount == false && c.status.state == .needsSignIn {
                Button("Sign In Again…") { signingIn = true }
                    .buttonStyle(.acornPrimary(small: true))
            }
            // A test message needs a chat to go to.
            if !c.isChat || c.hasChat {
                Button(c.isChat ? "Send Test" : "Check Now") { test(c) }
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
        .groupRow(vertical: Space.s + 2)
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
                withAnimation(Motion.expand) { result = r; error = nil }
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
        withAnimation(Motion.expand) { error = e; result = nil }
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
                    SettingsRow(icon: "person.crop.circle", iconTint: AcornColor.sky, title: chat.name.isEmpty ? String(localized: "Chat \(chat.id)") : chat.name,
                                subtitle: chat.linkedAt.map { String(localized: "Linked \($0.formatted(.relative(presentation: .named)))")}) {
                        Button("Unlink") { unlink(chat) }.buttonStyle(.acornSecondary(small: true))
                    }
                }
            }
            RowDivider()
            TelegramLinkArea(channel: channel, info: info)
            if let error { ErrorMessageView(error).padding(Space.m) }
            RowDivider()
            toggle(String(localized: "Send notifications to Telegram"), String(localized: "Bot notifications and routine results, while no Acorn app is online."), \.sendNotifications) { TelegramInput(sendNotifications: $0) }
            RowDivider()
            toggle(String(localized: "Send approvals to Telegram"), String(localized: "Also for work you started in the app. Approvals for messages from Telegram always go there."), \.sendApprovals) { TelegramInput(sendApprovals: $0) }
            RowDivider()
            toggle(String(localized: "Send answers from the app"), String(localized: "Also the bot's answers to what you write in the app."), \.mirrorAll) { TelegramInput(mirrorAll: $0) }
            RowDivider()
            toggle(String(localized: "Notifications from all bots"), String(localized: "Not only from \(store.bot(channel.botId)?.name ?? String(localized: "this bot"))."), \.notifyAllBots) { TelegramInput(notifyAllBots: $0) }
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
            SettingsRow(title: String(localized: "Check for new mail"), subtitle: info.status(channel)) {
                Text(PollChoice.label(info.pollSeconds)).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
            }
            RowDivider()
            SettingsRow(title: info.matchAll ? String(localized: "Every mail in \(info.watchFolder)") : String(localized: "Mail to the bot in \(info.watchFolder)"),
                        subtitle: info.matchAll ? String(localized: "For a mailbox that belongs to the bot alone.") : info.botAddresses.joined(separator: ", "))
            RowDivider()
            SettingsRow(title: String(localized: "Move bot mail to \(info.folder)"), subtitle: info.move ? String(localized: "Mail for the bot leaves \(info.watchFolder) at once. Other mail is never touched.") : String(localized: "Mail stays where it is.")) {
                Toggle("Move bot mail", isOn: Binding(get: { info.move }, set: { v in
                    Task {
                        do { try await store.saveChannel(id: channel.id, ChannelInput(email: EmailInput(move: v))) } catch { self.error = AcornError.from(error) }
                    }
                }))
                .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
            }
            if info.onAccount, info.allowedSenders.isEmpty {
                RowDivider()
                SettingsRow(title: String(localized: "Only from you"), subtitle: String(localized: "From the addresses in Connections. Edit the channel to let others write to the bot."))
            } else if !info.allowedSenders.isEmpty {
                RowDivider()
                SettingsRow(title: String(localized: "Only from"), subtitle: info.allowedSenders.joined(separator: ", "))
            }
            if let note = stats {
                RowDivider()
                Text(note).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                    .fixedSize(horizontal: false, vertical: true)
                    .groupRow(vertical: Space.s + 2)
            }
            if let fromNote = info.fromNote {
                RowDivider()
                HStack(alignment: .top, spacing: 8) {
                    Image(systemName: "info.circle").foregroundStyle(info.onAccount ? AcornColor.inkSecondary : AcornColor.amber)
                    Text(fromNote).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                }
                .font(.acornCaption)
                .groupRow(vertical: Space.s + 2)
            } else if let from = info.fromAddress {
                RowDivider()
                SettingsRow(title: String(localized: "Replies from"), subtitle: from + " · " + String(localized: "each mail asks for your approval"))
            }
            if let error { ErrorMessageView(error).padding(Space.m) }
        }
    }

    var stats: String? {
        var parts: [String] = []
        if let n = info.movedAtStart, n > 0 {
            parts.append(n == 1 ? String(localized: "1 mail that was already there was moved to \(info.folder) without delivery.")
                                : String(localized: "\(n) mails that were already there were moved to \(info.folder) without delivery."))
        }
        if info.delivered > 0 { parts.append(String(localized: "\(info.delivered) delivered.")) }
        if info.skipped > 0 {
            if let who = info.lastSkippedFrom {
                parts.append(info.onAccount ? String(localized: "\(info.skipped) not delivered, last from \(who).") : String(localized: "\(info.skipped) skipped because the sender is not allowed, last from \(who)."))
            } else {
                parts.append(info.onAccount ? String(localized: "\(info.skipped) not delivered.") : String(localized: "\(info.skipped) skipped because the sender is not allowed."))
            }
        }
        return parts.isEmpty ? nil : parts.joined(separator: " ")
    }
}

extension EmailInfo {
    /// When the mailbox was last checked.
    func status(_ c: Channel) -> String {
        guard let at = c.status.checkedAt else { return String(localized: "Not checked yet") }
        return String(localized: "Last checked \(at.formatted(.relative(presentation: .named)))")
    }
}

enum PollChoice {
    static let options = [30, 60, 120, 300, 900]
    static func label(_ seconds: Int) -> String {
        seconds == 60 ? String(localized: "Every minute") : seconds > 0 && seconds % 60 == 0 ? String(localized: "Every \(seconds / 60) min") : String(localized: "Every \(seconds) s")
    }
    static func title(_ seconds: Int) -> String {
        seconds < 60 ? String(localized: "Every \(seconds) seconds") : seconds == 60 ? String(localized: "Every minute") : String(localized: "Every \(seconds / 60) minutes")
    }
}

// MARK: - Add or edit email

/// The form for the API of Zoho Mail. Every other mailbox: MailChannelSheet.
struct EmailSetupSheet: View {
    var channel: Channel?
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss

    @State private var botId = ""
    /// Nil for one this app does not know; it stays as it is then.
    @State private var dataCenter: ZohoDataCenter? = .eu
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
        SheetScaffold(isNew ? String(localized: "Add Zoho Mail") : String(localized: "Edit Email"), size: CGSize(width: 560, height: 680),
                      confirm: SheetConfirm(isNew ? String(localized: "Connect") : String(localized: "Save"), disabled: !canSave, action: save)) {
            Form {
                Section {
                    PopUpPicker(String(localized: "Bot"), selection: $botId) { ForEach(store.bots) { Text($0.name).tag($0.id) } }
                    LabeledContent("Service", value: String(localized: "Zoho Mail"))
                    PopUpPicker(String(localized: "Data center"), selection: $dataCenter) {
                        if dataCenter == nil, let own = channel?.email?.dataCenter { Text(own).tag(ZohoDataCenter?.none) }
                        ForEach(ZohoDataCenter.allCases) { Text($0.title).tag(Optional($0)) }
                    }
                } footer: {
                    Text("Pick where your Zoho account lives. Accounts made in Germany are usually in Europe.")
                }
                Section {
                    TextField("Client ID", text: $clientId, prompt: Text("1000.ABC…")).autocorrectionDisabled()
                    SegmentedChoice(String(localized: "Client secret"), selection: $secretFromVault, options: [false, true], showsTitle: true) { $0 ? String(localized: "From the vault") : String(localized: "Paste") }
                    if secretFromVault {
                        PopUpPicker(String(localized: "Secret"), selection: $clientSecretName) {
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
                        if let dataCenter { Link("Open the Zoho API Console", destination: dataCenter.consoleURL) }
                    }
                }
                Section {
                    TextField("Account", text: $accountAddress, prompt: Text("Main address of the Zoho login"))
                        .autocorrectionDisabled()
                    Toggle("Every mail in this mailbox", isOn: $matchAll).tint(AcornColor.moss)
                    if !matchAll {
                        FormTextArea(String(localized: "Bot addresses"), text: $botAddresses, prompt: "bot@example.com", lines: 1...3)
                    }
                    TextField("Watch folder", text: $watchFolder, prompt: Text("Inbox"))
                    Toggle("Move bot mail to a folder", isOn: $move).tint(AcornColor.moss)
                    if move {
                        TextField("Folder", text: $folder, prompt: Text("Acorn"))
                    }
                    PopUpPicker(String(localized: "Check"), selection: $pollSeconds) {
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
                    FormTextArea(String(localized: "Only from"), text: $allowedSenders, prompt: String(localized: "Leave empty to accept mail from anyone"), lines: 1...3)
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
            dataCenter = ZohoDataCenter(rawValue: e.dataCenter)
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
        var input = EmailInput(provider: "zoho", dataCenter: dataCenter?.rawValue, accountAddress: trimmed(accountAddress).isEmpty ? nil : trimmed(accountAddress),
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

    private var dataCenter: ZohoDataCenter? { channel.email.flatMap { ZohoDataCenter(rawValue: $0.dataCenter) } }

    var body: some View {
        SheetScaffold(String(localized: "Sign In Again"), size: CGSize(width: 500, height: 380),
                      confirm: SheetConfirm(String(localized: "Sign in"), disabled: saving || grantCode.trimmingCharacters(in: .whitespaces).isEmpty, action: signIn)) {
            Form {
                Section {
                    SecureField("Code", text: $grantCode, prompt: Text("1000.…"))
                } footer: {
                    VStack(alignment: .leading, spacing: 6) {
                        Text("Zoho no longer accepts Acorn's sign-in for \(channel.email?.accountAddress ?? String(localized: "this mailbox")). In the Zoho API Console, open your Self Client, generate a new code with the same scopes, and paste it here.")
                        Text(ZohoDataCenter.scopes).font(.acornMono).textSelection(.enabled)
                        if let dataCenter { Link("Open the Zoho API Console", destination: dataCenter.consoleURL) }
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
