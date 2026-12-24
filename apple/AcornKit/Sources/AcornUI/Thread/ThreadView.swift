import SwiftUI

/// A bot's one long thread: streaming items, infinite scroll up, composer.
/// A group's thread is the same view, with `bot` a stand-in for the group
/// (`AcornStore.standIn(for:)`) and each item drawn as its member's.
public struct ThreadView: View {
    public var bot: Bot
    public var group: BotGroup?
    /// Set in a background task's thread; `bot` is then its stand-in.
    var task: BotTask?
    /// Set in a side question's thread; `bot` is then its stand-in.
    var side: SideChat?
    /// False beside another thread: that one gets the app's keys (find,
    /// focus, reply).
    var takesCommands = true
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @State private var position = ScrollPosition(edge: .bottom)
    /// Reading far up: the button that jumps to the end shows. Only this
    /// flag is state; the distance itself changes on every scrolled frame,
    /// and as state it rebuilt the whole thread on every frame.
    @State private var showsJump = false
    /// Follow new items while the reader is at the bottom; stop once they scroll up.
    @State private var pinned = true
    /// Which rows are built. Empty spaces stand for the others: a plain
    /// stack of all rows measured each of them again for each streamed word,
    /// 70 ms at the end of a long thread and half a second after scrolling
    /// far up (Tools/ThreadBench).
    @State private var room = RowRoom()
    @State private var scroller = ScrollHandle()
    /// A finger is on the thread.
    @State private var dragged = false
    @State private var extending = false
    @State private var nearTop = false
    /// False until the first page is on screen, so that it appears without
    /// the insert animation that new messages get.
    @State private var settled = false

    /// Where the jump button (or opening the thread) went last.
    @State private var jumpedTo = 0
    /// Counts jumps: a new one takes over from one under way.
    @State private var trip = 0
    private let presence = AppPresence.shared

    @State private var lastResize = Date.distantPast
    /// When the width changed last (a panel opened, the window was resized).
    @State private var lastReflow = Date.distantPast
    /// When the chat was opened, and when the reader last scrolled by hand (Mac).
    @State private var openedAt = Date.distantPast
    @State private var scrolledAt = Date.distantPast
    /// Height of the visible area between the toolbar and the composer.
    @State private var viewport: CGFloat = 0
    /// Height of the toolbar over the thread (Mac): the fade under it.
    @State private var toolbarHeight: CGFloat = 0

    private struct ScrollMetrics: Equatable {
        var content: CGFloat
        var container: CGSize
        var offset: CGFloat
        var bottomInset: CGFloat
        var topInset: CGFloat
        /// How much content lies below the last visible line. The container
        /// size already leaves the insets out (toolbar above, composer
        /// below), and the offset counts from under the toolbar, so the
        /// visible part ends at offset + top inset + container height.
        /// (Adding the bottom inset here gave a distance that never reached
        /// zero, and the thread could stop following for no reason.)
        var fromBottom: CGFloat { content - offset - topInset - container.height }
        func resized(from old: ScrollMetrics) -> Bool {
            abs(content - old.content) > 0.5 || abs(container.width - old.container.width) > 0.5
                || abs(container.height - old.container.height) > 0.5 || abs(bottomInset - old.bottomInset) > 0.5
        }
    }

    @AppStorage(ThreadDisplay.key) private var display = ThreadDisplay()
    /// Reply, find and jumps of this thread.
    @State private var focus = ThreadFocus()
    @State private var place = ThreadPlace()
    @State private var work = ThreadWork()

    public init(bot: Bot) { self.bot = bot }

    public init(group: BotGroup, standIn: Bot) {
        self.bot = standIn
        self.group = group
    }

    init(task: BotTask, standIn: Bot, takesCommands: Bool) {
        self.bot = standIn
        self.task = task
        self.takesCommands = takesCommands
    }

