import SwiftUI

/// A bot's one long thread: streaming items, infinite scroll up, composer.
/// A group's thread is the same view, with `bot` a stand-in for the group
/// (`AcornStore.standIn(for:)`) and each item drawn as its member's.
public struct ThreadView: View {
    /// The bot, or the stand-in for the group, the task or the side question.
    var bot: Bot
    var kind: ThreadKind
    private var group: BotGroup? { kind.group }
    private var task: BotTask? { kind.task }
    /// False beside another thread: that one gets the app's keys (find,
    /// focus, reply).
    var takesCommands = true
    @Environment(\.pageVisit) private var visit
    /// False while the chat is put aside (`KeptPage`). For actions: nothing is drawn by it.
    private var isOn: Bool { visit?.isOn ?? true }
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @Environment(\.voiceModeView) private var voiceModeView
    @State private var position = ScrollPosition(edge: .bottom)
    @State private var scroller = ThreadScroller()
    private let presence = AppPresence.shared
    @AppStorage(ThreadDisplay.key) private var display = ThreadDisplay()
    /// Reply, find and jumps of this thread.
    @State private var focus = ThreadFocus()
    @State private var place = ThreadPlace()
    @State private var work = ThreadWork()

    public init(bot: Bot) {
        self.bot = bot
        kind = .chat
    }

    public init(group: BotGroup, standIn: Bot) {
        self.bot = standIn
        kind = .group(group)
    }

    init(task: BotTask, standIn: Bot, takesCommands: Bool) {
        self.bot = standIn
        kind = .task(task)
        self.takesCommands = takesCommands
    }

    init(side: SideChat, standIn: Bot) {
        self.bot = standIn
        kind = .side(side)
        self.takesCommands = false
    }

    /// A task's thread always shows its steps: they are what it is for.
    private var shownDisplay: ThreadDisplay {
        guard task != nil, display.toolCalls == .hidden else { return display }
        var d = display
        d.toolCalls = .steps
        return d
    }

    /// What the avatars in the thread show. A task's stand-in does not know
    /// its turn: there the newest one runs.
    private func workNow(_ thread: ThreadStore) -> ThreadWork.Now {
        let status = bot.status
        guard status.state.isBusy else { return .init() }
        return .init(turn: status.currentTurnId ?? thread.items.last { $0.turnId != nil }?.turnId, mood: BlobMood(status),
                     answers: Dictionary(status.answers.map { ($0.turnId, BlobMood($0.status)) }, uniquingKeysWith: { a, _ in a }),
                     typing: BlobMood(typingStatus(thread) ?? status))
    }

    /// The status the typing dots show: of an answer before that of the work
    /// beside it. Nil while the words themselves come in.
    private func typingStatus(_ thread: ThreadStore) -> BotStatus? {
        let status = bot.status
        // A thinking item that is hidden does not count: the dots then stand for it.
        let streams = thread.items.filter {
            $0.status == .streaming && (($0.kind == .assistantMessage && $0.besideRoutineName == nil) || ($0.kind == .thinking && display.showsThinking))
        }
        let all = status.answers.map(\.status) + (status.answers.contains { $0.turnId == status.currentTurnId } ? [] : [status])
        let types = all.filter { $0.state == .thinking || $0.state == .working }
        if all.count == 1 { return streams.isEmpty ? types.first : nil }
        return types.first { s in !streams.contains { $0.turnId == s.currentTurnId } }
    }

    /// Who the typing dots stand for: in a group the member answering now.
    private var typingBot: Bot {
        guard let group, let b = store.bot(group.status.botId) else { return bot }
        return b
    }

    public var body: some View { WhileOnShow { page } }

