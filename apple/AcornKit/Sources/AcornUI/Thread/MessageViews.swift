import SwiftUI
import QuickLook

struct ThreadRowView: View, Equatable {
    var row: ThreadRow
    var bot: Bot
    var authors: [String: Bot] = [:]
    var isCommand = false

    nonisolated static func == (a: Self, b: Self) -> Bool { a.row == b.row && a.bot == b.bot && a.authors == b.authors && a.isCommand == b.isCommand }

    var body: some View {
        switch row {
        case .time(let date):
            TimeMark(date: date)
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
        case .events(let events):
            ThreadEventsView(events: events, bot: bot)
        case .item(let item, let showsAvatar, let continues):
            ItemView(item: item, bot: author(of: item), showsAvatar: showsAvatar, continues: continues)
        }
    }

    func author(of item: Item) -> Bot {
        guard item.kind != .botMessage, item.author.type == .bot, let id = item.author.id, id != bot.id, !authors.isEmpty else { return bot }
        return authors[id] ?? Self.formerMember(id: id, name: item.author.name, standIn: bot)
    }

    nonisolated static func formerMember(id: String, name: String?, standIn: Bot) -> Bot {
        var b = standIn
        b.id = id
        b.name = name ?? String(localized: "A bot")
        b.avatar = Avatar(colors: ["#A4988B", "#75695D", "#C9BBA9"], seed: id.unicodeScalars.reduce(0) { $0 &+ Int($1.value) })
        return b
    }
}

extension Bot {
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

private struct ThreadEventsView: View {
    var events: [ThreadEvent]
    var bot: Bot
    @Environment(\.threadKind) private var kind

    var body: some View {
        if let task = kind.task {
            VStack(alignment: .leading, spacing: 12) {
                ForEach(events) { e in
                    if e.kind == .botMessage { TaskOrderView(item: e.item, isFirst: e.item.text == task.prompt) } else { EventsRow(events: [e], bot: bot) }
                }
            }
        } else {
            EventsRow(events: events, bot: bot)
        }
    }
}

struct ItemView: View {
    static let runSpacing: CGFloat = 4
    var item: Item
    var bot: Bot
    var showsAvatar: Bool
    var continues = false

    var body: some View {
        switch item.payload {
        case .userMessage(let data):
            VStack(alignment: .trailing, spacing: 4) {
                if data.side != nil { SideCaption() }
                UserMessageView(item: item, data: data, bot: bot, continues: continues)
            }
            .messageChrome(item, bot: bot, trailing: true, continues: continues, gapBelow: RowRoom.spacing)
            .padding(.bottom, continues ? Self.runSpacing - RowRoom.spacing : 0)
        case .assistantMessage:
            AssistantMessageView(item: item, bot: bot, showsAvatar: showsAvatar)
                .modifier(MessageLinks(item: item, bot: bot))
                .messageChrome(item, bot: bot, inset: ThreadMetrics.contentInset, gapBelow: RowRoom.spacing)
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
        case .botMessage, .routineRun, .taskResults:
            EmptyView()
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
            ErrorMessageView(AcornError(code: data.code ?? "error", message: item.text ?? String(localized: "Something went wrong."), hint: data.hint))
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
        case .unknown:
            if let text = item.text, !text.isEmpty {
                Text(text).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).padding(.leading, ThreadMetrics.contentInset)
            }
        }
    }
}

@Observable @MainActor
final class ThreadWork {
    struct Now: Equatable {
        var turn: String?
        var mood = BlobMood.idle
        var answers: [String: BlobMood] = [:]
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

struct RowAvatar: View {
    var bot: Bot
    var turn: String?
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

struct SpeakerLine: View {
    var bot: Bot
    var turn: String?
    var isTyping = false

    var body: some View {
        HStack(spacing: 7) {
            #if !os(macOS)
            RowAvatar(bot: bot, turn: turn, isTyping: isTyping)
            #endif
            Text(bot.name).font(.acornCaption.weight(.semibold)).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
        }
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isHeader)
    }
}

struct BotRowFrame<Content: View>: View {
    var bot: Bot
    var showsAvatar: Bool
    var turn: String?
    var isTyping = false
    var namesSpeaker: Bool? = nil
    @ViewBuilder var content: Content
    @Environment(\.threadKind) private var kind

