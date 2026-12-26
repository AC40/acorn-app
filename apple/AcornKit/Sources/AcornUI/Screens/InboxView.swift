import SwiftUI

/// What waits for the owner, across all bots. From top to bottom: requests
/// that need an answer, new notes (open, to read and answer here), then the
/// notes already read, one line each, by day.
public struct InboxView: View {
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    /// Answers sent from here, by note, so that the note says so while the page is open.
    @State private var replies: [String: String] = [:]
    @State private var shownStacks = Self.pageSize

    @State private var build = InboxBuild()

    private static let pageSize = 40

    public init() {}

    public var body: some View {
        let approvals = store.pendingApprovals
        let digest = InboxDigest(store.inboxNotes)
        let isEmpty = approvals.isEmpty && store.inboxNotes.isEmpty
        let wanted = digest.new.count + min(shownStacks, digest.earlier.reduce(0) { $0 + $1.stacks.count })
        ScrollView {
            VStack(alignment: .leading, spacing: PageMetrics.spacing) {
                if !isEmpty || PageMetrics.showsDisplayTitle { header(waiting: approvals.count, new: store.unreadNotifications, isEmpty: isEmpty) }
                if isEmpty, app.system?.waiting.isEmpty != false {
                    if store.hasLoaded, store.bots.isEmpty {
                        FirstBotState(symbol: "tray", message: String(localized: "When a bot needs your OK, or a routine has news, it shows up here."))
                            .frame(minHeight: 420)
                    } else if store.hasLoaded {
                        EmptyStateView(avatar: Avatar(colors: ["#8BC98A", "#3F8F6B", "#D8EFA0"], seed: 42, shape: "cat"), title: String(localized: "All caught up"),
                                       message: String(localized: "When a bot needs your OK, or a routine has news, it shows up here."))
                            .frame(minHeight: 420)
                    } else {
                        SkeletonRows(count: 4)
                    }
                }
                if !approvals.isEmpty { needsYou(approvals) }
                WaitingShares()
                if !digest.new.isEmpty { newNotes(Array(digest.new.prefix(build.count))) }
                if !digest.earlier.isEmpty, build.count > digest.new.count { earlierNotes(digest.earlier, limit: build.count - digest.new.count) }
                if build.count >= wanted { SnoozedNotes(replies: $replies) }
            }
            .animation(Motion.standard, value: approvals.map(\.id))
            .animation(Motion.standard, value: digest.new.map(\.id))
            .padding(.horizontal, PageMetrics.horizontal)
            .padding(.vertical, PageMetrics.vertical)
            .frame(maxWidth: 760)
            .frame(maxWidth: .infinity, alignment: Alignment(horizontal: PageMetrics.side, vertical: .center))
        }
        .task(id: wanted) {
            repeat {
                try? await Task.sleep(for: .milliseconds(16))
                guard !Task.isCancelled else { return }
                build.grow(to: wanted)
            } while build.count < wanted
        }
        .scrollDismissesKeyboard(.interactively)
        .background(AcornColor.page)
        .refreshable {
            await store.refreshApprovals()
            await store.refreshNotifications()
        }
        .navigationTitle("Inbox")
        .accessibilityIdentifier("inbox")
    }

    // MARK: Sections

    private func header(waiting: Int, new: Int, isEmpty: Bool) -> some View {
        PageHeader(String(localized: "Inbox"), isEmpty ? nil : Self.summary(waiting: waiting, new: new))
    }

    /// The state of the inbox in one line.
    static func summary(waiting: Int, new: Int) -> String {
        let requests = waiting == 1 ? String(localized: "1 request needs you") : String(localized: "\(waiting) requests need you")
        let notes = new == 1 ? String(localized: "1 new note") : String(localized: "\(new) new notes")
        switch (waiting, new) {
        case (0, 0): return String(localized: "You are all caught up.")
        case (_, 0): return requests
        case (0, _): return notes
        default: return "\(requests) · \(notes)"
        }
    }