    @ViewBuilder private var page: some View {
        @Bindable var previews = focus.previews
        let thread = store.thread(for: bot)
        let allRows = scroller.rows(of: thread, display: shownDisplay)
        let room = scroller.room
        // While the chat opens its end is on screen for a moment: not seen yet.
        let seen = scroller.followsEnd || scroller.isOpening || !presence.isActive ? nil : thread.seenSeq
        // What the rows show of the bot and the group's members: no status,
        // so that "Thinking…" or a new preview does not draw every row again.
        let rowBot = bot.forRows
        let authors = group.map { g in Dictionary(store.members(of: g).map { ($0.id, $0.forRows) }, uniquingKeysWith: { a, _ in a }) } ?? [:]
        ScrollView {
            RowStack {
                header(thread)
                    // A match at the very start can be scrolled out from under the bar.
                    .padding(.top, focus.find.isOpen ? findBar : 0)
                    .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { room.header = $0 }
                ThreadRows(rows: allRows, bot: rowBot, authors: authors, isCommand: task?.kind == .command, seen: seen, thread: thread,
                           place: place, room: room)
                if showsTyping(thread) {
                    let typing = typingBot
                    let opens = !Self.endsWithBot(allRows, id: typing.id, inGroup: group != nil)
                    BotRowFrame(bot: typing, showsAvatar: opens, isTyping: true) {
                        HStack(spacing: 8) {
                            TypingDots()
                            if group != nil {
                                // A member who takes over has their name above the dots (`BotRowFrame`).
                                if let detail = bot.status.detail {
                                    Text(opens ? detail : "\(typing.name.isolated) · \(detail)")
                                        .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                                } else if !opens {
                                    Text(typing.name).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                                }
                            } else if let detail = typingStatus(thread)?.detail {
                                Text(detail).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                            }
                        }
                        .padding(.vertical, 4)
                    }
                    .threadWidth().frame(maxWidth: .infinity)
                    .transition(.opacity)
                }
                Color.clear.frame(height: 4)
            }
            .padding(.horizontal, ThreadMetrics.contentInset > 0 ? 24 : 16)
            .padding(.vertical, 16)
            // Never shorter than the visible area. A scroll view that is
            // anchored to its end shows shorter content pushed down by an
            // inset; the bar that hides text under the toolbar was then drawn
            // at that inset, in the middle of the thread, and a new thread
            // jumped from the bottom to the top with its first message.
            .frame(minHeight: scroller.viewport, alignment: .top)
            .background(ScrollProbe(handle: scroller.handle))
            .animation(scroller.isOpening ? nil : Motion.standard, value: thread.items.last?.id)
        }
        .accessibilityIdentifier("thread")
        .scrollPosition($position)
        .defaultScrollAnchor(.bottom)
        // At the end: stay there. Reading further up: keep the text still
        // while the bot writes below. (What changes above: `RowRoom.hold`.)
        .defaultScrollAnchor(scroller.followsEnd ? .bottom : .top, for: .sizeChanges)
        .onScrollGeometryChange(for: ThreadScroller.Metrics.self) { g in
            ThreadScroller.Metrics(content: g.contentSize.height, container: g.containerSize, offset: g.contentOffset.y,
                                   bottomInset: g.contentInsets.bottom, topInset: g.contentInsets.top)
        } action: { old, new in scroller.scrolled(from: old, to: new) }
        .onScrollPhaseChange { _, phase in
            scroller.touched(phase == .tracking || phase == .interacting)
        }
        .takesRoom()
        .onChange(of: focus.refolded) { _, fold in if let fold { scroller.folded(fold.itemId) } }
        .onChange(of: thread.revision) { scroller.changed() }
        .onChange(of: presence.isActive) { _, active in
            if active { scroller.returned() }
        }
        .scrollDismissesKeyboard(.interactively)
        #if os(iOS)
        // A tap anywhere in the thread puts the keyboard away, as in
        // Messages and Telegram. Simultaneous, so that links, buttons,
        // approval cards and tool-call rows still get the same tap.
        .simultaneousGesture(TapGesture().onEnded { Keyboard.dismiss() })
        // The header floats over the thread (a glass back button, name
        // capsule and avatar): the text fades out softly under it.
        .scrollEdgeEffectStyle(.soft, for: .top)
        .scrollEdgeEffectHidden(true, for: .bottom)
        #else
        // No bar: the name capsule and the details switch float over the
        // thread. (A hard edge drew a black band across the window.) The
        // system's soft edge hardly fades without a toolbar background, so
        // the text fades out into the thread's own colour under the items:
        // no band, and nothing to read behind the name.
        .scrollEdgeEffectHidden(true, for: .top)
        .overlay(alignment: .top) {
            // Solid behind the toolbar items, then 28 points of fade.
            let fade: CGFloat = 28
            let total = max(scroller.toolbarHeight + fade, 1)
            CanvasFade(stops: [.init(color: AcornColor.canvas, location: 0),
                               .init(color: AcornColor.canvas, location: scroller.toolbarHeight * 0.75 / total),
                               .init(color: AcornColor.canvas.opacity(0), location: 1)])
                .frame(height: total)
                // The overlay starts under the toolbar; the fade starts at
                // the window's top edge.
                .offset(y: -scroller.toolbarHeight)
                .allowsHitTesting(false)
        }
        #endif
        .background(AcornColor.canvas)
        .overlay(alignment: .bottom) {
            // Shown while reading far up. The scroll offset changes without
            // an animation, so the button would pop in and out without this.
            jumpButton(thread)
        }
        #if os(iOS)
        // The thread scrolls on under the message field and fades into its
        // own colour there. Not a `safeAreaBar`: over pictures or dark code
        // the system turned that bar, its edge and all in it dark, in a
        // light theme too.
        .safeAreaInset(edge: .bottom, spacing: 0) {
            // At the end of a swipe back the tab bar fades in at this
            // place: the message field fades out under it, so the two are
            // never read through each other.
            bottomBar(thread)
                .opacity(app.botListOnScreen ? 0 : 1)
                .animation(.easeOut(duration: 0.15), value: app.botListOnScreen)
                .background(alignment: .top) {
                    // The same soft start above a tall draft, and nothing
                    // to read below the field.
                    VStack(spacing: 0) {
                        CanvasFade(stops: [.init(color: AcornColor.canvas.opacity(0), location: 0), .init(color: AcornColor.canvas.opacity(0.94), location: 1)])
                            .frame(height: 46)
                        CanvasFade(stops: [.init(color: AcornColor.canvas.opacity(0.94), location: 0), .init(color: AcornColor.canvas, location: 1)])
                    }
                        .padding(.top, -18)
                        .ignoresSafeArea(edges: .bottom)
                        .allowsHitTesting(false)
                }
        }
        #else
        .safeAreaInset(edge: .bottom, spacing: 0) {
            bottomBar(thread)
                .background(alignment: .top) {
                    CanvasFade(stops: [.init(color: AcornColor.canvas.opacity(0), location: 0), .init(color: AcornColor.canvas, location: 0.25)])
                        .padding(.top, -18)
                        .ignoresSafeArea(edges: .bottom)
                        .allowsHitTesting(false)
                }
        }
        #endif
        // The newest page, as it is when the reader leaves, opens the
        // thread at the next launch (no placeholders).
        .onDisappear { if isOn { left(thread) } }
        .visitTask(id: bot.threadId) { await open(thread) }
        #if os(iOS)
        // Part of the bar while it is open: the thread fades out under both.
        .safeAreaBar(edge: .top, spacing: 0) {
            if focus.find.isOpen {
                FindBar(focus: focus, botId: bot.id)
                    .padding(.horizontal, 16)
                    .padding(.vertical, 6)
                    .transition(.toastFromTop)
            }
        }
        #else
        // Find in the thread floats over its top; it changes nothing below.
        .overlay(alignment: .top) {
            if focus.find.isOpen {
                FindBar(focus: focus, botId: bot.id)
                    .padding(.horizontal, 16)
                    .padding(.top, 8)
                    .transition(.toastFromTop)
            }
        }
        #endif
        .onChange(of: focus.jump) { _, jump in
            guard let jump else { return }
            move { try await scroll(to: jump, thread) }
        }
        .onChange(of: app.jumpTarget) { _, _ in takeJumpTarget() }
        .onChange(of: app.findToken) { if canFind { withAnimation(Motion.enter) { focus.find.open() } } }
        .onChange(of: app.findNextToken) {
            guard canFind else { return }
            if !focus.find.isOpen { withAnimation(Motion.enter) { focus.find.open() } } else { focus.find.next() }
        }
        .onChange(of: app.findPreviousToken) {
            guard canFind else { return }
            if !focus.find.isOpen { withAnimation(Motion.enter) { focus.find.open() } } else { focus.find.previous() }
        }
        .onChange(of: app.questionToken) { if canFind { move { try await goToQuestion(app.questionStep, thread) } } }
        .onChange(of: app.replyToken) { if canFind { replyToLast(thread) } }
        .onChange(of: bot.id) {
            focus.draft.clear()
            withAnimation(Motion.exit) { focus.closeFind() }
            focus.find.query = ""
        }
        .modifier(ThreadLinking(focus: focus, bot: bot, kind: kind))
        .modifier(ThreadDrop(draft: focus.draft, name: bot.name))
        .sheet(item: $previews.openFile) { TextFileView(file: $0, target: bot.id) }
        .environment(focus)
        .environment(work)
        .onChange(of: workNow(thread), initial: true) { work.set($1) }
        .environment(\.threadKind, kind.forRows)
        .environment(\.threadLastUserSeq, thread.items.last { $0.kind == .userMessage && $0.status != .queued }?.seq ?? 0)
        .environment(\.threadTakesCommands, takesCommands)
        .approvalKeys(for: approvalsWithKeys)
    }