    private var speaks: Bool { namesSpeaker ?? (showsAvatar && kind.group != nil) }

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
            stack(spacing: 4)
        }
        }
        .padding(.top, startsTurnInGroup ? Self.turnGap : 0)
        #else
        stack(spacing: 6)
            .padding(.top, startsTurnInGroup ? Self.turnGap : 0)
        #endif
    }

    static var turnGap: CGFloat { 6 }
    private var startsTurnInGroup: Bool { speaks && kind.group != nil }

    private func stack(spacing: CGFloat) -> some View {
        VStack(alignment: .leading, spacing: spacing) {
            if speaks { SpeakerLine(bot: bot, turn: turn, isTyping: isTyping) }
            NoGuides { content.frame(maxWidth: .infinity, alignment: .leading) }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

struct MessageTokens: Equatable {
    var literals: [String]
    var skills: Set<String>
    var leadingCommand: Bool
    var links: [String: URL] = [:]

    init?(text: String, mentions: [Mention], skills: [Skill]) {
        literals = mentions.map(\.token).filter { $0.count > 1 }
        for m in mentions {
            switch m.kind {
            case .bot: links[m.token] = DeepLink.bot(m.id).url
            case .file:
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
            let place = a.range(r, of: plain)
            a[place].foregroundColor = AcornColor.accent
            a[place].font = font.weight(.semibold)
            if let url = links[String(plain[r])] { a[place].link = url }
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
    var continues = false
    @Environment(AcornStore.self) private var store
    @Environment(ThreadFocus.self) private var focus: ThreadFocus?
    #if os(macOS)
    @Environment(\.showsMessageActions) private var showsActions
    #endif

    var body: some View {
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
                    .linkPreviews(for: bot, finished: !item.isLocal)
                    .environment(\.messageTokens, MessageTokens(text: text, mentions: data.mentions, skills: store.skills))
                    .padding(.horizontal, 14).padding(BubbleShape.verticalRoom)
                    .background(AcornColor.userBubble, in: BubbleShape(hasTail: !continues))
                    .fixedSize(horizontal: false, vertical: true)
                    #if os(macOS)
                    .overlay(alignment: .bottomLeading) {
                        ZStack {
                            if continues, showsActions { MessageActions(item: item, bot: bot).transition(.opacity) }
                        }
                        .animation(Motion.fade, value: showsActions)
                        .alignmentGuide(.leading) { $0[.trailing] + 6 }
                        .padding(.bottom, 8)
                    }
                    #endif
            }
            if hasFooter { footer }
        }
        .frame(maxWidth: 560, alignment: .trailing)
        .frame(maxWidth: .infinity, alignment: .trailing)
        .padding(.leading, 48)
        .opacity(item.isLocal && item.localSend?.stage != .failed ? 0.75 : 1)
        .readsAsMessage(from: String(localized: "You"), at: item.createdAt)
    }

    private var shownSend: LocalSend? { item.localSend.flatMap { $0.stage == .sending ? nil : $0 } }
    private var app: ChannelKind? { data.source.flatMap { [.telegram, .slack].contains($0.kind) ? $0.kind : nil } }
    private var hasFooter: Bool { data.steered || data.voice || app != nil || shownSend != nil }

    private var footer: some View {
        HStack(spacing: 6) {
            if data.steered {
                Label("Steered", systemImage: "arrow.turn.down.right")
                    .labelStyle(.titleAndIcon)
                    .help("Sent while \(bot.name) worked. It read this without stopping.")
            }
            if data.voice { Image(systemName: "waveform").font(.system(size: 9, weight: .semibold)).accessibilityLabel("Spoken") }
            if app == .telegram {
                Label("via Telegram", systemImage: "paperplane.fill")
            } else if app == .slack {
                Label("via Slack", systemImage: "number")
            }
            if let shownSend { UnsentFooter(item: item, send: shownSend) }
        }
        .font(.acornMicro)
        .foregroundStyle(AcornColor.inkTertiary)
    }
}

struct EmailMessageView: View {
    var item: Item
    var data: UserMessageData
    var source: MessageSource
    @State private var expanded = false

    static let foldLines = 14

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            VStack(alignment: .leading, spacing: 0) {
                HStack(alignment: .top, spacing: 10) {
                    SymbolTile("envelope.fill", tint: AcornColor.amber)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(EmailWords.subject(source)).font(.acornBody.weight(.semibold)).foregroundStyle(AcornColor.ink)
                            .fixedSize(horizontal: false, vertical: true)
                        Text(String(localized: "From \(EmailWords.sender(source))")).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1).truncationMode(.middle)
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
        .frame(maxWidth: 560, alignment: .leading)
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isStaticText)
        .contextMenu {
            if let text = item.text { Button("Copy", systemImage: "doc.on.doc") { Clipboard.copy(text) } }
            if let from = source.fromAddress { Button("Copy Sender", systemImage: "at") { Clipboard.copy(from) } }
        }
    }

    var recipients: String? {
        var parts: [String] = []
        if let to = source.to, !to.isEmpty { parts.append(String(localized: "To \(to)")) }
        if let cc = source.cc, !cc.isEmpty { parts.append(String(localized: "Cc \(cc)")) }
        return parts.isEmpty ? nil : parts.joined(separator: " · ")
    }
    var isLong: Bool {
        guard let text = item.text else { return false }
        return text.count > 900 || text.split(separator: "\n", omittingEmptySubsequences: false).count > Self.foldLines
    }
}

struct BubbleShape: Shape {
    #if os(macOS)
    static let verticalRoom = EdgeInsets(top: 8, leading: 0, bottom: 10, trailing: 0)
    #else
    static let verticalRoom = EdgeInsets(top: 9, leading: 0, bottom: 9, trailing: 0)
    #endif

    var hasTail = true

    func path(in rect: CGRect) -> Path {
        let radius = min(17, rect.height / 2)
        let bubble = Path(roundedRect: rect, cornerRadius: radius, style: .continuous)
        guard hasTail else { return bubble }
        let right = rect.maxX, bottom = rect.maxY
        var tail = Path()
        tail.move(to: CGPoint(x: right - 20, y: bottom - 2))
        tail.addQuadCurve(to: CGPoint(x: right - 3, y: bottom + 5), control: CGPoint(x: right - 12, y: bottom + 3))
        tail.addQuadCurve(to: CGPoint(x: right - 5, y: bottom - 6), control: CGPoint(x: right - 7, y: bottom + 1))
        tail.closeSubpath()
        return bubble.union(tail)
    }
}

struct AssistantMessageView: View {
    var item: Item
    var bot: Bot
    var showsAvatar: Bool
    @Environment(\.threadKind) private var kind

    var body: some View {
        BotRowFrame(bot: bot, showsAvatar: showsAvatar, turn: item.turnId, namesSpeaker: namesSpeaker) {
            VStack(alignment: .leading, spacing: 6) {
                if let routine = item.besideRoutineName { BesideAnswerLabel(name: routine) }
                if item.saysNothingNew {
                    Label("Nothing new", systemImage: "checkmark").font(.acornCallout).foregroundStyle(AcornColor.inkTertiary)
                } else if let text = item.text, !text.isEmpty {
                    FoldableMarkdown(text: text, item: item, limit: .answer)
                } else if item.status == .streaming {
                    TypingDots().padding(.vertical, 6)
                }
                if let told = item.toldId, kind.group == nil { ToldFeedbackRow(botId: bot.id, toldId: told) }
                if item.status == .cancelled {
                    Label("Stopped", systemImage: "stop.circle").font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
                }
            }
            .padding(.top, 2)
            .padding(.bottom, item.besideRoutineName == nil ? 0 : 8)
        }
        .readsAsMessage(from: bot.name, at: item.createdAt)
    }

    private var namesSpeaker: Bool? {
        #if os(macOS)
        nil
        #else
        kind.group == nil ? showsAvatar : nil
        #endif
    }
}

struct ThinkingView: View {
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
                        ShimmerText(text: String(localized: "Thinking…"))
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
                        MarkdownView(text, size: .callout, color: AcornColor.inkSecondary)
                    }
                }
                    .padding(.leading, 10)
                    .overlay(alignment: .leading) { Rectangle().fill(AcornColor.hairlineStrong).frame(width: 2) }
                    .transition(.reveal)
            }
        }
    }

    var label: String {
        let s = Int(items.reduce(0) { $0 + $1.updatedAt.timeIntervalSince($1.createdAt) }.rounded())
        return s >= 2 ? String(localized: "Thought for \(s)s") : String(localized: "Thought briefly")
    }
}

