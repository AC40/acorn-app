import SwiftUI

/// Reads a Telegram bot token out of what was pasted.
enum TelegramToken {
    /// The token itself, also when the whole message of @BotFather was
    /// pasted. Nil when there is none in it.
    static func find(in text: String) -> String? {
        text.firstMatch(of: /(?:^|[^0-9A-Za-z_-])([0-9]{6,}:[A-Za-z0-9_-]{30,})/).map { String($0.1) }
    }
}

/// Make a bot at @BotFather, paste its token (or pick a vault secret), then
/// link a chat.
struct TelegramSetupSheet: View {
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @Environment(\.openURL) private var openURL
    @State private var botId = ""
    @State private var fromVault = false
    @State private var token = ""
    @State private var secretName = ""
    @State private var saving = false
    @State private var error: AcornError?
    @State private var createdId: String?

    static let botFather = URL(string: "https://t.me/BotFather")!

    var created: Channel? { createdId.flatMap { id in store.channels.first { $0.id == id } } }
    var usesVault: Bool { fromVault && !store.secrets.isEmpty }
    var pasted: String { token.trimmingCharacters(in: .whitespacesAndNewlines) }
    /// Something is in the field, and it is no token.
    var looksWrong: Bool { !usesVault && !pasted.isEmpty && TelegramToken.find(in: pasted) == nil }
    var canConnect: Bool {
        !saving && !botId.isEmpty && (usesVault ? !secretName.isEmpty : TelegramToken.find(in: pasted) != nil)
    }

    var body: some View {
        SheetScaffold(String(localized: "Add Telegram"), size: CGSize(width: 540, height: 600), cancelTitle: created == nil ? String(localized: "Cancel") : nil,
                      confirm: created == nil
                        ? SheetConfirm(saving ? String(localized: "Connecting…") : String(localized: "Connect"), disabled: !canConnect, action: connect)
                        : SheetConfirm(created?.telegram?.chats.isEmpty == true ? String(localized: "Finish Later") : String(localized: "Done")) { dismiss() }) {
            if let c = created, let t = c.telegram {
                linkStep(c, t)
            } else {
                form
            }
        }
        .onAppear { if botId.isEmpty { botId = store.bots.first?.id ?? "" } }
    }

    var form: some View {
        Form {
            Section {
                VStack(alignment: .leading, spacing: Space.s) {
                    Text("Open @BotFather in Telegram, press Start and send /newbot. It asks for a name, and for a username that ends in \"bot\". Then it sends you a message with a token.")
                        .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                        .fixedSize(horizontal: false, vertical: true)
                    HStack(spacing: Space.s) {
                        Button("Open @BotFather") { openURL(Self.botFather) }.buttonStyle(.acornSecondary(small: true))
                        Button("Copy /newbot") { Clipboard.copy("/newbot"); Haptics.success() }.buttonStyle(.acornSecondary(small: true))
                    }
                }
            } header: { Text("1. Make a bot in Telegram") }
            Section {
                if !store.secrets.isEmpty {
                    SegmentedChoice(String(localized: "Where it is"), selection: $fromVault, options: [false, true], showsTitle: true) { $0 ? String(localized: "In the vault") : String(localized: "I paste it") }
                }
                if usesVault {
                    PopUpPicker(String(localized: "Secret"), selection: $secretName) {
                        Text("Choose…").tag("")
                        ForEach(store.secrets) { s in Text(s.name).tag(s.name) }
                    }
                } else {
                    SecureField("Token", text: $token, prompt: Text("123456789:AA…"))
                        .autocorrectionDisabled()
                        .accessibilityIdentifier("telegram.token")
                    if looksWrong {
                        Label("That is not a token. It is a number, a colon and a long code, like 123456789:AAE…", systemImage: "exclamationmark.triangle")
                            .font(.acornCaption).foregroundStyle(AcornColor.rust)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
            } header: { Text("2. Give Acorn the token") } footer: {
                Text("You can paste the whole message from @BotFather. Acorn keeps the token in the vault and never shows it again. Give it to nobody else: it controls the Telegram bot.")
            }
            Section {
                if store.bots.isEmpty {
                    Text("Make a bot in Acorn first, then come back.")
                        .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                } else {
                    PopUpPicker(String(localized: "Bot"), selection: $botId) { ForEach(store.bots) { Text($0.name).tag($0.id) } }
                }
            } header: { Text("3. Choose who answers") } footer: {
                Text("Messages from Telegram go to this bot's thread. You can change it later.")
            }
            if let error { Section { ErrorMessageView(error) } }
        }
        .formStyle(.grouped)
    }

    func linkStep(_ c: Channel, _ t: TelegramInfo) -> some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                if let chat = t.chats.first {
                    Label("Linked with \(chat.name.isEmpty ? String(localized: "your chat") : chat.name)", systemImage: "checkmark.circle.fill")
                        .font(.acornHeadline).foregroundStyle(AcornColor.moss)
                        .transition(.pop)
                    Text("Write to @\(t.botUsername) in Telegram. \(store.bot(c.botId)?.name ?? String(localized: "The bot")) answers there.")
                        .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                } else {
                    Text("@\(t.botUsername) is connected. One step is left: link your own Telegram chat. The bot answers only linked chats, so nobody else can use it.")
                        .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                        .fixedSize(horizontal: false, vertical: true)
                    TelegramLinkArea(channel: c, info: t).acornSurface()
                    if let message = c.status.message, c.status.state == .error {
                        Label(message, systemImage: "exclamationmark.triangle")
                            .font(.acornCaption).foregroundStyle(AcornColor.rust)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    Text("You can close this window. The link stays in Settings › Channels.")
                        .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                }
            }
            .padding(24)
            .frame(maxWidth: .infinity, alignment: .leading)
            .animation(Motion.standard, value: t.chats.count)
        }
    }