    /// The waiting requests of this thread, the oldest first. Beside a chat
    /// that has some of its own, that chat keeps the keys.
    private var approvalsWithKeys: [ApprovalRequest] {
        if !takesCommands, let chat = store.group(task?.groupId)?.threadId ?? store.bot(task?.botId ?? kind.side?.botId)?.threadId,
           store.pendingApprovals(thread: chat).contains(where: \.isPermission) { return [] }
        return store.pendingApprovals(thread: bot.threadId).sorted { ($0.createdAt, $0.id) < ($1.createdAt, $1.id) }
    }

    /// Search and replies are for chats.
    private var canFind: Bool { task == nil && takesCommands && isOn }

    /// A search hit from the palette or the bot list for this bot.
    private func takeJumpTarget() {
        guard let target = app.jumpTarget, target.botId == bot.id, store.thread(for: bot).loaded else { return }
        app.jumpTarget = nil
        if let q = target.query, !SearchQuery(q).isEmpty {
            focus.find.query = q
            withAnimation(Motion.enter) { focus.find.open() }
        }
        focus.go(to: target.itemId, seq: target.seq)
    }

    /// ⌥⌘R: quote the selected text, else reply to the match the find bar
    /// points at, else to the last
    /// message of the bot (or of anyone).
    private func replyToLast(_ thread: ThreadStore) {
        #if os(macOS)
        if focus.picked != nil { focus.quotePick(); return }
        #endif
        if focus.find.isOpen, let hit = focus.find.currentHit, let item = thread.item(hit.itemId), item.isMessage {
            focus.draft.reply(to: item)
            return
        }
        let messages = thread.items.filter(\.isMessage)
        if let item = messages.last(where: { $0.author.type != .user }) ?? messages.last {
            focus.draft.reply(to: item)
        }
    }

