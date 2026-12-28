import SwiftUI

public struct ThreadView: View {
    var bot: Bot
    var kind: ThreadKind
    private var group: BotGroup? { kind.group }
    private var task: BotTask? { kind.task }
    var takesCommands = true
    @Environment(\.pageVisit) private var visit
    private var isOn: Bool { visit?.isOn ?? true }
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @Environment(\.voiceModeView) private var voiceModeView
    @State private var position = ScrollPosition(edge: .bottom)
    @State private var scroller = ThreadScroller()
    private let presence = AppPresence.shared
    @AppStorage(ThreadDisplay.key) private var display = ThreadDisplay()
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

    private var shownDisplay: ThreadDisplay {
        guard task != nil, display.toolCalls == .hidden else { return display }
        var d = display
        d.toolCalls = .steps
        return d
    }

    private func workNow(_ thread: ThreadStore) -> ThreadWork.Now {
        let status = bot.status
        guard status.state.isBusy else { return .init() }
        return .init(turn: status.currentTurnId ?? thread.items.last { $0.turnId != nil }?.turnId, mood: BlobMood(status),
                     answers: Dictionary(status.answers.map { ($0.turnId, BlobMood($0.status)) }, uniquingKeysWith: { a, _ in a }),
                     typing: BlobMood(typingStatus(thread) ?? status))
    }

