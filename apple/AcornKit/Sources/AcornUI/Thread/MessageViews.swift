import SwiftUI
import QuickLook

/// One row of the thread.
struct ThreadRowView: View, Equatable {
    var row: ThreadRow
    /// The thread's bot (`Bot.forRows`).
    var bot: Bot
    /// A group's members by id (`Bot.forRows`); empty in a bot's own thread.
    /// Passed in rather than looked up in the store: a row that reads the
    /// store's bots is drawn again each time any bot's status changes.
    var authors: [String: Bot] = [:]
    /// A command's thread shows its output, not a folded tool call.
    var isCommand = false

    nonisolated static func == (a: Self, b: Self) -> Bool { a.row == b.row && a.bot == b.bot && a.authors == b.authors && a.isCommand == b.isCommand }

    var body: some View {
        switch row {
        case .day(let date):
            DayDivider(date: date)
        case .newMessages:
            NewMessagesLine()
        case .work(let items, _) where isCommand:
            TaskOutputView(items: items)
        case .work(let items, let showsAvatar):
            let author = items.first.map(author(of:)) ?? bot
            BotRowFrame(bot: author, showsAvatar: showsAvatar, turn: items.last?.turnId) { WorkGroupView(items: items, bot: author) }
        case .thoughts(let items, let showsAvatar):
            let author = items.first.map(author(of:)) ?? bot
            BotRowFrame(bot: author, showsAvatar: showsAvatar, turn: items.last?.turnId) { ThinkingView(items: items) }
        case .approvals(let items):
            ApprovalStackCard(requests: items.compactMap(\.pendingPermission))
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.leading, ThreadMetrics.contentInset)
        case .item(let item, let showsAvatar):
            ItemView(item: item, bot: author(of: item), showsAvatar: showsAvatar)
        }
    }

    /// The bot that wrote an item: in a group's thread the member, else the
    /// thread's own bot. Bot messages keep the thread's bot (their view names
    /// the other one itself).
    func author(of item: Item) -> Bot {
        guard item.kind != .botMessage, item.author.type == .bot, let id = item.author.id, id != bot.id, let b = authors[id] else { return bot }
        return b
    }
}

extension Bot {
    /// The bot as thread rows draw it: what changes while it works (status,
    /// unread count, preview, last activity) is left out, so that those
    /// changes do not draw every row of the thread again.
    var forRows: Bot {
        var b = self
        b.status = BotStatus(state: .idle)
        b.unreadCount = 0
        b.lastItemPreview = nil
        b.lastActivityAt = nil
        b.context = nil
        b.fallbackNow = nil
        b.updatedAt = b.createdAt
        return b
    }
}

extension EnvironmentValues {
    /// The group whose thread is shown, nil in a bot's own thread.
    @Entry var threadGroup: BotGroup? = nil
}

enum ThreadMetrics {
    #if os(macOS)
    static let avatar: CGFloat = 26
    static let contentInset: CGFloat = 36
    static let maxWidth: CGFloat = 760
    #else
    static let avatar: CGFloat = 24
    static let contentInset: CGFloat = 0
    static let maxWidth: CGFloat = 640
    #endif
}

struct ItemView: View {
    var item: Item
    var bot: Bot
    var showsAvatar: Bool
    @Environment(\.threadTask) private var task