    /// Loads older pages until the message is there, scrolls it to the
    /// middle and lets it glow for a moment.
    private func scroll(to jump: ThreadFocus.Jump, _ thread: ThreadStore) async throws {
        // A notification for an item that is not loaded and whose place
        // is unknown: stay at the end of the thread.
        guard jump.seq > 0 || thread.item(jump.itemId) != nil else { return }
        let focus = focus, scroller = scroller, under = focus.find.isOpen ? findBar : 0
        var shown: String?
        try await scroller.travel {
            var found: String? = thread.item(jump.itemId)?.id
            if found == nil { found = try await thread.loadUntil(seq: jump.seq) }
            guard let found else { return nil }
            shown = found
            // A folded message is opened: the words looked for may be in its hidden part.
            focus.unfold(found)
            let all = scroller.rows
            let row = all.firstIndex { $0.contains(itemId: found) }
            if let row, case .events(let events) = all[row], events.count > 1 { focus.unfold(EventsRow.groupKey(events)) }
            return row.map { .row($0, in: all, .middle(under: under, point: { focus.find.hitPlace.y })) }
        }
        if let shown {
            await focus.flash(shown)
        } else {
            app.notice = .init(text: String(localized: "That message is no longer in the thread"), symbol: "questionmark.circle")
        }
    }

