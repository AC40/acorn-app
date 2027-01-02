import SwiftUI

extension ChatEntry {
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

    fileprivate var statusDetail: String? {
        switch self {
        case .bot(let b): b.status.detail
        case .group(let g): g.status.detail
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

    func mark(of entry: ChatEntry) -> String? {
        if entry.state == .waitingApproval || !pendingApprovals(thread: entry.threadId).isEmpty {
            return BotStatus.waitingText(entry.state == .waitingApproval ? entry.statusDetail : nil)
        }
        let unread = entry.unreadCount
        return unread == 0 ? nil : unread == 1 ? String(localized: "1 unread") : String(localized: "\(unread) unread")
    }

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
    var waitingText: String { Self.waitingText(detail) }

    fileprivate static func waitingText(_ detail: String?) -> String {
        detail == asksDetail ? String(localized: "Waiting for your answer") : String(localized: "Waiting for your approval")
    }
}

struct ChatRow: View {
    var entry: ChatEntry
    var layout = Layout.list

    enum Layout {
        case list
        case sidebar
        case tile
    }

    var showsUnread = true
    var isSelected = false
    var number: Int?
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app: AppModel?

    private var isRecording: Bool { app?.recordingBotId == entry.id }
    private var unread: Int { showsUnread ? entry.unreadCount : 0 }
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
            .animation(Motion.standard, value: isRecording)
            .accessibilityLabel(([store.spoken(entry, unread: unread)] + (isRecording ? [app?.recordings.words ?? ""] : [])).joined(separator: ", "))
            .accessibilityIdentifier(entry.identifier)
    }

    private var sidebarRow: some View {
        HStack(spacing: 9) {
            avatar(size: 30)
            VStack(alignment: .leading, spacing: 1) {
                HStack(spacing: 6) {
                    Text(entry.name).font(.acornBody.weight(.semibold)).foregroundStyle(style(AcornColor.ink, selected: .primary)).lineLimit(1)
                    RecordingMark(chatId: entry.id)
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
                .frame(minHeight: textScaled(17), alignment: .center)
            }
        }
        .padding(.vertical, 3)
    }

    private var listRow: some View {
        HStack(alignment: .center, spacing: 12) {
            avatar(size: 54)
            VStack(alignment: .leading, spacing: 2) {
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    Text(entry.name).font(.acornHeadline).foregroundStyle(AcornColor.ink).lineLimit(1)
                    RecordingMark(chatId: entry.id)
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
            .alignmentGuide(.listRowSeparatorLeading) { $0[.leading] }
        }
        .padding(.vertical, 4)
    }

    private var tile: some View {
        VStack(spacing: Self.tileGap) {
            avatar(size: Self.tileAvatar)
                .overlay(alignment: .topTrailing) { badge(Self.tileBadge).offset(x: 9, y: -3) }
                .overlay(alignment: .topLeading) { if let number { KeyCap("⌘\(number)").fixedSize().offset(x: -12, y: -3) } }
            HStack(spacing: 3) {
                Text(entry.name).font(Self.tileFont).foregroundStyle(style(AcornColor.ink, selected: .primary)).lineLimit(1)
                RecordingMark(chatId: entry.id)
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
    func title(in store: AcornStore) -> String {
        let name = store.bot(botId)?.name
        guard let group = groupName ?? store.group(groupId)?.name else { return name ?? String(localized: "Bot") }
        let who = author.type == .user ? String(localized: "You") : name ?? author.name ?? String(localized: "Bot")
        return String(localized: "\(who) in \(group)")
    }
}