struct ShimmerText: View {
    var text: String
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    var body: some View {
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

    var body: some View {
        let pictures = attachments.filter(\.isImage), others = attachments.filter { !$0.isImage }
        VStack(alignment: .trailing, spacing: 6) {
            if !pictures.isEmpty { PictureStrip(pictures: pictures) }
            if !others.isEmpty { FlowLayout(alignment: .trailing) { ForEach(others) { AttachmentChip(attachment: $0) } } }
        }
    }
}

struct AttachmentChip: View {
    var attachment: AttachmentRef
    @Environment(AcornStore.self) private var store
    @State private var previewURL: URL?
    @State private var loading = false

    var body: some View {
        Button(action: open) {
            HStack(spacing: 6) {
                Image(systemName: FileIcon.symbol(name: attachment.name, mime: attachment.mimeType, isDir: false))
                    .foregroundStyle(AcornColor.accent)
                    .opacity(loading ? 0 : 1)
                    .overlay { if loading { ProgressView().controlSize(.mini).accessibilityLabel("Loading") } }
                VStack(alignment: .leading, spacing: 0) {
                    Text(attachment.name).font(.acornCaption.weight(.medium)).lineLimit(1)
                    Text(ByteCountFormatter.string(fromByteCount: Int64(attachment.size), countStyle: .file)).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
                }
            }
            .padding(.horizontal, 10).padding(.vertical, 6)
            .acornSurface(radius: Radius.m)
        }
        .buttonStyle(.plain)
        .disabled(loading)
        .filePreview($previewURL)
    }