    /// To the user's previous or next question; older pages load until one is found.
    private func goToQuestion(_ by: Int, _ thread: ThreadStore) async throws {
        let scroller = scroller, place = place
        let found = try await scroller.travel {
            var all = scroller.rows
            var target = place.next(by, in: all)
            while by < 0, target == nil, thread.hasMoreBefore {
                let count = thread.items.count
                try await thread.loadOlder()
                guard thread.items.count > count else { break }
                all = scroller.rows
                target = place.next(by, in: all)
            }
            guard let target else { return by > 0 ? .end : nil }
            place.question = all[target].id
            return .row(target, in: all, .start(0.06))
        }
        if !found { app.notice = .init(text: String(localized: "No earlier question"), symbol: "text.bubble") }
    }

    /// Moves the thread; what goes wrong on the way shows as an error.
    private func move(_ go: @escaping () async throws -> Void) {
        let store = store
        Task {
            do { try await go() } catch { store.report(error) }
        }
    }

    /// The reader goes somewhere else. The next visit starts as a first one
    /// does, at the end and without the find bar; the draft stays.
    private func left(_ thread: ThreadStore) {
        thread.saveCacheSoon()
        focus.closeFind()
        focus.find.query = ""
        scroller.leave()
        #if os(macOS)
        ReadingPlace.leave(scroller.room)
        #endif
    }

    private func open(_ thread: ThreadStore) async {
        thread.opened()
        let room = scroller.room
        focus.thread = thread
        focus.scroller = scroller
        if !scroller.isAsLeft(thread) { focus.foldsBefore = 0 }
        focus.find.hitPlace.onChange = { room.place() }
        // Only the position: with the whole view the scroller would hold itself.
        let position = $position, visit = visit
        scroller.anchorToEnd = { position.wrappedValue.scrollTo(edge: .bottom) }
        scroller.isOn = { visit?.isOn ?? true }
        await scroller.open(thread)
        guard !Task.isCancelled else { return }
        // The last answer stays whole, and all that come after it.
        let folds = thread.items.last { $0.kind == .assistantMessage }?.seq ?? 0
        if focus.foldsBefore != folds { focus.foldsBefore = folds }
        await scroller.settle()
        guard !Task.isCancelled else { return }
        takeJumpTarget()
        #if os(macOS)
        // After a new text size: the row that was at the top is there again.
        if let kept = ReadingPlace.take(chat: bot.id) {
            _ = try? await scroller.travel(glides: false) {
                let all = scroller.rows
                return all.firstIndex { $0.id == kept.row }.map { .row($0, in: all, .part(kept.into)) }
            }
            guard !Task.isCancelled else { return }
            ReadingPlace.arrived(kept)
        }
        ReadingPlace.watch(room, chat: bot.id)
        #endif
    }

    /// What the find bar covers.
    #if os(iOS)
    /// There it is part of the bar, and the thread knows its inset.
    private var findBar: CGFloat { 0 }
    #else
    private var findBar: CGFloat { textScaled(50) }
    #endif

    /// Approvals whose items are not loaded, and the message field.
    private func bottomBar(_ thread: ThreadStore) -> some View {
        VStack(spacing: 8) {
            ApprovalList(approvals: orphanApprovals(thread)).threadWidth()
            if kind.takesReplies { TaskStrip(chatId: bot.id) }
            ReadingSlot()
            // The menu may cover at most about half of the thread.
            if let task, task.kind == .command {
                TaskCommandBar(task: task)
            } else {
                Composer(bot: bot, kind: kind.forRows, focus: focus, store: store, app: app,
                         voiceModeView: voiceModeView, menuMaxHeight: max(140, min(320, scroller.viewport * 0.55)))
                    // Its model keeps the store it was made with, and another
                    // server can have a bot with the same id (a backup).
                    .id(ObjectIdentifier(store))
            }
        }
        .padding(.horizontal, ThreadMetrics.contentInset > 0 ? 16 : 12)
        .padding(.top, 6)
        #if os(iOS)
        .padding(.bottom, 6)
        #else
        .padding(.bottom, 12)
        #endif
        .frame(maxWidth: .infinity)
    }