    var body: some View {
        switch item.payload {
        case .userMessage(let data):
            VStack(alignment: .trailing, spacing: 4) {
                if item.isFromSide { SideCaption() }
                UserMessageView(item: item, data: data, bot: bot)
            }
            .messageChrome(item, bot: bot, trailing: true)
        case .assistantMessage:
            AssistantMessageView(item: item, bot: bot, showsAvatar: showsAvatar)
                .modifier(MessageLinks(item: item, bot: bot))
                .messageChrome(item, bot: bot, inset: ThreadMetrics.contentInset)
        case .thinking:
            BotRowFrame(bot: bot, showsAvatar: showsAvatar, turn: item.turnId) { ThinkingView(item: item) }
        case .toolCall:
            WorkGroupView(items: [item], bot: bot).padding(.leading, ThreadMetrics.contentInset)
        case .approval(let request):
            ApprovalCard(request: request, compactWhenDone: true)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.leading, ThreadMetrics.contentInset)
        case .plan(let plan):
            PlanCard(plan: plan).padding(.leading, ThreadMetrics.contentInset)
        case .botMessage where task != nil:
            TaskOrderView(item: item, isFirst: item.text == task?.prompt)
        case .botMessage(let data):
            BotMessageView(item: item, data: data, bot: bot)
                .modifier(MessageLinks(item: item, bot: bot))
                .messageChrome(item, bot: bot, inset: data.direction == .in ? ThreadMetrics.avatar + 10 : ThreadMetrics.contentInset + 24)
        case .routineRun(let data):
            RoutineRunMarker(item: item, data: data, bot: bot)
                .messageChrome(item, bot: bot)
        case .handoff(let data):
            HandoffDivider(item: item, data: data)
        case .compaction(let data):
            CompactionView(item: item, data: data)
        case .system(let data) where data.code == "fresh_session":
            FreshSessionDivider(item: item, bot: bot)
        case .system(let data):
            SystemNote(item: item, data: data)
        case .error(let data) where data.recovery != nil:
            TurnErrorCard(item: item, data: data, recovery: data.recovery!)
                .padding(.leading, ThreadMetrics.contentInset)
        case .error(let data):
            ErrorMessageView(AcornError(code: data.code ?? "error", message: item.text ?? "Something went wrong.", hint: data.hint))
                .padding(.leading, ThreadMetrics.contentInset)
        case .turnSummary(let data):
            TurnSummaryView(data: data, stopped: item.status == .cancelled).padding(.leading, ThreadMetrics.contentInset)
        case .files(let data):
            SentFilesView(item: item, data: data, bot: bot)
        case .page(let data):
            PageCardView(item: item, data: data, bot: bot)
        case .meeting(let data):
            MeetingCardView(item: item, data: data, bot: bot)
        case .signIn(let data):
            SignInCard(item: item, data: data, bot: bot)
        case .routineSuggestion(let data):
            RoutineSuggestionCard(item: item, data: data, bot: bot)
        case .routineNotice(let data):
            RoutineNoticeCard(item: item, data: data)
        case .tasks(let data):
            TaskCardView(item: item, data: data, bot: bot)
        case .taskResults(let data):
            TaskResultsMarker(data: data)
        case .unknown:
            if let text = item.text, !text.isEmpty {
                Text(text).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).padding(.leading, ThreadMetrics.contentInset)
            }
        }
    }
}

/// What the thread's bot does now. An object, not a value of the rows or the
/// environment: a new status then draws only the avatars that read it.
@Observable @MainActor
final class ThreadWork {
    struct Now: Equatable {
        /// The turn that runs, nil at rest.
        var turn: String?
        var mood = BlobMood.idle
        /// The answers beside it, by turn.
        var answers: [String: BlobMood] = [:]
        /// What the typing dots stand for.
        var typing = BlobMood.idle
    }

    private(set) var answers: [String: BlobMood] = [:]
    private(set) var typing = BlobMood.idle
    private(set) var turn: String?
    private(set) var mood = BlobMood.idle

    func set(_ now: Now) {
        if turn != now.turn { turn = now.turn }
        if mood != now.mood { mood = now.mood }
        if answers != now.answers { answers = now.answers }
        if typing != now.typing { typing = now.typing }
    }
}

/// The avatar beside a bot's row. In the turn that runs it shows what the
/// bot does, like the one in the bot list; in older turns it rests.
struct RowAvatar: View {
    var bot: Bot
    var turn: String?
    /// The row with the typing dots: it always stands for the turn that runs.
    var isTyping = false
    @Environment(ThreadWork.self) private var work: ThreadWork?

    var body: some View {
        BlobView(avatar: bot.avatar, mood: mood).frame(width: ThreadMetrics.avatar, height: ThreadMetrics.avatar)
    }

    private var mood: BlobMood {
        guard let work else { return .idle }
        if isTyping { return work.typing }
        guard let turn else { return .idle }
        return work.turn == turn ? work.mood : work.answers[turn] ?? .idle
    }
}

