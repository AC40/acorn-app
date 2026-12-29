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
    var detail: String {
        switch kind {
        case .telegram:
            guard let t = telegram, !t.chats.isEmpty else { return String(localized: "No chat linked yet") }
            let first = t.chats[0].name.isEmpty ? String(localized: "chat \(t.chats[0].id)") : t.chats[0].name
            return t.chats.count > 1 ? String(localized: "Linked with \(first) and \(t.chats.count - 1) more") : String(localized: "Linked with \(first)")
        case .email:
            guard let e = email else { return String(localized: "Email") }
            return e.accountAddress
        case .slack:
            return slack?.user == nil ? String(localized: "No Slack account linked yet") : String(localized: "Slack · linked with your account")
        case .unknown:
            return ""
        }
    }
}

public struct ChannelsView: View {
    @Environment(AcornStore.self) private var store
    @State private var addingTelegram = false
    @State private var addingSlack = false
    @State private var editingEmail: EmailSheetRequest?

    struct EmailSheetRequest: Identifiable {
        var channel: Channel?
        var id: String { channel?.id ?? "new" }
    }

    public init() {}

    public var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            if store.channels.isEmpty {
                EmptyStateView(symbol: "bubble.left.and.bubble.right", title: String(localized: "No channels yet"),
                               message: String(localized: "Connect Telegram, Slack, or email to chat with bots outside Acorn.")) {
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
        .loads {
            await store.refreshChannels()
            await store.refreshSecrets()
        }
        .sheet(isPresented: $addingTelegram) { TelegramSetupSheet() }
        .sheet(isPresented: $addingSlack) { SlackSetupSheet() }
        .sheet(item: $editingEmail) { MailChannelSheet(channel: $0.channel) }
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

struct ChannelCard: View {
    var channelId: String
    var onEdit: (Channel) -> Void
    @Environment(AcornStore.self) private var store
    @State private var busy = false
    @State private var result: ChannelTestResult?
    @State private var error: AcornError?
    @State private var confirmRemove = false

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
                    SettingsRow(title: String(localized: "On"), subtitle: String(localized: "Pause without removing configuration.")) {
                        Toggle("On", isOn: Binding(get: { c.enabled }, set: { save(c, ChannelInput(enabled: $0)) }))
                            .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                            .accessibilityIdentifier("channels.enabled")
                    }
                    if c.kind == .telegram, let t = c.telegram {
                        ChatChannelRows(channel: c, info: t)
                    } else if c.kind == .email, let e = c.email {
                        EmailCardRows(channel: c, info: e)
                    } else if c.kind == .slack, let s = c.slack {
                        ChatChannelRows(channel: c, info: s)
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
                     ? "Stops reading from this Telegram bot. Chat history is kept."
                     : c.kind == .slack ? "Deletes both tokens from Acorn. The Slack app and chat history remain."
                     : "Stops watching this mailbox. Moved emails stay in their folder.")
            }
        }
    }

    func header(_ c: Channel) -> some View {
        HStack(spacing: Space.m) {
            IconTile(symbol: c.symbol, tint: c.tint, size: 28)
            VStack(alignment: .leading, spacing: 2) {
                WrappingName(c.name).font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink)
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
        SettingsRow(title: String(localized: "Bot")) {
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
            SettingsRow(title: info.matchAll ? String(localized: "All email in \(info.watchFolder)") : String(localized: "Bot email in \(info.watchFolder)"),
                        subtitle: info.matchAll ? String(localized: "Use only for a dedicated bot mailbox.") : info.botAddresses.joined(separator: ", "))
            RowDivider()
            SettingsRow(title: String(localized: "Move bot mail to \(info.folder)"), subtitle: info.move ? String(localized: "Moves bot email out of \(info.watchFolder) immediately. Other mail is untouched.") : String(localized: "Leaves messages in place.")) {
                Toggle("Move bot mail", isOn: Binding(get: { info.move }, set: { v in
                    error = nil
                    Task {
                        do { try await store.saveChannel(id: channel.id, ChannelInput(email: EmailInput(move: v))) } catch { self.error = AcornError.from(error) }
                    }
                }))
                .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
            }
            if info.allowedSenders.isEmpty {
                RowDivider()
                SettingsRow(title: String(localized: "Only from you"), subtitle: String(localized: "Matches your addresses in Connections. Edit to allow other senders."))
            } else {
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
                    Image(systemName: "info.circle").foregroundStyle(AcornColor.inkSecondary)
                    Text(fromNote).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                }
                .font(.acornCaption)
                .groupRow(vertical: Space.s + 2)
            } else if let from = info.fromAddress {
                RowDivider()
                SettingsRow(title: String(localized: "Replies from"), subtitle: from + " · " + String(localized: "requires approval to send"))
            }
            if let error { ErrorMessageView(error).padding(Space.m) }
        }
    }

    var stats: String? {
        var parts: [String] = []
        if info.delivered > 0 { parts.append(String(localized: "\(info.delivered) delivered.")) }
        if info.skipped > 0 {
            if let who = info.lastSkippedFrom {
                parts.append(String(localized: "\(info.skipped) not delivered, last from \(who)."))
            } else {
                parts.append(String(localized: "\(info.skipped) not delivered."))
            }
        }
        return parts.isEmpty ? nil : parts.joined(separator: " ")
    }
}

extension EmailInfo {
    func status(_ c: Channel) -> String {
        guard let at = c.status.checkedAt else { return String(localized: "Not checked yet") }
        return String(localized: "Last checked \(at.formatted(.relative(presentation: .named)))")
    }
}

enum PollChoice {
    static func label(_ seconds: Int) -> String {
        seconds == 60 ? String(localized: "Every minute") : seconds > 0 && seconds % 60 == 0 ? String(localized: "Every \(seconds / 60) min") : String(localized: "Every \(seconds) s")
    }
}