    /// True when the last row is the bot's (its avatar is then already there).
    /// In a group it must be the same member's.
    private static func endsWithBot(_ rows: [ThreadRow], id: String, inGroup: Bool) -> Bool {
        switch rows.last {
        case .work(let items, _), .thoughts(let items, _): return !inGroup || items.first?.author.id == id
        case .item(let item, _): return (item.kind == .assistantMessage || item.kind == .thinking) && item.besideRoutineName == nil && (!inGroup || item.author.id == id)
        default: return false
        }
    }

    @ViewBuilder
    private func header(_ thread: ThreadStore) -> some View {
        if !thread.loaded && thread.items.isEmpty {
            if let error = thread.loadError {
                ErrorMessageView(error) { Task { await thread.loadInitial(force: true) } }
                    .threadWidth().frame(maxWidth: .infinity)
            } else {
                ThreadSkeleton().threadWidth().frame(maxWidth: .infinity)
            }
        } else if thread.hasMoreBefore, let error = scroller.olderError {
            ErrorMessageView(error) { scroller.retryOlder() }
                .threadWidth().frame(maxWidth: .infinity)
        } else if thread.hasMoreBefore {
            HStack {
                Spacer()
                ProgressView().controlSize(.small)
                Spacer()
            }
            .padding(.vertical, 8)
        } else if let task {
            TaskIntro(task: task)
                .threadWidth().frame(maxWidth: .infinity)
        } else if let side = kind.side {
            SideIntro(side: side)
                .threadWidth().frame(maxWidth: .infinity)
        } else if let group {
            GroupIntro(group: group)
                .threadWidth().frame(maxWidth: .infinity)
        } else {
            ThreadIntro(bot: bot, starters: takesCommands && !thread.items.contains(where: \.isMessage))
                .threadWidth().frame(maxWidth: .infinity)
        }
    }

    private func showsTyping(_ thread: ThreadStore) -> Bool {
        task?.kind != .command && typingStatus(thread) != nil
    }

    /// Pending approvals of this thread whose items are not loaded.
    private func orphanApprovals(_ thread: ThreadStore) -> [ApprovalRequest] {
        let shown = Set(thread.items.compactMap { item -> String? in
            if case .approval(let a) = item.payload { return a.id }
            return nil
        })
        return store.pendingApprovals(thread: bot.threadId).filter { !shown.contains($0.id) }
    }

    private func jumpButton(_ thread: ThreadStore) -> some View {
        let new = scroller.followsEnd ? 0 : thread.unseenCount
        let shows = scroller.isFarUp || new > 0
        return JumpButton(shows: shows, new: new) { move(scroller.jump) } onQuestion: { by in
            move { try await goToQuestion(by, thread) }
        }
        #if os(iOS)
        // No margin to stand in: the text fades out above the button, so no
        // line is cut by it.
        .background(alignment: .bottom) {
            CanvasFade(stops: [.init(color: AcornColor.canvas.opacity(0), location: 0), .init(color: AcornColor.canvas.opacity(0.94), location: 0.4), .init(color: AcornColor.canvas.opacity(0.94), location: 1)])
                .padding(.top, -26)
                // On under the message field, to where that one's own fade is solid.
                .padding(.bottom, -28)
                .opacity(shows ? 1 : 0)
                .animation(Motion.quick, value: shows)
                .allowsHitTesting(false)
        }
        #endif
    }
}

/// Fades the thread out into the window's colour, under the bars at its top
/// and bottom. Drawn twice in a see-through theme: its canvas lets a little
/// of the text through, two of them let none.
private struct CanvasFade: View {
    var stops: [Gradient.Stop]

    var body: some View {
        let fade = LinearGradient(stops: stops, startPoint: .top, endPoint: .bottom)
        if AcornTheme.current.isTranslucent { fade.overlay(fade) } else { fade }
    }
}
