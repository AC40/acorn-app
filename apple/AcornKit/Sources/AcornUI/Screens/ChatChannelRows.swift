import SwiftUI

// Telegram and Slack are the same kind of channel: linked accounts, a one-time
// link for a new one, and four switches. Here is what both show; what differs
// is in `ChatChannelInfo`.

/// A switch in the card of a chat channel.
enum ChatSwitch: CaseIterable {
    case notifications, approvals, answers, allBots
}

/// A title with the line under it.
struct RowWords {
    var title: String
    var text: String
}

protocol ChatChannelInfo {
    associatedtype LinkView: View
    /// Who can write to the bot through it.
    var linked: [LinkedChat] { get }
    var linkCode: String? { get }
    var linkExpiresAt: Date? { get }
    /// The link that is open; nil when there is none.
    var linkView: LinkView? { get }
    /// What stands there without one.
    var noLink: RowWords { get }
    static var linkRanOut: RowWords { get }
    static var newLink: String { get }

    static var tint: Color { get }
    func name(of chat: LinkedChat) -> String
    static func words(_ s: ChatSwitch, bot: String) -> RowWords
    var sendNotifications: Bool { get }
    var sendApprovals: Bool { get }
    var mirrorAll: Bool { get }
    var notifyAllBots: Bool { get }
    static func turning(_ s: ChatSwitch, on: Bool) -> ChannelInput
}

extension ChatChannelInfo {
    func isOn(_ s: ChatSwitch) -> Bool {
        switch s {
        case .notifications: sendNotifications
        case .approvals: sendApprovals
        case .answers: mirrorAll
        case .allBots: notifyAllBots
        }
    }
}

/// The open link of a chat channel, or a button for a new one when there is
/// none or when it has run out.
struct ChatLinkArea<Info: ChatChannelInfo>: View {
    var channel: Channel
    var info: Info
    @Environment(AcornStore.self) private var store
    @State private var ranOut = false
    @State private var busy = false
    @State private var error: AcornError?

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            if let link = info.linkView, !ranOut {
                link.transition(.reveal)
            } else {
                let words = ranOut ? Info.linkRanOut : info.noLink
                SettingsRow(title: words.title, subtitle: words.text) {
                    Button(Info.newLink, action: renew).buttonStyle(.acornSecondary(small: true)).disabled(busy)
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

    private func renew() {
        busy = true
        error = nil
        Task {
            do { try await store.newChannelLink(channel.id) } catch { self.error = AcornError.from(error) }
            busy = false
        }
    }
}

/// The rows of a chat channel in its card.
struct ChatChannelRows<Info: ChatChannelInfo>: View {
    var channel: Channel
    var info: Info
    @Environment(AcornStore.self) private var store
    @State private var error: AcornError?

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            ForEach(Array(info.linked.enumerated()), id: \.element.id) { i, chat in
                RowDivider(inset: i == 0 ? Space.m : 52)
                SettingsRow(icon: "person.crop.circle", iconTint: Info.tint, title: info.name(of: chat),
                            subtitle: chat.linkedAt.map { String(localized: "Linked \($0.formatted(.relative(presentation: .named)))")}) {
                    Button("Unlink") { run { try await store.unlinkChannelChat(channel.id, chatId: chat.id) } }.buttonStyle(.acornSecondary(small: true))
                }
            }
            RowDivider()
            ChatLinkArea(channel: channel, info: info)
            if let error { ErrorMessageView(error).groupRow(vertical: Space.m) }
            ForEach(ChatSwitch.allCases, id: \.self) { s in
                RowDivider()
                toggle(s)
            }
        }
    }

    private func toggle(_ s: ChatSwitch) -> some View {
        let words = Info.words(s, bot: store.bot(channel.botId)?.name ?? String(localized: "this bot"))
        return SettingsRow(title: words.title, subtitle: words.text) {
            Toggle(words.title, isOn: Binding(get: { info.isOn(s) }, set: { v in
                run { try await store.saveChannel(id: channel.id, Info.turning(s, on: v)) }
            }))
            .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
        }
    }

    private func run(_ work: @escaping () async throws -> Void) {
        error = nil
        Task { do { try await work() } catch { self.error = AcornError.from(error) } }
    }
}

