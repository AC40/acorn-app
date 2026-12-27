import SwiftUI

extension ChatEntry {
    /// The sidebar selection that opens this chat.
    var sidebarItem: SidebarItem {
        switch self {
        case .bot(let b): .bot(b.id)
        case .group(let g): .group(g.id)
        }
    }

    fileprivate var lastActivityAt: Date? {
        switch self {
        case .bot(let b): b.lastActivityAt
        case .group(let g): g.lastActivityAt
        }
    }

    fileprivate var identifier: String {
        switch self {
        case .bot(let b): "bot.\(b.handle)"
        case .group(let g): "group.\(g.id)"
        }
    }
}

extension AcornStore {
    /// The line under the name: what happens now (in a group, who does it),
    /// else the last message, else what the bot is for or who is in the group.
    func preview(of entry: ChatEntry) -> String {
        let status: (detail: String?, who: String?), last: String?
        switch entry {
        case .bot(let b): status = (b.status.detail, nil); last = b.lastItemPreview
        case .group(let g): status = (g.status.detail, bot(g.status.botId)?.name); last = g.lastItemPreview
        }
        switch entry.state {
        case .thinking: return status.who.map { String(localized: "\($0) is thinking…") } ?? status.detail ?? String(localized: "Thinking…")
        case .working: return status.who.map { String(localized: "\($0) is working…") } ?? status.detail ?? String(localized: "Working…")
        case .waitingApproval: return BotStatus.waitingText(status.detail)
        case .error: return status.detail ?? String(localized: "Something went wrong")
        default:
            let text = last.map(PlainText.fromMarkdown) ?? ""
            if !text.isEmpty { return text }
            switch entry {
            case .bot(let b): return b.role
            case .group(let g): return members(of: g).map(\.name).allOf
            }
        }
    }

    /// A row in one short sentence for VoiceOver: name, time, the first line
    /// of the message, what waits.
    func spoken(_ entry: ChatEntry, unread: Int) -> String {
        var parts = [entry.name]
        if case .group(let g) = entry { parts.append(String(localized: "group of \(g.memberIds.count) bots")) }
        if let at = entry.lastActivityAt { parts.append(at.shortRelative) }
        let first = preview(of: entry).split(whereSeparator: \.isNewline).first.map(String.init) ?? ""
        if !first.isEmpty { parts.append(first.count > 80 ? String(first.prefix(80)) + "…" : first) }
        let tasks = openTasks(chat: entry.id).count, pending = pendingApprovals(thread: entry.threadId).count
        if tasks > 0 { parts.append(tasks == 1 ? String(localized: "1 background task") : String(localized: "\(tasks) background tasks")) }
        if pending > 0 { parts.append(pending == 1 ? String(localized: "1 approval waiting") : String(localized: "\(pending) approvals waiting")) }
        else if unread > 0 { parts.append(unread == 1 ? String(localized: "1 unread") : String(localized: "\(unread) unread")) }
        if isMuted(entry.id) { parts.append(String(localized: "muted")) }
        return parts.joined(separator: ", ")
    }
}

extension BotStatus {
    /// What a bot in `waitingApproval` waits for, in the reader's language.
    var waitingText: String { Self.waitingText(detail) }

    fileprivate static func waitingText(_ detail: String?) -> String {
        detail == asksDetail ? String(localized: "Waiting for your answer") : String(localized: "Waiting for your approval")
    }
}

/// A bot or a group in the chat list: a line in the sidebar or on the iPhone, or a tile among the pins.
struct ChatRow: View {
    var entry: ChatEntry
    var layout = Layout.list

    enum Layout {
        /// The iPhone's list.
        case list
        /// The Mac sidebar.
        case sidebar
        /// A pin (`PinGrid`).
        case tile
    }

    /// False for the chat that is open: what arrives there is on screen, and
    /// a badge would flash until the server hears it was read.
    var showsUnread = true
    /// The selected row of the Mac sidebar. Its texts use the system's label
    /// styles, which turn light when the row has the accent colour behind it
    /// (a focused list); the app's own colours would stay dark or orange there.
    var isSelected = false
    /// The row's ⌘ number, while ⌘ is held.
    var number: Int?
    @Environment(AcornStore.self) private var store

    private var unread: Int { showsUnread ? entry.unreadCount : 0 }
    /// Muted: its count is grey.
    private var quiet: Bool { store.isMuted(entry.id) }
    private var isNews: Bool { unread > 0 && !quiet }

    var body: some View {
        Group {
            switch layout {
            case .list: listRow
            case .sidebar: sidebarRow
            case .tile: tile
            }
        }
            .contentShape(Rectangle())
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(store.spoken(entry, unread: unread))
            .accessibilityIdentifier(entry.identifier)
    }