/// Lays out a bot-authored row with the bot's avatar on the left (Mac).
struct BotRowFrame<Content: View>: View {
    var bot: Bot
    var showsAvatar: Bool
    /// The turn the row belongs to (`RowAvatar`).
    var turn: String?
    var isTyping = false
    @ViewBuilder var content: Content

    var body: some View {
        #if os(macOS)
        NoGuides {
        HStack(alignment: .top, spacing: 10) {
            Group {
                if showsAvatar {
                    RowAvatar(bot: bot, turn: turn, isTyping: isTyping)
                } else {
                    Color.clear
                }
            }
            .frame(width: ThreadMetrics.avatar, height: ThreadMetrics.avatar)
            NoGuides { content.frame(maxWidth: .infinity, alignment: .leading) }
        }
        }
        #else
        content.frame(maxWidth: .infinity, alignment: .leading)
        #endif
    }
}

// MARK: - Messages

/// The words of a user's message that stand for something: `@` mentions,
/// `$skills` and a leading `/command`. They are drawn tinted, not raw.
struct MessageTokens: Equatable {
    var literals: [String]
    var skills: Set<String>
    var leadingCommand: Bool
    /// Where a mention leads: a bot's chat, a file.
    var links: [String: URL] = [:]

    init?(text: String, mentions: [Mention], skills: [Skill]) {
        literals = mentions.map(\.token).filter { $0.count > 1 }
        for m in mentions {
            switch m.kind {
            case .bot: links[m.token] = DeepLink.bot(m.id).url
            case .file:
                // "shared:/path" or "bot:<id>:/path".
                guard let cut = m.id.range(of: ":/") else { continue }
                let path = String(m.id[m.id.index(before: cut.upperBound)...])
                links[m.token] = FileLink.url(FoundFile(path: path, root: String(m.id[..<cut.lowerBound]), file: FileEntry(name: m.label, path: path)))
            default: break
            }
        }
        let names = Set(skills.map(\.name))
        self.skills = Set(ComposerTokens.skillTokens(in: text).map { String(text[$0].dropFirst()) }).intersection(names)
        leadingCommand = ComposerTokens.slashCommand(in: text) != nil
        if literals.isEmpty && self.skills.isEmpty && !leadingCommand { return nil }
    }

    func highlight(_ source: AttributedString, font: Font) -> AttributedString {
        var a = source
        let plain = String(a.characters)
        var ranges: [Range<String.Index>] = []
        for lit in literals {
            var from = plain.startIndex
            while from < plain.endIndex, let r = plain.range(of: lit, range: from..<plain.endIndex) {
                let startsWord = r.lowerBound == plain.startIndex || { let p = plain[plain.index(before: r.lowerBound)]; return !(p.isLetter || p.isNumber) }()
                if startsWord { ranges.append(r) }
                from = r.upperBound
            }
        }
        for r in ComposerTokens.skillTokens(in: plain) where skills.contains(String(plain[r].dropFirst())) { ranges.append(r) }
        if leadingCommand, let slash = plain.firstIndex(of: "/"), plain[..<slash].allSatisfy(\.isWhitespace) {
            let end = plain[slash...].firstIndex(where: \.isWhitespace) ?? plain.endIndex
            ranges.append(slash..<end)
        }
        for r in ranges {
            let lo = plain.distance(from: plain.startIndex, to: r.lowerBound)
            let len = plain.distance(from: r.lowerBound, to: r.upperBound)
            let start = a.characters.index(a.startIndex, offsetBy: lo)
            let end = a.characters.index(start, offsetBy: len)
            a[start..<end].foregroundColor = AcornColor.accent
            a[start..<end].font = font.weight(.semibold)
            if let url = links[String(plain[r])] { a[start..<end].link = url }
        }
        return a
    }
}

extension EnvironmentValues {
    @Entry var messageTokens: MessageTokens? = nil
}

struct UserMessageView: View {
    var item: Item
    var data: UserMessageData
    var bot: Bot
    @Environment(AcornStore.self) private var store
    @Environment(ThreadFocus.self) private var focus: ThreadFocus?

    var body: some View {
        if let src = data.source, src.kind == .email {
            EmailMessageView(item: item, data: data, source: src)
        } else {
            bubble
        }
    }