    private func needsYou(_ approvals: [ApprovalRequest]) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            sectionTitle(String(localized: "Needs you"))
            ApprovalList(approvals: approvals, showsBot: true) { app.open(approval: $0) }
        }
        .approvalKeys(for: approvals)
    }

    private func newNotes(_ stacks: [InboxStack]) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                sectionTitle(String(localized: "New"))
                Spacer()
                Button("Mark All Read") { Task { await store.markNotificationsRead() } }
                    .buttonStyle(.acornSecondary(small: true))
            }
            ForEach(stacks) { stack in
                NoteCard(stack: stack, isNew: true, replies: $replies)
                    .acornGroup()
                    .transition(.asymmetric(insertion: .opacity, removal: .opacity.animation(.easeOut(duration: 0.12))))
            }
        }
    }

    @ViewBuilder private func earlierNotes(_ days: [InboxDay], limit: Int) -> some View {
        let total = days.reduce(0) { $0 + $1.stacks.count }
        ForEach(Self.firstStacks(min(limit, shownStacks), of: days)) { day in
            VStack(alignment: .leading, spacing: 8) {
                sectionTitle(day.date.dayName)
                VStack(spacing: 0) {
                    ForEach(day.stacks) { stack in
                        if stack.id != day.stacks.first?.id { RowDivider(inset: NoteCard.textInset) }
                        NoteCard(stack: stack, isNew: false, replies: $replies)
                    }
                }
                .acornGroup()
            }
        }
        if total > shownStacks, limit >= shownStacks {
            Button("Show Older") { shownStacks += Self.pageSize }
                .buttonStyle(.acornSecondary(small: true))
                .frame(maxWidth: .infinity)
        }
    }

    /// The first `limit` entries, still by day.
    static func firstStacks(_ limit: Int, of days: [InboxDay]) -> [InboxDay] {
        var left = limit
        var result: [InboxDay] = []
        for day in days where left > 0 {
            result.append(InboxDay(date: day.date, stacks: Array(day.stacks.prefix(left))))
            left -= day.stacks.count
        }
        return result
    }

    private func sectionTitle(_ title: String) -> some View {
        Text(title).acornSectionLabel().accessibilityAddTraits(.isHeader)
            .padding(.horizontal, PageMetrics.labelInset)
    }
}

/// How many notes are built. The first frame has those that can be on screen;
/// the others follow, twice as many with each step. Once all are there it is
/// over: a note that comes later must not take one away, or what is being
/// typed in it is lost.
struct InboxBuild {
    private(set) var count = 8

    mutating func grow(to wanted: Int) {
        if count < wanted { count *= 2 }
        // With no notes yet, the first ones that load still come in steps.
        if wanted > 0, count >= wanted { count = .max }
    }
}

/// One entry of the inbox: a note, or the runs of one routine with the newest
/// on top. New ones are open; read ones are one line that opens in place.
struct NoteCard: View {
    var stack: InboxStack
    var isNew: Bool
    @Binding var replies: [String: String]

    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @State private var isOpen: Bool
    @State private var showsOlder = false
    @State private var isReplying = false
    @State private var hovering = false

    /// The Mac has small buttons; a thumb needs tall ones.
    #if os(macOS)
    private static let isPointer = true
    private static let quiet = AcornIconButtonStyle.acornBar
    #else
    private static let isPointer = false
    private static let quiet = AcornIconButtonStyle(size: 40, hugs: true)
    #endif
    private static let avatarSize: CGFloat = 30
    private static let padding: CGFloat = 12
    /// Where the text starts: under the title, right of the avatar.
    static let textInset: CGFloat = padding + avatarSize + 12

    init(stack: InboxStack, isNew: Bool, replies: Binding<[String: String]>) {
        self.stack = stack
        self.isNew = isNew
        _replies = replies
        _isOpen = State(initialValue: isNew)
    }

    private var note: AcornNotification { stack.newest }
    private var bot: Bot? { store.bot(note.botId) }
    /// A note of the server itself (its disk, its backups), not of a bot.
    private var isFromServer: Bool { (note.botId ?? "").isEmpty }

    /// The page that a note of the server names ("Settings › Connections"). The server writes English.
    private var settingsPage: SettingsSection {
        SettingsSection.allCases.first { note.body.contains("Settings › \($0.name.key)") } ?? .backup
    }