    func connect() {
        guard canConnect else { return }
        let input = usesVault ? TelegramInput(tokenSecret: secretName) : TelegramInput(token: TelegramToken.find(in: pasted))
        saving = true
        Task {
            do {
                let c = try await store.saveChannel(id: nil, ChannelInput(kind: .telegram, botId: botId, telegram: input))
                token = ""
                Haptics.success()
                withAnimation(Motion.page) { createdId = c.id; error = nil }
            } catch { self.error = AcornError.from(error) }
            saving = false
        }
    }
}

/// The link of a channel: the open one, or a button for a new one when there
/// is none or when it has run out.
struct TelegramLinkArea: View {
    var channel: Channel
    var info: TelegramInfo
    @Environment(AcornStore.self) private var store
    @State private var ranOut = false
    @State private var busy = false
    @State private var error: AcornError?

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if let url = info.linkUrl, let code = info.linkCode, !ranOut {
                TelegramLinkView(url: url, code: code, expiresAt: info.linkExpiresAt, waiting: info.chats.isEmpty)
                    .transition(.reveal)
            } else {
                SettingsRow(title: ranOut ? String(localized: "The link has run out") : info.chats.isEmpty ? String(localized: "No chat is linked") : String(localized: "Link another chat"),
                            subtitle: ranOut ? String(localized: "A link works for 30 minutes and only once.") : String(localized: "Only linked chats can talk to the bot.")) {
                    Button("New Link") { newLink() }.buttonStyle(.acornSecondary(small: true)).disabled(busy)
                }
            }
            if let error { ErrorMessageView(error).padding(Space.m) }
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

    func newLink() {
        busy = true
        Task {
            do { try await store.newChannelLink(channel.id); error = nil } catch { self.error = AcornError.from(error) }
            busy = false
        }
    }
}

/// The one-time link that ties a Telegram chat to the channel.
struct TelegramLinkView: View {
    var url: String
    var code: String
    var expiresAt: Date?
    var waiting: Bool
    @Environment(\.openURL) private var openURL

    var body: some View {
        HStack(alignment: .top, spacing: 16) {
            #if os(macOS)
            if let qr = QRCode.image(for: url) {
                qr.interpolation(.none).resizable().frame(width: 96, height: 96)
                    .padding(6).background(.white, in: RoundedRectangle(cornerRadius: Radius.s))
                    .accessibilityLabel("QR code of the link")
            }
            #endif
            VStack(alignment: .leading, spacing: 6) {
                Text(waiting ? "Open the link in Telegram and press Start" : "Open the link in the other chat and press Start")
                    .font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink)
                    .fixedSize(horizontal: false, vertical: true)
                Text(url).font(.acornMono).foregroundStyle(AcornColor.sky).textSelection(.enabled)
                    .lineLimit(1).truncationMode(.middle)
                HStack(spacing: 8) {
                    if let u = URL(string: url) {
                        Button("Open in Telegram") { openURL(u) }.buttonStyle(.acornPrimary(small: true))
                    }
                    Button("Copy Link") { Clipboard.copy(url); Haptics.success() }.buttonStyle(.acornSecondary(small: true))
                }
                .padding(.vertical, 2)
                Text(hint)
                    .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                    .textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 0)
        }
        .padding(Space.m)
    }

    var hint: String {
        var s = String(localized: "Is there no Start button? Send /start \(code) to the bot.")
        #if os(macOS)
        s = String(localized: "Or scan the code with your phone.") + " " + s
        #endif
        if let expiresAt { s += " " + String(localized: "The link works until \(expiresAt.formatted(date: .omitted, time: .shortened)), and only once.") }
        return s
    }
}