    var bubble: some View {
        VStack(alignment: .trailing, spacing: 6) {
            if let reply = data.replyTo {
                QuotedReply(reply: reply, bot: bot) { focus?.go(to: reply.itemId, seq: reply.seq) }
                    .frame(maxWidth: 420, alignment: .trailing)
            }
            if !data.quotes.isEmpty { QuotedPassages(quotes: data.quotes, bot: bot) }
            if !data.attachments.isEmpty {
                AttachmentStrip(attachments: data.attachments)
            }
            if let text = item.text, !text.isEmpty {
                FoldableMarkdown(text: text, item: item, limit: .message, fills: false)
                    .environment(\.textLinks, TextLinks(bots: focus?.handles ?? [:]))
                    .environment(\.linkPreviews, !item.id.hasPrefix("local-") && bot.permissions.network)
                    .environment(\.messageTokens, MessageTokens(text: text, mentions: data.mentions, skills: store.skills))
                    .padding(.horizontal, 14).padding(.vertical, 9)
                    .background(AcornColor.userBubble, in: BubbleShape())
                    .fixedSize(horizontal: false, vertical: true)
            }
            HStack(spacing: 4) {
                if data.steered {
                    // Given to the running turn: the bot read it while it worked.
                    Label("Steered", systemImage: "arrow.turn.down.right")
                        .labelStyle(.titleAndIcon)
                        .help("Sent while \(bot.name) worked. It read this without stopping.")
                    Text("·")
                }
                if data.voice { Image(systemName: "waveform").font(.system(size: 9, weight: .semibold)).accessibilityLabel("Spoken") }
                if data.source?.kind == .telegram {
                    Image(systemName: "paperplane.fill").font(.system(size: 8, weight: .semibold)).accessibilityHidden(true)
                    Text("via Telegram ·")
                }
                if let send = item.localSend {
                    UnsentFooter(item: item, send: send)
                } else if item.id.hasPrefix("local-") {
                    Text("Sending…")
                } else {
                    Text(item.createdAt, format: .dateTime.hour().minute())
                }
            }
            .font(.acornMicro)
            .foregroundStyle(AcornColor.inkTertiary)
        }
        .frame(maxWidth: 560, alignment: .trailing)
        .frame(maxWidth: .infinity, alignment: .trailing)
        .padding(.leading, 48)
        // Lighter until the server has it; a refused one is there to be read.
        .opacity(item.id.hasPrefix("local-") && item.localSend?.stage != .failed ? 0.75 : 1)
        .readsAsMessage(from: "You", at: item.createdAt)
    }
}

/// A mail that came in through an email channel: sender and subject on
/// top, so that it never reads as something the user typed.
struct EmailMessageView: View {
    var item: Item
    var data: UserMessageData
    var source: MessageSource
    @State private var expanded = false

    static let foldLines = 14

    var body: some View {
        VStack(alignment: .trailing, spacing: 6) {
            VStack(alignment: .leading, spacing: 0) {
                HStack(alignment: .top, spacing: 10) {
                    SymbolTile("envelope.fill", tint: AcornColor.amber)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(subject).font(.acornBody.weight(.semibold)).foregroundStyle(AcornColor.ink)
                            .fixedSize(horizontal: false, vertical: true)
                        Text("From " + sender).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1).truncationMode(.middle)
                        if let to = recipients {
                            Text(to).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).lineLimit(1).truncationMode(.middle)
                        }
                    }
                    Spacer(minLength: 0)
                }
                .padding(12)
                if let text = item.text, !text.isEmpty {
                    RowDivider(inset: 0)
                    VStack(alignment: .leading, spacing: 6) {
                        Text(text).font(.acornMessage).foregroundStyle(AcornColor.ink)
                            .selectableText()
                            .lineLimit(expanded ? nil : Self.foldLines)
                            .fixedSize(horizontal: false, vertical: true)
                        if isLong {
                            Button(expanded ? "Show Less" : "Show All") {
                                Motion.toggle(opening: !expanded) { expanded.toggle() }
                            }
                            .buttonStyle(.acornLink)
                        }
                    }
                    .padding(12)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .acornSurface(radius: Radius.l)
            if !data.attachments.isEmpty {
                AttachmentStrip(attachments: data.attachments)
            }
            HStack(spacing: 4) {
                Text(source.fromUser ? "Email from you ·" : "Email ·")
                Text(source.date ?? item.createdAt, format: .dateTime.hour().minute())
            }
            .font(.acornMicro)
            .foregroundStyle(AcornColor.inkTertiary)
        }
        .frame(maxWidth: 560, alignment: .trailing)
        .frame(maxWidth: .infinity, alignment: .trailing)
        .padding(.leading, 48)
        .accessibilityElement(children: .combine)
        .contextMenu {
            if let text = item.text { Button("Copy", systemImage: "doc.on.doc") { Clipboard.copy(text) } }
            if let from = source.fromAddress { Button("Copy Sender", systemImage: "at") { Clipboard.copy(from) } }
        }
    }

    var subject: String { source.subject.flatMap { $0.isEmpty ? nil : $0 } ?? "(no subject)" }
    var sender: String { source.from.flatMap { $0.isEmpty ? nil : $0 } ?? source.fromAddress ?? "unknown sender" }
    var recipients: String? {
        var parts: [String] = []
        if let to = source.to, !to.isEmpty { parts.append("To " + to) }
        if let cc = source.cc, !cc.isEmpty { parts.append("Cc " + cc) }
        return parts.isEmpty ? nil : parts.joined(separator: " · ")
    }
    var isLong: Bool {
        guard let text = item.text else { return false }
        return text.count > 900 || text.split(separator: "\n", omittingEmptySubsequences: false).count > Self.foldLines
    }
}