    /// The server titles the note of a failed run "<routine> failed".
    private var isFailure: Bool {
        store.routines.contains { $0.botId == note.botId && note.title == "\($0.name) failed" }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            header
            if isOpen {
                details
                    .padding(.leading, Self.textInset - Self.padding)
                    .padding(.trailing, 4)
                    .groupRow(vertical: 0)
                    .padding(.bottom, 14)
                    .transition(.reveal)
            }
        }
        .onHover { hovering = $0 }
        #if os(iOS)
        // The menu lifts the entry off its card: it needs a ground of its own.
        .acornSurface(stroke: .clear)
        .contentShape(.contextMenuPreview, RoundedRectangle(cornerRadius: Radius.l, style: .continuous))
        #endif
        .contextMenu { menu }
    }

    // MARK: Header

    private var header: some View {
        Button { Motion.toggle(opening: !isOpen) { isOpen.toggle() } } label: {
            HStack(alignment: .top, spacing: 12) {
                avatar.frame(width: Self.avatarSize, height: Self.avatarSize)
                VStack(alignment: .leading, spacing: 2) {
                    HStack(alignment: .firstTextBaseline, spacing: 6) {
                        if isFailure {
                            Image(systemName: "exclamationmark.triangle.fill").font(.acornCaption).foregroundStyle(AcornColor.rust)
                                .accessibilityLabel("Failed")
                        }
                        Text(note.title).font(.acornBody.weight(isNew ? .semibold : .medium)).foregroundStyle(AcornColor.ink)
                            .lineLimit(isOpen ? nil : 1).multilineTextAlignment(.leading)
                        if stack.notes.count > 1 {
                            Text("×\(stack.notes.count)").font(.acornCaption).monospacedDigit().foregroundStyle(AcornColor.inkSecondary)
                                .accessibilityLabel("\(stack.notes.count) notes")
                        }
                        Spacer(minLength: Space.s)
                        time
                    }
                    subtitle
                }
            }
            .groupRow(vertical: Self.padding)
            .contentShape(Rectangle())
        }
        .buttonStyle(.acornRow)
        .accessibilityElement(children: .combine)
        .accessibilityHint(isOpen ? "Closes the note" : "Opens the note")
        .overlay(alignment: .topTrailing) {
            // In place of the time while the pointer is on a closed row.
            if hovering, !isOpen, bot != nil {
                Button { open(note) } label: { Image(systemName: "arrow.up.forward") }
                    .buttonStyle(.acornIcon(size: 26))
                    .help("Open in Chat")
                    .accessibilityLabel("Open in Chat")
                    .padding(8)
            }
        }
    }

    @ViewBuilder private var avatar: some View {
        if let bot {
            BlobView(avatar: bot.avatar, animated: false)
        } else {
            Image(systemName: "tray.fill").font(.system(size: 13, weight: .medium)).foregroundStyle(AcornColor.inkTertiary)
                .frame(width: Self.avatarSize, height: Self.avatarSize)
                .background(AcornColor.control, in: Circle())
        }
    }

    private var time: some View {
        Group {
            // Read notes are under their day, so the clock time says more.
            if isNew { RelativeTime(note.createdAt) } else { Text(note.createdAt, format: .dateTime.hour().minute()) }
        }
        .font(.acornCaption).monospacedDigit().foregroundStyle(AcornColor.inkSecondary)
        .opacity(hovering && !isOpen && bot != nil ? 0 : 1)
    }

    private var botName: String { bot?.name ?? (isFromServer ? "Acorn" : String(localized: "Deleted bot")) }

    @ViewBuilder private var subtitle: some View {
        if isOpen {
            Text(botName).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
        } else {
            // As much as two lines can show; VoiceOver reads no more either.
            let start = String((replies[note.id].map { String(localized: "You: \($0)") } ?? PlainText.fromMarkdown(note.body)).prefix(180))
            (Text(botName).foregroundStyle(AcornColor.ink) + Text(start.isEmpty ? "" : "  \(start)").foregroundStyle(AcornColor.inkSecondary))
                .font(.acornCallout).multilineTextAlignment(.leading)
                #if os(macOS)
                .lineLimit(1)
                #else
                .lineLimit(2)
                #endif
        }
    }

    // MARK: Details

    private var details: some View {
        VStack(alignment: .leading, spacing: 12) {
            text(of: note)
            if let reply = replies[note.id] {
                Label { Text("You replied: \(reply)").lineLimit(3) } icon: { Image(systemName: "arrowshape.turn.up.left.fill") }
                    .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
            }
            if isReplying, let bot {
                QuickReplyField(String(localized: "Reply to \(bot.name)…")) { text in
                    // One answer settles all runs of the entry.
                    let answered = stack
                    try await store.reply(to: answered.newest, text: text, settling: answered.unreadIds)
                    replies[answered.newest.id] = text
                    isReplying = false
                } cancel: { Motion.toggle(opening: false) { isReplying = false } }
                .transition(.reveal)
            } else {
                actions
            }
            if stack.notes.count > 1 { olderNotes }
        }
    }

    @ViewBuilder private func text(of note: AcornNotification) -> some View {
        if !note.body.isEmpty {
            FoldedContent { MarkdownView(note.body, size: .body) }
        }
    }

    @ViewBuilder private var actions: some View {
        if bot != nil || isNew || isFromServer {
            // On a narrow card "Mark as Read" is only its symbol.
            ViewThatFits(in: .horizontal) {
                actionRow(words: true)
                actionRow(words: false)
            }
        }
    }

    private func actionRow(words: Bool) -> some View {
        HStack(spacing: Space.s) {
            if bot != nil {
                Button("Reply") { Motion.toggle(opening: true) { isReplying = true } }
                    .buttonStyle(.acornSecondary(small: Self.isPointer))
                Button("Open in Chat") { open(note) }
                    .buttonStyle(Self.quiet)
            }
            if isFromServer {
                let page = settingsPage
                Button(page.title) { app.openSettings(SettingsTarget(page)) }
                    .buttonStyle(.acornSecondary(small: Self.isPointer))
            }
            Spacer(minLength: 0)
            if isNew {
                Button { markRead() } label: {
                    HStack(spacing: 5) {
                        Image(systemName: "checkmark")
                        if words { Text("Mark as Read") }
                    }
                }
                .buttonStyle(Self.quiet)
                .accessibilityLabel("Mark as Read")
                .help("Mark as Read")
                .padding(.trailing, -8)
            }
        }
        .lineLimit(1)
    }

    private var olderNotes: some View {
        VStack(alignment: .leading, spacing: 12) {
            Button { Motion.toggle(opening: !showsOlder) { showsOlder.toggle() } } label: {
                HStack(spacing: 5) {
                    Text(stack.older.count == 1 ? "1 earlier note" : "\(stack.older.count) earlier notes")
                    Image(systemName: "chevron.down").font(.system(size: 8, weight: .bold)).rotationEffect(.degrees(showsOlder ? 180 : 0))
                }
                .font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.inkSecondary)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            if showsOlder {
                VStack(alignment: .leading, spacing: 12) {
                    ForEach(stack.older) { older in
                        RowDivider(inset: 0)
                        HStack {
                            Text(older.createdAt, format: isNew ? .dateTime.weekday(.wide).hour().minute() : .dateTime.hour().minute())
                                .font(.acornCaption.weight(.medium)).monospacedDigit().foregroundStyle(AcornColor.inkSecondary)
                            Spacer()
                            if bot != nil {
                                Button { open(older) } label: { Image(systemName: "arrow.up.forward") }
                                    .buttonStyle(.acornIcon(size: 26)).help("Open in Chat").accessibilityLabel("Open in Chat")
                            }
                        }
                        text(of: older)
                    }
                }
                .transition(.reveal)
            }
        }
    }

    // MARK: Actions

    @ViewBuilder private var menu: some View {
        if bot != nil {
            Button("Open in Chat", systemImage: "bubble.left") { open(note) }
            Button("Reply", systemImage: "arrowshape.turn.up.left") {
                Motion.toggle(opening: true) { isOpen = true; isReplying = true }
            }
        }
        if isNew { Button("Mark as Read", systemImage: "envelope.open") { markRead() } }
        if !note.body.isEmpty { Button("Copy", systemImage: "doc.on.doc") { Clipboard.copy(note.body) } }
        NoteMenuItems(notes: stack.notes)
    }

    private func markRead() {
        let ids = stack.unreadIds
        Task { await store.markNotificationsRead(ids) }
    }

    /// Opens the chat at what the note is about.
    private func open(_ note: AcornNotification) {
        guard let bot else { return }
        if isNew { markRead() }
        app.open(bot: bot.id, item: note.itemId)
    }
}