// MARK: - The two

private extension ChatSwitch {
    /// Two of the switches read the same for both channels.
    static let answersWords = RowWords(title: String(localized: "Send answers from the app"), text: String(localized: "Also the bot's answers to what you write in the app."))
    static func allBotsWords(_ bot: String) -> RowWords { RowWords(title: String(localized: "Notifications from all bots"), text: String(localized: "Not only from \(bot).")) }
}

extension TelegramInfo: ChatChannelInfo {
    var linked: [LinkedChat] { chats }
    var linkView: TelegramLinkView? {
        guard let linkUrl, let linkCode else { return nil }
        return TelegramLinkView(url: linkUrl, code: linkCode, expiresAt: linkExpiresAt, waiting: chats.isEmpty)
    }
    var noLink: RowWords {
        RowWords(title: chats.isEmpty ? String(localized: "No chat is linked") : String(localized: "Link another chat"), text: String(localized: "Only linked chats can talk to the bot."))
    }
    static var linkRanOut: RowWords { RowWords(title: String(localized: "The link has run out"), text: String(localized: "A link works for 30 minutes and only once.")) }
    static var newLink: String { String(localized: "New Link") }
    static var tint: Color { AcornColor.sky }
    func name(of chat: LinkedChat) -> String { chat.name.isEmpty ? String(localized: "Chat \(chat.id)") : chat.name }

    static func words(_ s: ChatSwitch, bot: String) -> RowWords {
        switch s {
        case .notifications: RowWords(title: String(localized: "Send notifications to Telegram"), text: String(localized: "Bot notifications and routine results, while no Acorn app is online."))
        case .approvals: RowWords(title: String(localized: "Send approvals to Telegram"), text: String(localized: "Also for work you started in the app. Approvals for messages from Telegram always go there."))
        case .answers: ChatSwitch.answersWords
        case .allBots: ChatSwitch.allBotsWords(bot)
        }
    }
    static func turning(_ s: ChatSwitch, on: Bool) -> ChannelInput {
        let input = switch s {
        case .notifications: TelegramInput(sendNotifications: on)
        case .approvals: TelegramInput(sendApprovals: on)
        case .answers: TelegramInput(mirrorAll: on)
        case .allBots: TelegramInput(notifyAllBots: on)
        }
        return ChannelInput(telegram: input)
    }
}

extension SlackInfo: ChatChannelInfo {
    var linked: [LinkedChat] { user.map { [$0] } ?? [] }
    var linkView: SlackLinkView? { linkCode.map { SlackLinkView(code: $0, expiresAt: linkExpiresAt, openUrl: openUrl) } }
    var noLink: RowWords {
        user == nil ? RowWords(title: String(localized: "No Slack account is linked"), text: String(localized: "The bot answers only the linked account."))
            : RowWords(title: String(localized: "Link another account"), text: String(localized: "It takes the place of the one that is linked now."))
    }
    static var linkRanOut: RowWords { RowWords(title: String(localized: "The code has run out"), text: String(localized: "A code works for 30 minutes and only once.")) }
    static var newLink: String { String(localized: "New Code") }
    static var tint: Color { AcornColor.plum }
    /// The server knows only the workspace, not the name of the person.
    func name(of chat: LinkedChat) -> String { String(localized: "Your Slack account") }

    static func words(_ s: ChatSwitch, bot: String) -> RowWords {
        switch s {
        case .notifications: RowWords(title: String(localized: "Send notifications to Slack"), text: String(localized: "Bot notifications and routine results, while no Acorn app is online."))
        case .approvals: RowWords(title: String(localized: "Send approvals to Slack"), text: String(localized: "Also for work you started in the app. Approvals for messages from Slack always go there."))
        case .answers: ChatSwitch.answersWords
        case .allBots: ChatSwitch.allBotsWords(bot)
        }
    }
    static func turning(_ s: ChatSwitch, on: Bool) -> ChannelInput {
        let input = switch s {
        case .notifications: SlackInput(sendNotifications: on)
        case .approvals: SlackInput(sendApprovals: on)
        case .answers: SlackInput(mirrorAll: on)
        case .allBots: SlackInput(notifyAllBots: on)
        }
        return ChannelInput(slack: input)
    }
}