struct BubbleShape: Shape {
    func path(in rect: CGRect) -> Path {
        Path(roundedRect: rect, cornerRadii: RectangleCornerRadii(topLeading: 18, bottomLeading: 18, bottomTrailing: 6, topTrailing: 18), style: .continuous)
    }
}

struct AssistantMessageView: View {
    var item: Item
    var bot: Bot
    var showsAvatar: Bool
    @Environment(\.threadGroup) private var group

    var body: some View {
        BotRowFrame(bot: bot, showsAvatar: showsAvatar, turn: item.turnId) {
            VStack(alignment: .leading, spacing: 6) {
                #if os(macOS)
                // In a group the name says which member speaks.
                if showsAvatar, group != nil {
                    Text(bot.name).font(.acornCaption.weight(.semibold)).foregroundStyle(AcornColor.inkSecondary)
                }
                #else
                if showsAvatar {
                    HStack(spacing: 7) {
                        RowAvatar(bot: bot, turn: item.turnId)
                        Text(bot.name).font(.acornCaption.weight(.semibold)).foregroundStyle(AcornColor.inkSecondary)
                    }
                }
                #endif
                if let routine = item.besideRoutineName { BesideAnswerLabel(name: routine) }
                if let text = item.text, text.trimmingCharacters(in: .whitespacesAndNewlines) == "NOTHING_TO_REPORT" {
                    // The answer of a routine run that found nothing. It is a
                    // marker for the server, not a sentence for people.
                    Label("Nothing new", systemImage: "checkmark").font(.acornCallout).foregroundStyle(AcornColor.inkTertiary)
                } else if let text = item.text, !text.isEmpty {
                    FoldableMarkdown(text: text, item: item, limit: .answer)
                } else if item.status == .streaming {
                    TypingDots().padding(.vertical, 6)
                }
                if let told = item.toldId, group == nil { ToldFeedbackRow(botId: bot.id, toldId: told) }
                if item.status == .cancelled {
                    Label("Stopped", systemImage: "stop.circle").font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
                }
            }
            .padding(.top, 2)
            // No summary line follows it, so it keeps its own distance.
            .padding(.bottom, item.besideRoutineName == nil ? 0 : 8)
        }
        .readsAsMessage(from: bot.name, at: item.createdAt)
    }
}

struct ThinkingView: View {
    /// One thought, or several in a row shown as one.
    var items: [Item]
    @State private var expanded = false

    init(items: [Item]) { self.items = items }
    init(item: Item) { self.items = [item] }