    init(side: SideChat, standIn: Bot) {
        self.bot = standIn
        self.side = side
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

    public var body: some View {
        let thread = store.thread(for: bot)
        let allRows = rows(of: thread)
        let _ = room.use(allRows, thread: bot.threadId)
        // While the chat opens its end is on screen for a moment: not seen yet.
        let seen = pinned || !settled || !presence.isActive ? nil : thread.seenSeq
        // What the rows show of the bot and the group's members: no status,
        // so that "Thinking…" or a new preview does not draw every row again.
        let rowBot = bot.forRows
        let authors = group.map { g in Dictionary(store.members(of: g).map { ($0.id, $0.forRows) }, uniquingKeysWith: { a, _ in a }) } ?? [:]
        ScrollView {
            RowStack {
                header(thread)
                    // A match at the very start can be scrolled out from under the bar.
                    .padding(.top, focus.findOpen ? findBar : 0)
                    .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { room.header = $0 }
                ThreadRows(rows: allRows, bot: rowBot, authors: authors, isCommand: task?.kind == .command, seen: seen, thread: thread,
                           place: place, room: room)
                if showsTyping(thread) {
                    let typing = typingBot
                    BotRowFrame(bot: typing, showsAvatar: !Self.endsWithBot(allRows, id: typing.id, inGroup: group != nil), isTyping: true) {
                        HStack(spacing: 8) {
                            TypingDots()
                            if group != nil {
                                Text(bot.status.detail.map { "\(typing.name.isolated) · \($0)" } ?? typing.name)
                                    .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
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
            .frame(minHeight: viewport, alignment: .top)
            .background(ScrollProbe(handle: scroller))
            .animation(settled ? Motion.gentle(Motion.standard) : nil, value: thread.items.last?.id)
        }
        .accessibilityIdentifier("thread")
        .scrollPosition($position)
        .defaultScrollAnchor(.bottom)
        // At the end: stay there. Reading further up: keep the text still
        // while the bot writes below. (What changes above: `RowRoom.hold`.)
        .defaultScrollAnchor(pinned ? .bottom : .top, for: .sizeChanges)
        .onScrollGeometryChange(for: ScrollMetrics.self) { g in
            ScrollMetrics(content: g.contentSize.height, container: g.containerSize, offset: g.contentOffset.y,
                          bottomInset: g.contentInsets.bottom, topInset: g.contentInsets.top)
        } action: { old, new in scrolled(old, new, thread) }
        .onScrollPhaseChange { _, phase in
            let now = phase == .tracking || phase == .interacting
            if now != dragged { dragged = now }
        }
        .onChange(of: pinned) { follow() }
        .onChange(of: focus.refolded) { _, fold in if let fold { refold(fold.itemId, thread) } }
        .onChange(of: thread.revision) { _, _ in changed(thread) }
        .onChange(of: presence.isActive) { _, active in
            if active { returned(thread) }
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
            let total = max(toolbarHeight + fade, 1)
            CanvasFade(stops: [.init(color: AcornColor.canvas, location: 0),
                               .init(color: AcornColor.canvas, location: toolbarHeight * 0.75 / total),
                               .init(color: AcornColor.canvas.opacity(0), location: 1)])
                .frame(height: total)
                // The overlay starts under the toolbar; the fade starts at
                // the window's top edge.
                .offset(y: -toolbarHeight)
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
        .onDisappear {
            thread.saveCache()
            #if os(macOS)
            ReadingPlace.leave(room)
            #endif
        }
        .task(id: bot.threadId) { await open(thread) }
        // Find in the thread floats over its top; it changes nothing below.
        .overlay(alignment: .top) {
            if focus.findOpen {
                FindBar(focus: focus, botId: bot.id)
                    .padding(.horizontal, 16)
                    .padding(.top, 8)
                    .transition(.toastFromTop)
            }
        }
        .onChange(of: focus.jump) { _, jump in
            guard let jump else { return }
            Task { await scroll(to: jump, thread: thread) }
        }
        .onChange(of: app.jumpTarget) { _, _ in takeJumpTarget() }
        .onChange(of: app.findToken) { if canFind { withAnimation(Motion.enter) { focus.openFind() } } }
        .onChange(of: app.findNextToken) {
            guard canFind else { return }
            if !focus.findOpen { withAnimation(Motion.enter) { focus.openFind() } } else { focus.next() }
        }
        .onChange(of: app.findPreviousToken) {
            guard canFind else { return }
            if !focus.findOpen { withAnimation(Motion.enter) { focus.openFind() } } else { focus.previous() }
        }
        .onChange(of: app.questionToken) { if canFind { Task { await goToQuestion(app.questionStep, thread) } } }
        .onChange(of: app.replyToken) { if canFind { replyToLast(thread) } }
        .onChange(of: bot.id) {
            focus.replyTo = nil
            focus.quotes = []
            withAnimation(Motion.exit) { focus.closeFind() }
            focus.findQuery = ""
        }
        .modifier(ThreadLinking(focus: focus, bot: bot))
        .modifier(ThreadDrop(focus: focus, name: bot.name))
        .sheet(item: $focus.openFile) { TextFileView(file: $0, target: bot.id) }
        .environment(focus)
        .environment(work)
        .onChange(of: workNow(thread), initial: true) { work.set($1) }
        .environment(\.threadGroup, group)
        .environment(\.threadTask, task?.forRows)
        .environment(\.threadSide, side?.forRows)
        .environment(\.threadLastUserSeq, thread.items.last { $0.kind == .userMessage && $0.status != .queued }?.seq ?? 0)
        .environment(\.threadTakesCommands, takesCommands)
    }

    /// The offset, the content or the window changed.
    private func scrolled(_ old: ScrollMetrics, _ new: ScrollMetrics, _ thread: ThreadStore) {
        let d = new.fromBottom
        let jump = d > 400
        if jump != showsJump { showsJump = jump }
        if abs(viewport - new.container.height) > 0.5 { viewport = new.container.height }
        if abs(toolbarHeight - new.topInset) > 0.5 { toolbarHeight = new.topInset }
        // Rows built above the screen change the height, not the distance
        // to the end: no reflow, and the reader goes on scrolling.
        let resized = new.resized(from: old) && !(Date.now.timeIntervalSince(room.builtAbove) < 0.2 && abs(d - old.fromBottom) < 80)
        if resized { lastResize = .now }
        if abs(new.container.width - old.container.width) > 0.5 { lastReflow = .now }
        // At the end of a panel's animation SwiftUI puts its own old offset
        // back, from before the last messages: they were hidden under the
        // message field. (`RowRoom.reflow` is the same for a reader above.)
        let putBack = !resized && !dragged && Date.now.timeIntervalSince(lastReflow) < 0.6 && scrolledAt < lastReflow
        if dragged { room.release() }
        if room.isAiming {
            // A jump: where it ends says whether the thread follows.
        } else if dragged {
            // It holds the text from the first point on.
            if pinned, !resized, d > old.fromBottom + 0.5 { pinned = false; follow() }
        } else if d < 40 {
            if !pinned { pinned = true; follow() }
        } else if !resized, d > old.fromBottom + 0.5, d >= 80, Date.now.timeIntervalSince(lastResize) > 0.3, !opening {
            // The end went out of sight while nothing changed size: the reader
            // scrolled away from the end. (A reflow only ever moves a
            // pinned thread towards its end. A scroll phase would say the
            // same, but a mouse wheel reports none.)
            if pinned { pinned = false; follow() }
        }
        // The window, the inspector or the composer changed size: the
        // text reflowed, so go to the end again.
        if (resized || opening || putBack) && pinned && !room.isAiming && d > 1 { stayAtEnd() }
        if d < 40, settled { markEndSeen(thread) }
        let near = new.offset < 700
        if near != nearTop { nearTop = near }
        room.width = new.container.width
        room.screen = (room.top(offset: scroller.offset ?? new.offset, inset: new.topInset), new.container.height)
        if !new.resized(from: old) { room.reported() }
        room.build()
        landed(thread)
        if near, settled, !room.travels { extend(thread) }
    }

    /// Search and replies are for chats.
    private var canFind: Bool { task == nil && takesCommands }

    /// A search hit from the palette or the bot list for this bot.
    private func takeJumpTarget() {
        guard let target = app.jumpTarget, target.botId == bot.id, store.thread(for: bot).loaded else { return }
        app.jumpTarget = nil
        if let q = target.query, !SearchQuery(q).isEmpty {
            focus.findQuery = q
            withAnimation(Motion.enter) { focus.openFind() }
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
        if focus.findOpen, let hit = focus.currentHit, let item = thread.item(hit.itemId), item.isMessage {
            focus.reply(to: item)
            return
        }
        let messages = thread.items.filter(\.isMessage)
        if let item = messages.last(where: { $0.author.type != .user }) ?? messages.last {
            focus.reply(to: item)
        }
    }

    #if os(macOS)
    /// After a new text size: the row that was at the top is there again.
    private func restore(_ kept: ReadingPlace.Place, thread: ThreadStore) async {
        let all = rows(of: thread)
        if let index = all.firstIndex(where: { $0.id == kept.row }) { await land(on: index, in: all, .part(kept.into), glides: false) }
        if !Task.isCancelled { ReadingPlace.arrived(kept) }
    }
    #endif

    /// Loads older pages until the message is there, draws enough rows,
    /// scrolls it to the middle and lets it glow for a moment.
    private func scroll(to jump: ThreadFocus.Jump, thread: ThreadStore) async {
        var itemId = jump.itemId
        if thread.item(itemId) == nil {
            // A notification for an item that is not loaded and whose place
            // is unknown: stay at the end of the thread.
            guard jump.seq > 0 else { return }
            guard let found = await thread.loadUntil(seq: jump.seq) else {
                app.notice = .init(text: "That message is no longer in the thread", symbol: "questionmark.circle")
                return
            }
            itemId = found
        }
        await pageIsIn()
        // A folded message is opened: the words looked for may be in its hidden part.
        if !focus.unfolded.contains(itemId) { focus.unfolded.insert(itemId) }
        let all = rows(of: thread)
        guard let index = all.firstIndex(where: { $0.contains(itemId: itemId) }) else { return }
        let focus = focus
        await land(on: index, in: all, .middle(under: focus.findOpen ? findBar : 0, point: { focus.hitPlace.y }))
        focus.flashItemId = itemId
        try? await Task.sleep(for: .seconds(1.6))
        if focus.flashItemId == itemId { withAnimation(.easeOut(duration: 0.9)) { focus.flashItemId = nil } }
    }

    /// Something in the thread changed (many times a second while a bot writes).
    private func changed(_ thread: ThreadStore) {
        if let last = thread.items.last, last.author.type == .user, !pinned { room.release(); pinned = true; stayAtEnd() }
        if pinned, settled, presence.isActive, thread.unseenItems.first.map({ $0.createdAt < presence.since && $0.seq > jumpedTo }) == true {
            // It came while the app was in the back and is loaded now.
            thread.returned()
            showUnseen(thread)
        } else if pinned {
            position.scrollTo(edge: .bottom)
            // The end is on screen, so what arrives there has been seen. (Not
            // while the chat opens: it may go to "New messages" next.)
            if !presence.isActive { thread.noteUnseen() } else if settled { markEndSeen(thread) }
        } else {
            thread.noteUnseen()
        }
    }

    /// The app came to the front with this thread open.
    private func returned(_ thread: ThreadStore) {
        guard settled else { return }
        if pinned {
            if thread.unseenCount > 0 {
                thread.returned()
                showUnseen(thread)
            } else {
                markEndSeen(thread)
            }
        }
    }

    /// Shows the thread at the first message not seen yet, else at its end.
    private func open(_ thread: ThreadStore) async {
        thread.opened()
        focus.thread = thread
        focus.foldsBefore = 0
        settled = false
        pinned = true
        jumpedTo = 0
        room.span = nil
        room.release()
        follow()
        let room = room, focus = focus
        room.onBuilt = { landed(thread) }
        openedAt = .now
        scroller.onReader = { scrolledAt = .now; if !room.travels { room.release() } }
        focus.hitPlace.onChange = { room.place() }
        // What the last visit saved is on screen already: go to its
        // place at once, not when the server has answered.
        if !thread.items.isEmpty, thread.newAfter != nil { showUnseen(thread) }
        await thread.loadInitial()
        if thread.newAfter != nil {
            await thread.loadUnseen()
            showUnseen(thread)
            // A second time: the lazy rows now have their real heights.
            try? await Task.sleep(for: .milliseconds(60))
            if !pinned { showUnseen(thread) }
        } else {
            pinned = true
            stayAtEnd()
        }
        // The last answer stays whole, and all that come after it.
        focus.foldsBefore = thread.items.last { $0.kind == .assistantMessage }?.seq ?? 0
        try? await Task.sleep(for: .milliseconds(120))
        settled = true
        if pinned { markEndSeen(thread) }
        // A first page that is short on screen (many tool calls fold into
        // one row) leaves the top in view: get the page before it.
        if nearTop { extend(thread) }
        takeJumpTarget()
        #if os(macOS)
        if let kept = ReadingPlace.take(chat: bot.id) { await restore(kept, thread: thread) }
        ReadingPlace.watch(room, chat: bot.id)
        #endif
    }

    private func rows(of thread: ThreadStore) -> [ThreadRow] {
        ThreadLayout.rows(for: thread.items, display: shownDisplay, newAfter: thread.newAfter)
    }

    /// The end is on screen in front of the reader.
    private func markEndSeen(_ thread: ThreadStore) {
        if presence.isActive { thread.markRead() }
    }

    /// Puts "New messages" near the top of the visible part, with a little
    /// of what was read before above it. New messages that fit on screen
    /// leave the thread at its end.
    private func showUnseen(_ thread: ThreadStore) {
        let all = rows(of: thread)
        guard let index = all.firstIndex(of: .newMessages) else {
            pinned = true
            stayAtEnd()
            return
        }
        room.use(all, thread: bot.threadId)
        room.span = room.span(max(0, index - 4)..<min(all.count, index + 10))
        pinned = false
        follow()
        jumpedTo = all[(index + 1)...].first?.lastSeq ?? 0
        room.go(to: ThreadRow.newMessagesId, .start(0.1))
    }

    /// The jump button: to the next message not seen yet, else to the end.
    private func jump(_ thread: ThreadStore) async {
        await pageIsIn()
        let all = rows(of: thread)
        if let next = thread.unseenItems.first(where: { $0.seq > jumpedTo }), next.id != thread.unseenItems.last?.id,
           let index = all.firstIndex(where: { $0.contains(itemId: next.id) }) {
            jumpedTo = next.seq
            await land(on: index, in: all, .start(0.06))
            return
        }
        await toEnd(thread)
    }

    /// An older page that comes in while a jump is under way would move its
    /// goal: the jump waits for it.
    private func pageIsIn() async {
        for _ in 0..<100 where extending { try? await Task.sleep(for: .milliseconds(20)) }
    }

    /// Scrolls to a row. One that is far away is built first, the thread goes
    /// close to it at once, and only the last bit is a movement: rows between
    /// here and there are not built and would be empty on the way.
    private func land(on index: Int, in all: [ThreadRow], _ spot: RowRoom.Spot, glides: Bool = true) async {
        let thread = store.thread(for: bot), id = all[index].id
        trip += 1
        let mine = trip
        pinned = false
        follow()
        room.travels = false
        room.use(all, thread: bot.threadId)
        let built = room.range()
        if !built.contains(index) {
            room.span = room.span(max(0, index - 5)..<min(all.count, index + 6))
            room.go(to: id, spot, short: glides && !Motion.reduced ? (index < built.lowerBound ? 0.5 : -0.5) : 0)
        }
        await room.rest()
        guard !Task.isCancelled, mine == trip else { return }
        if glides, !Motion.reduced, let goal = room.offset(of: id, spot) {
            // Nothing is built on the way: that would move the goal.
            room.travels = true
            scroller.glide(to: goal)
            try? await Task.sleep(for: .seconds(ScrollHandle.glideTime + 0.05))
            guard mine == trip else { return }
            room.travels = false
        }
        guard !dragged else { return }
        room.go(to: id, spot)
        room.build()
        landed(thread)
        if nearTop, settled { extend(thread) }
    }

    /// The first second, without a scroll by the reader: heights come in and
    /// the thread may be anywhere, but it was not moved there.
    private var opening: Bool { !dragged && scrolledAt < openedAt && Date.now.timeIntervalSince(openedAt) < 1 }

    /// What the find bar covers.
    private var findBar: CGFloat { textScaled(50) }

    /// A jump that ended at the end of the thread: it follows from here on.
    private func landed(_ thread: ThreadStore) {
        guard settled, !room.travels, room.isAtEnd else { return }
        room.release()
        pinned = true
        follow()
        markEndSeen(thread)
    }

    /// "Show less": the start of the message comes back when it was above the screen.
    private func refold(_ itemId: String, _ thread: ThreadStore) {
        let all = rows(of: thread)
        guard let row = all.first(where: { $0.contains(itemId: itemId) }), room.startsAbove(row.id) else { return }
        pinned = false
        follow()
        room.go(to: row.id, .start(0.06), for: 1)
    }

    private func toEnd(_ thread: ThreadStore) async {
        let all = rows(of: thread)
        room.use(all, thread: bot.threadId)
        if room.range().upperBound < all.count {
            pinned = false
            follow()
            room.span = room.span(max(0, all.count - 9)..<all.count)
            room.go(to: all[all.count - 1].id, .start(0), short: -1.4)
        }
        trip += 1
        let mine = trip
        await room.rest()
        guard !Task.isCancelled, mine == trip else { return }
        room.release()
        if !Motion.reduced {
            room.travels = true
            scroller.glide(to: scroller.range.upperBound)
            try? await Task.sleep(for: .seconds(ScrollHandle.glideTime + 0.05))
            guard mine == trip else { return }
            room.travels = false
        }
        guard !dragged else { return }
        pinned = true
        follow()
        stayAtEnd()
        room.build()
    }

    /// Goes to the end at once. SwiftUI alone does nothing when it was told
    /// "the end" before and does not know that the thread was moved since.
    private func stayAtEnd() {
        position.scrollTo(edge: .bottom)
        if let offset = scroller.offset, scroller.range.upperBound - offset > 1 { scroller.move(by: scroller.range.upperBound - offset) }
    }

    /// To the user's previous or next question; older pages load until one is found.
    private func goToQuestion(_ by: Int, _ thread: ThreadStore) async {
        await pageIsIn()
        var all = rows(of: thread)
        var target = place.next(by, in: all)
        if by < 0 {
            while target == nil, thread.hasMoreBefore {
                let count = thread.items.count
                extending = true
                await thread.loadOlder()
                extending = false
                guard thread.items.count > count else { break }
                all = rows(of: thread)
                target = place.next(by, in: all)
            }
        }
        guard let target else {
            if by > 0 {
                await toEnd(thread)
            } else {
                app.notice = .init(text: "No earlier question", symbol: "text.bubble")
            }
            return
        }
        place.question = all[target].id
        await land(on: target, in: all, .start(0.06))
    }

    /// Approvals whose items are not loaded, and the message field.
    private func bottomBar(_ thread: ThreadStore) -> some View {
        VStack(spacing: 8) {
            ApprovalList(approvals: orphanApprovals(thread)).threadWidth()
            if task == nil, side == nil { TaskStrip(chatId: bot.id) }
            ReadingSlot()
            // The menu may cover at most about half of the thread.
            if let task, task.kind == .command {
                TaskCommandBar(task: task)
            } else {
                Composer(bot: bot, thread: thread, menuMaxHeight: max(140, min(320, viewport * 0.55)))
                    .environment(focus)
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

    /// At the end the scroll view holds its place itself; above, `room` does.
    private func follow() {
        let scroller = scroller
        room.shift = pinned ? nil : { scroller.move(by: $0) }
        if room.port == nil {
            room.port = .init(offset: { scroller.offset ?? 0 }, range: { scroller.range }, move: { scroller.move(by: $0) })
        }
    }

    /// Gets an older page.
    private func extend(_ thread: ThreadStore) {
        guard !extending, thread.loaded, thread.hasMoreBefore else { return }
        extending = true
        Task {
            await thread.loadOlder()
            try? await Task.sleep(for: .milliseconds(200))
            extending = false
            if nearTop { extend(thread) }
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
        } else if let side {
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
        let new = pinned ? 0 : thread.unseenCount
        let shows = showsJump || new > 0
        return JumpButton(shows: shows, new: new) { Task { await jump(thread) } } onQuestion: { by in
            Task { await goToQuestion(by, thread) }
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
                .animation(Motion.gentle(Motion.quick), value: shows)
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

/// Shown at the very top of a thread.
struct ThreadIntro: View {
    var bot: Bot
    /// Nobody has written yet: offer a first message.
    var starters = false
    @Environment(AcornStore.self) private var store

    var body: some View {
        VStack(spacing: 10) {
            BlobView(avatar: bot.avatar, mood: BlobMood(bot.status)).frame(width: 72, height: 72)
            Text(bot.name).font(.acornDisplay(24))
            if !bot.role.isEmpty {
                Text(bot.role).font(.acornBody).foregroundStyle(AcornColor.inkSecondary).multilineTextAlignment(.center)
            }
            Text("@\(bot.handle) · since \(bot.createdAt.formatted(date: .abbreviated, time: .omitted))")
                .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
            if starters { StarterPrompts(bot: bot) }
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 24)
    }
}

/// The top of a group's thread: the members, the group's name, who leads.
struct GroupIntro: View {
    var group: BotGroup
    @Environment(AcornStore.self) private var store

    var body: some View {
        let members = store.members(of: group)
        VStack(spacing: 10) {
            GroupAvatar(group: group, size: 80)
            Text(group.name).font(.acornDisplay(24)).multilineTextAlignment(.center)
            Text(members.map(\.name).formatted(.list(type: .and)))
                .font(.acornBody).foregroundStyle(AcornColor.inkSecondary).multilineTextAlignment(.center)
            Text(intro(lead: members.first))
                .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).multilineTextAlignment(.center)
                .frame(maxWidth: 420)
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 24)
    }

    private func intro(lead: Bot?) -> String {
        let since = "Since \(group.createdAt.formatted(date: .abbreviated, time: .omitted))."
        guard let lead else { return since }
        return "\(lead.name) answers first and asks others when they can help. Type @ to ask someone directly. " + since
    }
}

struct ThreadSkeleton: View {
    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            HStack { Spacer(minLength: 0); line(0.55, max: 220, height: 36, radius: Radius.panel) }
            bot([0.75, 0.62, 0.5], max: [380, 320, 260])
            HStack { Spacer(minLength: 0); line(0.4, max: 160, height: 36, radius: Radius.panel) }
            bot([0.6, 0.4], max: [300, 200])
        }
        .padding(.vertical, 20)
        .accessibilityLabel("Loading")
    }

    private func bot(_ fractions: [CGFloat], max: [CGFloat]) -> some View {
        HStack(alignment: .top, spacing: 10) {
            SkeletonBlock(width: ThreadMetrics.avatar, height: ThreadMetrics.avatar, radius: ThreadMetrics.avatar / 2)
            VStack(alignment: .leading, spacing: 8) {
                ForEach(fractions.indices, id: \.self) { i in line(fractions[i], max: max[i]) }
            }
        }
    }

    /// A share of the thread's width, at most `max` points. Fixed widths
    /// (up to 380) made the thread wider than an iPhone, and the message
    /// field was cut off at both sides with it.
    private func line(_ fraction: CGFloat, max: CGFloat, height: CGFloat = 11, radius: CGFloat = 5) -> some View {
        SkeletonBlock(width: nil, height: height, radius: radius)
            .containerRelativeFrame(.horizontal, alignment: .leading) { width, _ in min(max, width * fraction) }
    }
}

/// The bot name + status shown in the toolbar.
public struct BotTitle: View {
    public var bot: Bot
    public init(bot: Bot) { self.bot = bot }

    public var body: some View {
        HStack(spacing: 8) {
            BlobView(avatar: bot.avatar, mood: BlobMood(bot.status)).frame(width: 24, height: 24)
            VStack(alignment: .leading, spacing: 0) {
                Text(bot.name).font(.acornHeadline).foregroundStyle(AcornColor.ink).lineLimit(1)
                HStack(spacing: 4) {
                    StatusDot(state: bot.status.state, size: 6)
                    Text(statusText).font(.acornMicro).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
                }
            }
            #if os(macOS)
            .frame(minWidth: 132, maxWidth: 220, alignment: .leading)
            #endif
        }
        .accessibilityElement(children: .combine)
    }

    var statusText: String {
        var s = bot.status.detail ?? bot.status.state.label
        if bot.status.queueLength > 0 { s += " · \(bot.status.queueLength) queued" }
        return s
    }
}