    private func typingStatus(_ thread: ThreadStore) -> BotStatus? {
        let status = bot.status
        let streams = thread.items.filter {
            $0.status == .streaming && (($0.kind == .assistantMessage && $0.besideRoutineName == nil) || ($0.kind == .thinking && display.showsThinking))
        }
        let all = status.answers.map(\.status) + (status.answers.contains { $0.turnId == status.currentTurnId } ? [] : [status])
        let types = all.filter { $0.state == .thinking || $0.state == .working }
        if all.count == 1 { return streams.isEmpty ? types.first : nil }
        return types.first { s in !streams.contains { $0.turnId == s.currentTurnId } }
    }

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
        let seen = scroller.marksRowsSeen ? thread.seenSeq : nil
        let rowBot = bot.forRows
        let authors = group.map { g in Dictionary(store.members(of: g).map { ($0.id, $0.forRows) }, uniquingKeysWith: { a, _ in a }) } ?? [:]
        ScrollView {
            RowStack {
                header(thread)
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
        .simultaneousGesture(TapGesture().onEnded { Keyboard.dismiss() })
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
            let fade: CGFloat = 28
            let total = max(scroller.toolbarHeight + fade, 1)
            CanvasFade(stops: [.init(color: AcornColor.canvas, location: 0),
                               .init(color: AcornColor.canvas, location: scroller.toolbarHeight * 0.75 / total),
                               .init(color: AcornColor.canvas.opacity(0), location: 1)])
                .frame(height: total)
                .offset(y: -scroller.toolbarHeight)
                .allowsHitTesting(false)
        }
        #endif
        .background(AcornColor.canvas)
        .overlay(alignment: .bottom) {
            jumpButton(thread)
        }
        #if os(iOS)
        // The thread scrolls on under the message field and fades into its
        // own colour there. Not a `safeAreaBar`: over pictures or dark code
        // the system turned that bar, its edge and all in it dark, in a
        // light theme too.
        .safeAreaInset(edge: .bottom, spacing: 0) {
            bottomBar(thread)
                .opacity(app.botListOnScreen ? 0 : 1)
                .animation(.easeOut(duration: 0.15), value: app.botListOnScreen)
                .background(alignment: .top) {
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
        .onDisappear { if isOn { left(thread) } }
        .visitTask(id: bot.threadId) { await open(thread) }
        #if os(iOS)
        .safeAreaBar(edge: .top, spacing: 0) {
            if focus.find.isOpen {
                FindBar(focus: focus, botId: bot.id)
                    .padding(.horizontal, 16)
                    .padding(.vertical, 6)
                    .transition(.toastFromTop)
            }
        }
        #else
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

    private var mainChatOwnsApprovalKeys: Bool {
        guard !takesCommands, let chat = store.group(task?.groupId)?.threadId ?? store.bot(task?.botId ?? kind.side?.botId)?.threadId else { return false }
        return store.pendingApprovals(thread: chat).contains(where: \.isPermission)
    }

    private var approvalsWithKeys: [ApprovalRequest] {
        if mainChatOwnsApprovalKeys { return [] }
        return store.pendingApprovals(thread: bot.threadId).sorted { ($0.createdAt, $0.id) < ($1.createdAt, $1.id) }
    }

    private var canFind: Bool { task == nil && takesCommands && isOn }

    private func takeJumpTarget() {
        guard let target = app.jumpTarget, target.botId == bot.id, store.thread(for: bot).loaded else { return }
        app.jumpTarget = nil
        if let q = target.query, !SearchQuery(q).isEmpty {
            focus.find.query = q
            withAnimation(Motion.enter) { focus.find.open() }
        }
        focus.go(to: target.itemId, seq: target.seq)
    }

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

    private func scroll(to jump: ThreadFocus.Jump, _ thread: ThreadStore) async throws {
        guard jump.seq > 0 || thread.item(jump.itemId) != nil else { return }
        let focus = focus, scroller = scroller, under = focus.find.isOpen ? findBar : 0
        var shown: String?
        try await scroller.travel {
            var found: String? = thread.item(jump.itemId)?.id
            if found == nil { found = try await thread.loadUntil(seq: jump.seq) }
            guard let found else { return nil }
            shown = found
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

    private func move(_ go: @escaping () async throws -> Void) {
        let store = store
        Task {
            do { try await go() } catch { store.report(error) }
        }
    }

    private func left(_ thread: ThreadStore) {
        thread.saveCacheSoon()
        focus.closeFind()
        focus.find.query = ""
        scroller.leave()
        #if os(macOS)
        ReadingPlace.leave(scroller.room)
        #endif
    }

    private static func endAnchor(for position: Binding<ScrollPosition>) -> () -> Void {
        return { position.wrappedValue.scrollTo(edge: .bottom) }
    }

    private func open(_ thread: ThreadStore) async {
        thread.opened()
        let room = scroller.room
        focus.thread = thread
        focus.scroller = scroller
        if !scroller.isAsLeft(thread) { focus.foldsBefore = 0 }
        focus.find.hitPlace.onChange = { room.place() }
        let visit = visit
        scroller.anchorToEnd = Self.endAnchor(for: $position)
        scroller.isOn = { visit?.isOn ?? true }
        await scroller.open(thread)
        guard !Task.isCancelled else { return }
        let folds = thread.items.last { $0.kind == .assistantMessage }?.seq ?? 0
        if focus.foldsBefore != folds { focus.foldsBefore = folds }
        await scroller.settle()
        guard !Task.isCancelled else { return }
        takeJumpTarget()
        #if os(macOS)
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

    #if os(iOS)
    private var findBar: CGFloat { 0 }
    #else
    private var findBar: CGFloat { textScaled(50) }
    #endif

    private func bottomBar(_ thread: ThreadStore) -> some View {
        VStack(spacing: 8) {
            ApprovalList(approvals: orphanApprovals(thread)).threadWidth()
            if kind.takesReplies { TaskStrip(chatId: bot.id) }
            ReadingSlot()
            if let task, task.kind == .command {
                TaskCommandBar(task: task)
            } else {
                Composer(bot: bot, kind: kind.forRows, focus: focus, store: store, app: app,
                         voiceModeView: voiceModeView, menuMaxHeight: max(140, min(320, scroller.viewport * 0.55)))
                    .rebuiltPerServer(store)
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

    private static func endsWithBot(_ rows: [ThreadRow], id: String, inGroup: Bool) -> Bool {
        switch rows.last {
        case .work(let items, _), .thoughts(let items, _): return !inGroup || items.first?.author.id == id
        case .item(let item, _, _): return (item.kind == .assistantMessage || item.kind == .thinking) && item.besideRoutineName == nil && (!inGroup || item.author.id == id)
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
        .background(alignment: .bottom) {
            CanvasFade(stops: [.init(color: AcornColor.canvas.opacity(0), location: 0), .init(color: AcornColor.canvas.opacity(0.94), location: 0.4), .init(color: AcornColor.canvas.opacity(0.94), location: 1)])
                .padding(.top, -26)
                .padding(.bottom, -28)
                .opacity(shows ? 1 : 0)
                .animation(Motion.quick, value: shows)
                .allowsHitTesting(false)
        }
        #endif
    }
}

private struct CanvasFade: View {
    var stops: [Gradient.Stop]

    var body: some View {
        let fade = LinearGradient(stops: stops, startPoint: .top, endPoint: .bottom)
        if AcornTheme.current.isTranslucent { fade.overlay(fade) } else { fade }
    }
}