    private var streaming: Bool { items.contains { $0.status == .streaming } }
    private var texts: [String] { items.compactMap { $0.text }.filter { !$0.isEmpty } }

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            Button {
                Motion.toggle(opening: !expanded) { expanded.toggle() }
            } label: {
                HStack(spacing: 6) {
                    Image(systemName: "sparkle").font(.system(size: 10, weight: .semibold))
                    if streaming {
                        ShimmerText(text: "Thinking…")
                    } else {
                        Text(label).font(.acornCaption.weight(.medium))
                    }
                    Image(systemName: "chevron.right").font(.system(size: 8, weight: .bold)).rotationEffect(.degrees(expanded ? 90 : 0))
                }
                .foregroundStyle(AcornColor.inkSecondary)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel(expanded ? "Hide thinking" : "Show thinking")
            if expanded, !texts.isEmpty {
                VStack(alignment: .leading, spacing: 10) {
                    ForEach(Array(texts.enumerated()), id: \.offset) { _, text in
                        MarkdownView(text, font: .acornCallout, color: AcornColor.inkSecondary)
                    }
                }
                    .padding(.leading, 10)
                    .overlay(alignment: .leading) { Rectangle().fill(AcornColor.hairlineStrong).frame(width: 2) }
                    // Uncovered in place. `.move(edge: .top)` moved it by its
                    // whole height, over the "Thought for…" row above it.
                    .transition(.reveal)
            }
        }
    }

    var label: String {
        // Time spent thinking: the thoughts together, not the tool calls between them.
        let s = Int(items.reduce(0) { $0 + $1.updatedAt.timeIntervalSince($1.createdAt) }.rounded())
        return s >= 2 ? "Thought for \(s)s" : "Thought briefly"
    }
}

/// Text with a moving shine, for "Thinking…".
struct ShimmerText: View {
    var text: String
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    var body: some View {
        // The dim text is SwiftUI and gives the size; the shine over it is a
        // layer animation (see LayerAnimations.swift).
        Text(text)
            .font(.acornCaption.weight(.medium))
            .foregroundStyle(AcornColor.inkTertiary)
            .overlay {
                if !reduceMotion {
                    ShineLayer(text: text, font: .acornCaption.weight(.medium), color: AcornColor.ink)
                        .allowsHitTesting(false)
                        .accessibilityHidden(true)
                }
            }
    }
}

struct AttachmentStrip: View {
    var attachments: [AttachmentRef]
    @Environment(AcornStore.self) private var store

    var body: some View {
        let pictures = attachments.filter(\.isImage), others = attachments.filter { !$0.isImage }
        VStack(alignment: .trailing, spacing: 6) {
            if !pictures.isEmpty { PictureStrip(pictures: pictures) }
            // In lines: many files at once are wider than a message.
            if !others.isEmpty { FlowRow(spacing: 6, alignment: .trailing) { ForEach(others) { AttachmentChip(attachment: $0) } } }
        }
    }
}

struct AttachmentChip: View {
    var attachment: AttachmentRef
    @Environment(AcornStore.self) private var store
    @State private var previewURL: URL?

    var body: some View {
        Button {
            Task { previewURL = try? await FilePreviewLoader.load(attachment: attachment, api: store.api) }
        } label: {
            HStack(spacing: 6) {
                Image(systemName: FileIcon.symbol(name: attachment.name, mime: attachment.mimeType, isDir: false))
                    .foregroundStyle(AcornColor.accent)
                VStack(alignment: .leading, spacing: 0) {
                    Text(attachment.name).font(.acornCaption.weight(.medium)).lineLimit(1)
                    Text(ByteCountFormatter.string(fromByteCount: Int64(attachment.size), countStyle: .file)).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
                }
            }
            .padding(.horizontal, 10).padding(.vertical, 6)
            .acornSurface(radius: Radius.m)
        }
        .buttonStyle(.plain)
        .filePreview($previewURL)
    }
}

// MARK: - Bot to bot

struct BotMessageView: View {
    var item: Item
    var data: BotMessageData
    var bot: Bot
    @Environment(AcornStore.self) private var store

    var otherId: String { data.direction == .in ? data.fromBotId : data.toBotId }