    /// The Mac sidebar row.
    private var sidebarRow: some View {
        HStack(spacing: 9) {
            avatar(size: 30)
            VStack(alignment: .leading, spacing: 1) {
                HStack(spacing: 6) {
                    Text(entry.name).font(.acornBody.weight(.semibold)).foregroundStyle(style(AcornColor.ink, selected: .primary)).lineLimit(1)
                    MutedMark(chatId: entry.id)
                    Spacer(minLength: 4)
                    TaskCountBadge(chatId: entry.id, style: style(AcornColor.accent, selected: .secondary))
                    ChatRowTime(at: entry.lastActivityAt, number: number).font(.acornMicro)
                        .foregroundStyle(style(number != nil || isNews ? AcornColor.accent : AcornColor.inkTertiary, selected: .secondary))
                }
                HStack(alignment: .top, spacing: 6) {
                    Text(store.preview(of: entry))
                        .font(.acornCaption)
                        .foregroundStyle(style(entry.state.isBusy ? AcornColor.accent : AcornColor.inkSecondary, selected: .secondary))
                        .lineLimit(1)
                    Spacer(minLength: 0)
                    badge(.small)
                }
                // As tall as a badge with or without one, so a row keeps its
                // height when its unread count comes and goes.
                .frame(minHeight: textScaled(17), alignment: .center)
            }
        }
        .padding(.vertical, 3)
    }

    /// The iPhone chat-list row: a large avatar, the name and the time on
    /// one line, two lines of the last message, the unread count.
    private var listRow: some View {
        HStack(alignment: .center, spacing: 12) {
            avatar(size: 54)
            VStack(alignment: .leading, spacing: 2) {
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    Text(entry.name).font(.acornHeadline).foregroundStyle(AcornColor.ink).lineLimit(1)
                    MutedMark(chatId: entry.id)
                    Spacer(minLength: 4)
                    TaskCountBadge(chatId: entry.id)
                    ChatRowTime(at: entry.lastActivityAt).font(.acornCaption)
                        .foregroundStyle(isNews ? AcornColor.accent : AcornColor.inkTertiary)
                }
                HStack(alignment: .top, spacing: 8) {
                    Text(store.preview(of: entry))
                        .font(.acornCallout)
                        .foregroundStyle(entry.state.isBusy ? AcornColor.accent : AcornColor.inkSecondary)
                        .lineLimit(2, reservesSpace: true)
                        .frame(maxWidth: .infinity, alignment: .topLeading)
                    badge(.large).padding(.top, 8)
                }
            }
            // The separator starts under the text, as in Messages and Telegram.
            .alignmentGuide(.listRowSeparatorLeading) { $0[.leading] }
        }
        .padding(.vertical, 4)
    }

    /// A pin: the avatar with what is new on its corner, and the name. What
    /// the bot does shows in its figure.
    private var tile: some View {
        VStack(spacing: Self.tileGap) {
            avatar(size: Self.tileAvatar)
                .overlay(alignment: .topTrailing) { badge(Self.tileBadge).offset(x: 9, y: -3) }
                .overlay(alignment: .topLeading) { if let number { KeyCap("⌘\(number)").fixedSize().offset(x: -12, y: -3) } }
            HStack(spacing: 3) {
                Text(entry.name).font(Self.tileFont).foregroundStyle(style(AcornColor.ink, selected: .primary)).lineLimit(1)
                MutedMark(chatId: entry.id)
            }
            TaskCountBadge(chatId: entry.id)
        }
        .padding(.horizontal, 3).padding(.vertical, 8)
        .frame(maxWidth: .infinity)
    }

    #if os(macOS)
    private static var tileAvatar: CGFloat { textScaled(40) }
    private static let tileGap: CGFloat = 5
    private static let tileBadge = CountBadge.Size.small
    private static let tileFont = Font.acornCaption.weight(.medium)
    #else
    private static let tileAvatar: CGFloat = 64
    private static let tileGap: CGFloat = 7
    private static let tileBadge = CountBadge.Size.large
    private static let tileFont = Font.acornCallout.weight(.medium)
    #endif

    private func style(_ color: Color, selected: some ShapeStyle) -> AnyShapeStyle {
        isSelected ? AnyShapeStyle(selected) : AnyShapeStyle(color)
    }

    @ViewBuilder private func avatar(size: CGFloat) -> some View {
        switch entry {
        case .bot(let b): BotAvatar(bot: b, size: size, showsStatus: true)
        case .group(let g): GroupAvatar(group: g, size: size, showsStatus: true)
        }
    }

    /// A hand while an approval waits, else the unread count.
    @ViewBuilder private func badge(_ size: CountBadge.Size) -> some View {
        if store.pendingApprovals(thread: entry.threadId).isEmpty {
            CountBadge(unread, quiet ? .quiet : .news, size: size)
        } else {
            Image(systemName: "hand.raised.fill").font(.system(size: size == .small ? 9 : 11)).foregroundStyle(AcornColor.onTint)
                .frame(width: size.height, height: size.height).background(AcornColor.amber, in: Circle())
        }
    }
}

extension SearchHit {
    /// The name over a search hit: the bot, and in a group "Ana in Trip".
    func title(in store: AcornStore) -> String {
        let name = store.bot(botId)?.name
        guard let group = groupName ?? store.group(groupId)?.name else { return name ?? String(localized: "Bot") }
        let who = author.type == .user ? String(localized: "You") : name ?? author.name ?? String(localized: "Bot")
        return String(localized: "\(who) in \(group)")
    }
}
