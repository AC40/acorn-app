import SwiftUI

// A bot's chat and a group's chat are one page. Only the pieces that differ
// ask which of the two it is.

/// The messages of a chat, and the field under them.
struct ChatThread: View {
    var chat: ChatEntry
    @Environment(AcornStore.self) private var store

    var body: some View {
        // The stand-in is made from a bot of the group: a chat put aside must
        // not look at that bot each time it does something.
        WhileOnShow {
            switch chat {
            case .bot(let bot): ThreadView(bot: bot)
            case .group(let group): ThreadView(group: group, standIn: store.standIn(for: group))
            }
        }
    }
}

/// What stands beside a chat, or on its page on the iPhone.
struct ChatInspector: View {
    var chat: ChatEntry

    var body: some View {
        switch chat {
        case .bot(let bot): BotInspector(bot: bot)
        case .group(let group): GroupInspector(group: group)
        }
    }
}

struct ChatNotFound: View {
    var body: some View { EmptyStateView(symbol: "questionmark", title: String(localized: "Chat not found"), message: String(localized: "It may have been deleted.")) }
}

extension ChatEntry {
    var state: BotState {
        switch self {
        case .bot(let bot): bot.status.state
        case .group(let group): group.status.state
        }
    }
}

#if os(macOS)
/// A chat with its name in the toolbar, in the main window and in a window of its own.
struct MacChatPage: View {
    var chat: ChatEntry
    /// Room in the toolbar for the name, and beside it for the faces of a group.
    var titleRoom: CGFloat = 360
    var facesRoom: CGFloat = 0
    /// Its details are open beside it.
    var besideDetails = false
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store

    var body: some View {
        KeptPage(id: chat.id, besideDetails: besideDetails) { ChatPage(id: chat.id) }
            .navigationTitle(chat.name)
            .toolbar {
                ToolbarItem(placement: .principal) {
                    if case .group(let group) = chat {
                        HStack(spacing: 10) {
                            title
                            // Each face opens that bot's own chat.
                            if facesRoom >= CGFloat(store.members(of: group).count) * 18 { MemberFaces(group: group) }
                        }
                    } else {
                        title
                    }
                }
                // One switch for the side panel, lit while it shows. Where the
                // panel does not fit there is nothing to switch.
                if app.hasPanel {
                    ToolbarItem(placement: .primaryAction) { detailsSwitch }
                        // As the sidebar's own switch: a plain symbol, no glass.
                        .sharedBackgroundVisibility(.hidden)
                }
            }
            // No toolbar band over the thread: the items float.
            .toolbarBackgroundVisibility(.hidden, for: .windowToolbar)
    }

    /// The conversation's name in the middle, as in Messages: a click shows or
    /// hides its details, and opens its settings where they do not fit. While
    /// the chat waits for you, its status is a button of its own that goes to
    /// what it waits for.
    @ViewBuilder private var title: some View {
        if let waiting = store.waitingApproval(in: chat) {
            MacChatTitle(chat: chat, room: titleRoom, onName: { app.perform(.details) }, nameHelp: titleHelp, onStatus: { app.open(approval: waiting) })
                .contextMenu { ChatMenuItems(chat: chat) }
        } else {
            Button { app.perform(.details) } label: { MacChatTitle(chat: chat, room: titleRoom) }
                .help(titleHelp)
                .contextMenu { ChatMenuItems(chat: chat) }
                .accessibilityIdentifier("thread.title")
        }
    }

    private var titleHelp: String {
        app.hasPanel ? AppAction.details.hint(detailsWords) : AppAction.botSettings.hint(isGroup ? String(localized: "Edit group") : String(localized: "Bot settings"))
    }

    /// Shows or hides the details, drawn as the system draws the sidebar's switch.
    private var detailsSwitch: some View {
        Button { app.perform(.details) } label: {
            Image(systemName: "sidebar.trailing").font(.system(size: 15)).foregroundStyle(AcornColor.inkSecondary)
                .frame(width: 32, height: 28).contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .help(AppAction.details.hint(detailsWords))
        .accessibilityLabel(detailsWords)
        .accessibilityAddTraits(app.showsSidePanel ? .isSelected : [])
        .accessibilityIdentifier("thread.details")
    }

    private var detailsWords: String { app.showsSidePanel ? String(localized: "Hide details") : String(localized: "Show details") }
    private var isGroup: Bool { if case .group = chat { true } else { false } }
}

/// The chat's title in the toolbar: its face and name, and what goes on when
/// that is more than waiting for you.
struct MacChatTitle: View {
    var chat: ChatEntry
    /// Room in the toolbar. An item that does not fit there goes into the ">>" menu.
    var room: CGFloat = 360
    /// With both, the name and the status are two buttons.
    var onName: (() -> Void)?
    var nameHelp = ""
    var onStatus: (() -> Void)?
    @Environment(AcornStore.self) private var store

    var body: some View {
        if let onName, let onStatus {
            HStack(spacing: 0) {
                Button(action: onName) { name.frame(minHeight: 28).contentShape(Rectangle()) }
                    .help(nameHelp)
                    .accessibilityIdentifier("thread.title")
                    .layoutPriority(1)
                if let status {
                    Button(action: onStatus) { TitleStatus(text: status, tint: tint).padding(.leading, 7).frame(minHeight: 28).contentShape(Rectangle()) }
                        .help("Go to what waits for you")
                        .accessibilityIdentifier("thread.waiting")
                }
            }
            .buttonStyle(.plain)
            .frame(maxWidth: min(360, room))
            .fixedSize()
        } else {
            HStack(spacing: 7) {
                name.layoutPriority(1)
                if let status { TitleStatus(text: status, tint: tint) }
            }
            .frame(maxWidth: min(360, room))
            .fixedSize()
            .contentShape(Rectangle())
            .accessibilityElement(children: .combine)
        }
    }

    private var name: some View {
        HStack(spacing: 7) {
            switch chat {
            case .bot(let bot): BlobView(avatar: bot.avatar, mood: BlobMood(bot.status)).frame(width: textScaled(22), height: textScaled(22))
            case .group(let group): GroupAvatar(group: group, size: 22)
            }
            Text(chat.name).font(.acornHeadline).foregroundStyle(AcornColor.ink).lineLimit(1)
        }
    }

    /// Nothing while the chat is idle: that is the normal state and needs no words.
    private var status: String? {
        switch chat {
        case .group(let group): return GroupStatusText.text(group, store: store)
        case .bot(let bot):
            let s = bot.status
            guard s.state != .idle || s.queueLength > 0 else { return nil }
            var text = s.state == .waitingApproval ? s.waitingText : s.detail ?? s.state.label
            if s.queueLength > 0 { text += " · " + String(localized: "\(s.queueLength) queued") }
            return text
        }
    }

    private var tint: Color {
        switch chat.state {
        case .waitingApproval: AcornColor.amber
        case .error: AcornColor.rust
        default: AcornColor.inkSecondary
        }
    }
}

/// What a chat does, behind its name in the toolbar: words or nothing. A long
/// name must not leave one letter of it.
private struct TitleStatus: View {
    var text: String
    var tint: Color

    var body: some View {
        ViewThatFits(in: .horizontal) {
            Text(text)
            Text(text).frame(minWidth: textScaled(72), idealWidth: textScaled(72), alignment: .leading)
            Color.clear.frame(width: 0, height: 0)
        }
        .font(.acornCaption).foregroundStyle(tint).lineLimit(1)
    }
}
#endif