    var body: some View {
        let other = store.bot(otherId)
        let tint = Color(hex: other?.avatar.colors.first ?? "#999999")
        let outgoing = data.direction == .out
        HStack(alignment: .top, spacing: 10) {
            if !outgoing, let other {
                BlobView(avatar: other.avatar, animated: false).frame(width: ThreadMetrics.avatar, height: ThreadMetrics.avatar)
            }
            VStack(alignment: .leading, spacing: 6) {
                HStack(spacing: 5) {
                    Image(systemName: outgoing ? "arrow.up.right" : "arrow.down.left").font(.system(size: 9, weight: .bold))
                    Text(outgoing ? "\(bot.name) → \(other?.name ?? "another bot")" : "\(other?.name ?? item.author.name ?? "A bot") → \(bot.name)")
                        .font(.acornCaption.weight(.semibold))
                    if data.expectsReply {
                        Text("· waiting for reply").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                    }
                    Spacer(minLength: 0)
                    Text(item.createdAt, format: .dateTime.hour().minute()).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
                }
                .foregroundStyle(AcornColor.inkSecondary)
                if let text = item.text { FoldableMarkdown(text: text, item: item, limit: .message, font: .acornBody) }
            }
            .padding(12)
            .acornSurface(tint.opacity(0.09), stroke: tint.opacity(0.28))
            if outgoing, let other {
                BlobView(avatar: other.avatar, animated: false).frame(width: ThreadMetrics.avatar, height: ThreadMetrics.avatar)
            }
        }
        .padding(.leading, outgoing ? ThreadMetrics.contentInset + 24 : 0)
        .readsAsMessage(from: outgoing ? "\(bot.name) to \(other?.name ?? "another bot")" : "\(other?.name ?? item.author.name ?? "A bot") to \(bot.name)", at: item.createdAt)
    }
}

// MARK: - Markers

struct DayDivider: View {
    var date: Date
    var body: some View {
        HStack(spacing: 10) {
            Rectangle().fill(AcornColor.hairline).frame(height: 1)
            Text(label).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary).fixedSize()
            Rectangle().fill(AcornColor.hairline).frame(height: 1)
        }
        .padding(.vertical, 6)
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isHeader)
    }
    var label: String { date.dayName }
}

struct HandoffDivider: View {
    var item: Item
    var data: HandoffData
    @Environment(AcornStore.self) private var store

    var body: some View {
        HStack(spacing: 10) {
            Rectangle().fill(AcornColor.hairline).frame(height: 1)
            HStack(spacing: 6) {
                Image(systemName: "arrow.triangle.swap").font(.system(size: 10, weight: .semibold)).foregroundStyle(AcornColor.accent)
                Text(label).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).multilineTextAlignment(.center)
            }
            .fixedSize(horizontal: false, vertical: true)
            .layoutPriority(1) // the text takes the width it needs; the rules share the rest
            Rectangle().fill(AcornColor.hairline).frame(height: 1)
        }
        .padding(.vertical, 8)
        .accessibilityElement(children: .combine)
    }

    var label: String {
        let modelOptions = store.models(for: data.toBrain).first { $0.id == data.toBrain.model }?.options ?? []
        return Self.label(
            data,
            text: item.text,
            sourceName: { store.sourceName(for: $0) },
            modelName: { store.modelName(for: $0) },
            modelOptions: modelOptions
        )
    }

    static func label(
        _ data: HandoffData,
        text: String? = nil,
        sourceName: (Brain) -> String,
        modelName: (Brain) -> String?,
        modelOptions: [ModelOption] = []
    ) -> String {
        // A fallback says more: why, until when, and that it costs money.
        if data.mode == .fallback || data.mode == .fallbackEnd, let text, !text.isEmpty { return text }
        let carried = switch data.mode {
        case .native: "same session"
        case .summary: "context carried over"
        case .transcript: "recent messages carried over"
        case .fallback: "while it is out"
        case .fallbackEnd: "back to its own brain"
        }
        let sameSource = data.fromBrain.sameSource(as: data.toBrain)
        if sameSource && data.fromBrain.model == data.toBrain.model {
            let name = modelName(data.toBrain) ?? sourceName(data.toBrain)
            let changes = optionChanges(from: data.fromBrain.options, to: data.toBrain.options, known: modelOptions)
            if !changes.isEmpty {
                let line = "\(name) · \(changes.joined(separator: ", "))"
                return data.mode == .native ? line : "\(line) · \(carried)"
            }
            return "\(name) · \(carried)"
        }
        let from = sameSource ? (modelName(data.fromBrain) ?? sourceName(data.fromBrain)) : sourceName(data.fromBrain)
        let to = sameSource ? (modelName(data.toBrain) ?? sourceName(data.toBrain)) : sourceName(data.toBrain)
        if from == to { return "\(to) · \(carried)" }
        return "Switched from \(from) to \(to) · \(carried)"
    }

    private static func optionChanges(from: [String: String]?, to: [String: String]?, known: [ModelOption]) -> [String] {
        let fromMap = from ?? [:], toMap = to ?? [:]
        let byId = Dictionary(known.map { ($0.id, $0) }, uniquingKeysWith: { first, _ in first })
        let changed = Set(fromMap.keys).union(toMap.keys).filter { fromMap[$0] != toMap[$0] }
        var ordered: [String] = []
        var seen: Set<String> = []
        for opt in known where changed.contains(opt.id) && seen.insert(opt.id).inserted {
            ordered.append(opt.id)
        }
        ordered.append(contentsOf: changed.filter { !seen.contains($0) }.sorted())
        return ordered.map { key in
            let opt = byId[key]
            let name = opt?.name ?? BrainNames.prettify(key)
            let fallback = opt?.default.flatMap { $0.isEmpty ? nil : $0 }
            let oldVal = fromMap[key].flatMap { $0.isEmpty ? nil : $0 } ?? fallback
            let newVal = toMap[key].flatMap { $0.isEmpty ? nil : $0 } ?? fallback
            let newLabel = newVal.map { BrainPicker.optionLabel($0) } ?? "Default"
            if let oldVal, oldVal != newVal {
                return "\(name): \(BrainPicker.optionLabel(oldVal)) → \(newLabel)"
            }
            return "\(name): \(newLabel)"
        }
    }
}