    private func open() {
        loading = true
        Task {
            do { previewURL = try await FilePreviewLoader.load(attachment: attachment, api: store.api) } catch { store.report(error) }
            loading = false
        }
    }
}

struct BotMessageView: View {
    var item: Item
    var data: BotMessageData
    var bot: Bot
    @Environment(AcornStore.self) private var store

    var body: some View {
        MarkdownView(item.text ?? "", size: .callout, color: AcornColor.inkSecondary)
            .frame(maxWidth: 640, alignment: .leading)
            .readsAsMessage(from: BotMessageWords.title(item, data, bot: bot, store: store), at: item.createdAt)
    }
}

struct TimeMark: View {
    var date: Date
    var body: some View {
        Text("\(Text(date.dayName).fontWeight(.semibold)) \(date, format: .dateTime.hour().minute())")
            .font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
            .frame(maxWidth: .infinity)
            .padding(.top, 10).padding(.bottom, 2)
            .accessibilityAddTraits(.isHeader)
    }
}

struct HandoffDivider: View {
    var item: Item
    var data: HandoffData
    @Environment(AcornStore.self) private var store

    var body: some View {
        LabeledRule {
            HStack(spacing: 6) {
                Image(systemName: "arrow.triangle.swap").font(.system(size: 10, weight: .semibold)).foregroundStyle(AcornColor.accent)
                Text(label).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).multilineTextAlignment(.center)
            }
            .fixedSize(horizontal: false, vertical: true)
            .layoutPriority(1)
        }
        .padding(.vertical, 8)
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isStaticText)
    }

    var label: String {
        let modelOptions = store.models(for: data.toBrain).first { $0.id == data.toBrain.model }?.options ?? []
        return data.label(
            text: item.text,
            sourceName: { store.sourceName(for: $0) },
            modelName: { store.modelName(for: $0) },
            modelOptions: modelOptions
        )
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
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.vertical, 2)
        .padding(.leading, ThreadMetrics.contentInset)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel((data.level == .error ? String(localized: "Error:") + " " : data.level == .warning ? String(localized: "Warning:") + " " : "") + (item.text ?? ""))
        .accessibilityAddTraits(.isStaticText)
    }
}

struct TurnSummaryView: View {
    var data: TurnSummaryData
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
            #if os(iOS)
            .padding(.top, -4)
            #endif
        }
    }

    static func parts(_ data: TurnSummaryData, display: ThreadDisplay, modelName: (Brain) -> String) -> [String] {
        var p: [String] = []
        if display.summaryTime {
            p.append(DurationWords.short(Double(data.durationMs) / 1000))
        }
        if display.summaryTools, data.toolCalls > 0 { p.append(data.toolCalls == 1 ? String(localized: "1 tool") : String(localized: "\(data.toolCalls) tools")) }
        if display.summaryModel, let brain = data.brain { p.append(modelName(brain)) }
        if display.summaryTokens, let u = data.usage { p.append((u.inputTokens + u.outputTokens).tokens) }
        return p
    }
}