struct SystemNote: View {
    var item: Item
    var data: SystemData
    var body: some View {
        HStack(spacing: 6) {
            Image(systemName: data.level == .error ? "exclamationmark.octagon" : data.level == .warning ? "exclamationmark.triangle" : "info.circle")
                .foregroundStyle(data.level == .error ? AcornColor.rust : data.level == .warning ? AcornColor.amber : AcornColor.inkTertiary)
            Text(item.text ?? "").foregroundStyle(AcornColor.inkSecondary)
        }
        .font(.acornCaption)
        .frame(maxWidth: .infinity)
        .multilineTextAlignment(.center)
        .padding(.vertical, 2)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel((data.level == .error ? "Error: " : data.level == .warning ? "Warning: " : "") + (item.text ?? ""))
    }
}

struct TurnSummaryView: View {
    var data: TurnSummaryData
    /// The user stopped the turn: no check mark.
    var stopped = false
    @Environment(AcornStore.self) private var store
    @AppStorage(ThreadDisplay.key) private var display = ThreadDisplay()

    var body: some View {
        let parts = Self.parts(data, display: display) { store.modelName(for: $0) ?? store.sourceName(for: $0) }
        if !parts.isEmpty {
            HStack(spacing: 6) {
                Image(systemName: stopped ? "stop.fill" : "checkmark").font(.system(size: stopped ? 6 : 8, weight: .heavy))
                Text(parts.joined(separator: " · "))
            }
            .font(.acornMicro)
            .foregroundStyle(AcornColor.inkSecondary)
            .padding(.top, -4)
        }
    }

    /// The parts of the line the user chose to see. A part the turn has no value for is left out.
    static func parts(_ data: TurnSummaryData, display: ThreadDisplay, modelName: (Brain) -> String) -> [String] {
        var p: [String] = []
        if display.summaryTime {
            let s = Double(data.durationMs) / 1000
            p.append(s < 60 ? String(format: s < 10 ? "%.1fs" : "%.0fs", s) : "\(Int(s) / 60)m \(Int(s) % 60)s")
        }
        if display.summaryTools, data.toolCalls > 0 { p.append("\(data.toolCalls) tool\(data.toolCalls == 1 ? "" : "s")") }
        if display.summaryModel, let brain = data.brain { p.append(modelName(brain)) }
        if display.summaryTokens, let u = data.usage { p.append("\((u.inputTokens + u.outputTokens).compact) tokens") }
        return p
    }
}
