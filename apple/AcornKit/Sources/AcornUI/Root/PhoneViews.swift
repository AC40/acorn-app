#if os(iOS)
import SwiftUI

// MARK: - iPhone

/// Tabs: Bots · Inbox · Library · Settings. Four, as in Telegram; the
/// Library holds what the Mac sidebar groups under the same name.
struct PhoneTabs: View {
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store

    var body: some View {
        @Bindable var app = app
        TabView(selection: $app.phoneTab) {
            Tab("Bots", systemImage: "bubble.left.and.bubble.right.fill", value: AppModel.PhoneTab.bots) {
                NavigationStack(path: $app.phonePath) {
                    PhoneBotList()
                        .navigationDestination(for: String.self) { id in
                            if let bot = store.bot(id) { PhoneThread(bot: bot) } else if let group = store.group(id) { PhoneGroupThread(group: group) } else { PhoneTask(taskId: id) }
                        }
                }
            }
            Tab("Inbox", systemImage: "tray.fill", value: AppModel.PhoneTab.inbox) {
                NavigationStack { MainChrome(underTitle: true) { InboxView() } }
            }
            .badge(store.inboxCount)
            Tab("Library", systemImage: "square.stack.fill", value: AppModel.PhoneTab.library) {
                NavigationStack(path: $app.phoneLibraryPath) { PhoneLibrary() }
            }
            Tab("Settings", systemImage: "gearshape.fill", value: AppModel.PhoneTab.settings) {
                NavigationStack(path: $app.phoneSettingsPath) { SettingsList() }
            }
        }
        .tabBarMinimizeBehavior(.onScrollDown)
    }
}

/// The iPhone's tabs, or on an iPad with room a sidebar, the chat and its
/// details. The sheets are here, over both: one that is open stays open
/// while the window changes its size.
public struct PhoneMainView: View {
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store

    public init() {}

    public var body: some View {
        @Bindable var app = app
        Group {
            if app.isWide { PadMainView() } else { PhoneTabs() }
        }
        .recordingStrip()
        .modifier(PadAdaptive())
        .chatSheets()
        // Over the tab bar, and over the message field in a thread.
        .undoToasts(isRoot: true, bottom: 72)
        .overlay(alignment: .bottom) { NoticeToast().animation(Motion.exit, value: app.notice) }
        .sheet(item: $app.botSettings) { req in BotSettingsView(botId: req.botId, section: req.section).id(req.botId).environment(store).environment(app) }
        .sheet(isPresented: $app.showsNewBot) { NewBotSheet().environment(store).environment(app) }
        .sheet(isPresented: $app.showsNewGroup) { GroupEditor().environment(store).environment(app) }
        .sheet(item: $app.editGroup) { req in GroupEditor(groupId: req.groupId).environment(store).environment(app) }
        .routineSheets(app, store: store)
        .meetingSheets(app, store: store)
        .fullScreenCover(item: Binding(get: { app.phoneMeeting.map(MeetingRoute.init) }, set: { app.phoneMeeting = $0?.id })) { r in
            NavigationStack { MeetingView(meetingId: r.id, standalone: true).id(r.id) }
                .recordingStrip()
                .environment(store).environment(app)
        }
        .modifier(SideSheet())
        // A page opened from a card or a link: full screen, with Share.
        .fullScreenCover(item: Binding(get: { app.phonePage.map(PageRoute.init) }, set: { app.phonePage = $0?.id })) { r in
            NavigationStack { PageView(pageId: r.id, standalone: true).id(r.id) }
                .environment(store).environment(app)
        }
        // "Show in Files" on a file a bot sent.
        .sheet(item: $app.filesTarget) { t in
            NavigationStack {
                FilesView(root: t.root, path: t.path)
                    .toolbar { ToolbarItem(placement: .cancellationAction) { Button("Done") { app.filesTarget = nil } } }
            }
            .environment(store).environment(app)
        }
    }
}

// MARK: - Bots

/// The chat list: one row per bot, as in Messages and Telegram.
struct PhoneBotList: View {
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @State private var query = ""
    /// Messages that match the search, from the server.
    @State private var hits: [SearchHit] = []
    @State private var searching = false
    /// Drag handles on the pins. A long press on a row opens its menu.
    @State private var ordering = EditMode.inactive

    var body: some View {
        // Beside an open page the page has the banner and the errors.
        PadOptional(plain: app.isWide) {
            List {
                if app.isWide, query.isEmpty { PadInboxRow() }
                if store.bots.isEmpty {
                    if store.hasLoaded {
                        EmptyStateView(avatar: Avatar(colors: AcornColor.blobPalettes[2], seed: 9, shape: "rabbit"), title: "No bots yet", message: "Make one to get started.") {
                            Button("New Bot") { app.showsNewBot = true }.buttonStyle(.acornPrimary(small: true))
                        }
                        .listRowBackground(Color.clear)
                        .listRowSeparator(.hidden)
                    } else {
                        SkeletonRows(count: 4).listRowBackground(Color.clear).listRowSeparator(.hidden)
                    }
                }
                if query.isEmpty {
                    let parts = app.chatLayout.parts
                    ForEach(parts) { part in
                        // One plain list has no title; the page has one.
                        if parts.count > 1, part.kind != .rest || !part.entries.isEmpty {
                            Section {
                                // A row, not a list header: that one sticks to the top
                                // and lies over the rows under it.
                                ChatPartHeader(part: part)
                                    .font(.acornCaption.weight(.semibold))
                                    .foregroundStyle(AcornColor.inkSecondary)
                                    .listRowInsets(EdgeInsets(top: 0, leading: 16, bottom: 6, trailing: 16))
                                    .listRowBackground(Color.clear)
                                    .listRowSeparator(.hidden)
                                rows(part)
                            }
                            .listSectionSeparator(.hidden)
                            .listSectionSpacing(0)
                        } else {
                            rows(part).listSectionSeparator(.hidden)
                        }
                    }
                } else {
                    // The search finds every bot, also hidden ones.
                    ForEach(filtered) { row($0) }.listSectionSeparator(.hidden)
                }
                if app.isWide, query.isEmpty { PadLibraryRows() }
                if !hits.isEmpty {
                    Section {
                        ForEach(hits) { hit in
                            Button { app.open(hit: hit, query: query) } label: { PhoneHitRow(hit: hit) }
                                .buttonStyle(.plain)
                                .listRowBackground(AcornColor.canvas)
                                .listRowInsets(EdgeInsets(top: 8, leading: 14, bottom: 8, trailing: 16))
                        }
                    } header: {
                        Text("Messages").font(.acornCaption.weight(.semibold)).foregroundStyle(AcornColor.inkSecondary)
                    }
                    .listSectionSeparator(.hidden)
                }
                if !query.isEmpty && filtered.isEmpty && hits.isEmpty && !searching && !store.bots.isEmpty {
                    ContentUnavailableView.search(text: query)
                        .listRowBackground(Color.clear)
                        .listRowSeparator(.hidden)
                }
            }
            .listStyle(.plain)
            .scrollContentBackground(.hidden)
            .background(AcornColor.canvas)
            .environment(\.editMode, $ordering)
            // The last pins can go on another device.
            .onChange(of: store.chatList.pins.count) { _, n in if n < 2 { ordering = .inactive } }
            .animation(Motion.gentle(Motion.standard), value: app.chatLayout.parts.map { [$0.title] + $0.visible.map(\.id) })
            .refreshable { await store.refreshAll() }
        }
        .navigationTitle("Bots")
        // The tab bar comes back while the list slides in. In a swipe back
        // that is when the finger lets go: until then the thread keeps its
        // message field, and keeps it when the swipe is given up.
        .background { ReturnWatch { if !app.isWide { withAnimation(.easeOut(duration: 0.25)) { app.botListOnScreen = true } } } }
        .onDisappear { if app.isWide || !app.phonePath.isEmpty { app.botListOnScreen = false } }
        .searchable(text: $query, prompt: "Search bots and messages")
        .task(id: query) {
            let text = query
            guard !SearchQuery(text).isEmpty else {
                hits = []
                return
            }
            try? await Task.sleep(for: .milliseconds(250))
            guard !Task.isCancelled else { return }
            searching = true
            defer { searching = false }
            if let page = try? await store.api.search(text, limit: 30), text == query { hits = page.hits }
        }
        .toolbar {
            ToolbarItem(placement: .topBarLeading) {
                @Bindable var app = app
                if ordering == .active {
                    Button("Done") { withAnimation(Motion.gentle(Motion.standard)) { ordering = .inactive } }
                        .accessibilityIdentifier("bots.ordered")
                } else {
                Menu {
                    Toggle("Unread Only", systemImage: "envelope.badge", isOn: $app.chatPrefs.unreadOnly)
                    if store.supportsChatList {
                        Divider()
                        Button("New Section…", systemImage: "folder.badge.plus") { app.namingSection = .new(chatId: nil) }
                        if store.chatList.pins.count > 1 {
                            Button("Reorder Pins", systemImage: "arrow.up.arrow.down") { withAnimation(Motion.gentle(Motion.standard)) { ordering = .active } }
                        }
                    }
                } label: {
                    Image(systemName: app.chatPrefs.unreadOnly ? "line.3.horizontal.decrease.circle.fill" : "line.3.horizontal.decrease")
                }
                .tint(app.chatPrefs.unreadOnly ? AcornColor.accent : nil)
                .accessibilityLabel(app.chatPrefs.unreadOnly ? "List options, unread only is on" : "List options")
                .accessibilityIdentifier("bots.options")
                }
            }
            ToolbarItem(placement: .primaryAction) {
                Menu {
                    Button("New Bot…", systemImage: "plus") { app.showsNewBot = true }
                    Button("New Group…", systemImage: "person.2") { app.showsNewGroup = true }
                        .disabled(store.bots.count < BotGroup.minMembers)
                } label: { Image(systemName: "plus") }
                    .accessibilityLabel("New bot or group")
                    .accessibilityIdentifier("bots.new")
            }
        }
    }

    @ViewBuilder private func rows(_ part: ChatLayout.Part) -> some View {
        if part.kind == .pinned {
            ForEach(part.visible) { row($0) }
                .onMove { app.movePins(shown: part.entries.map(\.id), from: $0, to: $1) }
        } else {
            ForEach(part.visible) { row($0) }
        }
        if !store.bots.isEmpty {
            ChatPartNote(part: part)
                .listRowBackground(Color.clear).listRowSeparator(.hidden)
        }
    }

    private func row(_ entry: ChatEntry) -> some View {
        let pinned = store.chatList.isPinned(entry.id)
        let muted = store.isMuted(entry.id)
        // A button, not a navigation link: a chat list has no chevrons.
        let isOpen = app.isWide && app.selection == entry.sidebarItem
        return Button { app.open(chat: entry.id) } label: { ChatRow(entry: entry, showsUnread: !isOpen || store.keepsUnread(thread: entry.threadId)) }
            .buttonStyle(.plain)
            .modifier(PadRowBackground(isOpen: isOpen))
            .listRowInsets(EdgeInsets(top: 6, leading: 14, bottom: 6, trailing: 16))
            .accessibilityAddTraits(.isButton)
            // As in Messages and Telegram: read and pin on the left, quiet on the right.
            .swipeActions(edge: .leading) {
                if store.supportsChatList {
                    let unread = entry.unreadCount > 0
                    Button { if unread { app.markRead(entry) } else { app.markUnread(entry) } } label: {
                        Label(unread ? "Read" : "Unread", systemImage: unread ? "envelope.open.fill" : "envelope.badge.fill")
                    }
                    .tint(AcornColor.sky)
                    Button { app.setPinned(entry.id, !pinned) } label: { Label(pinned ? "Unpin" : "Pin", systemImage: pinned ? "pin.slash.fill" : "pin.fill") }
                        .tint(AcornColor.accent)
                }
            }
            .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                Button { app.setMuted(entry.id, !muted) } label: { Label(muted ? "Unmute" : "Mute", systemImage: muted ? "bell.fill" : "bell.slash.fill") }
                    .tint(AcornColor.inkTertiary)
            }
            .contextMenu { ChatMenuItems(chat: entry) }
    }

    /// Bots and groups, most recently active first; the search filters by name.
    var filtered: [ChatEntry] {
        let q = query.lowercased()
        guard !q.isEmpty else { return store.chats }
        return store.chats.filter { entry in
            switch entry {
            case .bot(let b): b.name.lowercased().contains(q) || b.role.lowercased().contains(q)
            case .group(let g): g.name.lowercased().contains(q) || store.members(of: g).contains { $0.name.lowercased().contains(q) }
            }
        }
    }
}

/// A message found by the search of the bot list.
struct PhoneHitRow: View {
    var hit: SearchHit
    @Environment(AcornStore.self) private var store

    var body: some View {
        let bot = store.bot(hit.botId)
        HStack(alignment: .top, spacing: 10) {
            if let bot { BlobView(avatar: bot.avatar, animated: false).frame(width: 36, height: 36) }
            VStack(alignment: .leading, spacing: 2) {
                HStack {
                    Text(SearchHitTitle.title(hit, store: store)).font(.acornHeadline).foregroundStyle(AcornColor.ink).lineLimit(1)
                    Spacer(minLength: 4)
                    Text(hit.createdAt, format: .relative(presentation: .named)).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
                }
                Text(SearchMarks.snippet(hit)).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).lineLimit(2)
            }
        }
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
    }
}

/// Tells when a page is going to be on screen: at once, but in a swipe back
/// only when the finger lets go and the page really comes. `onAppear` is
/// called from the first point of the swipe on, also when it is given up.
private struct ReturnWatch: UIViewControllerRepresentable {
    var onReturn: () -> Void

    func makeUIViewController(context: Context) -> Controller { Controller() }
    func updateUIViewController(_ controller: Controller, context: Context) { controller.onReturn = onReturn }

    final class Controller: UIViewController {
        var onReturn: () -> Void = {}

        override func viewWillAppear(_ animated: Bool) {
            super.viewWillAppear(animated)
            guard let move = transitionCoordinator, move.initiallyInteractive else { return onReturn() }
            move.notifyWhenInteractionChanges { [weak self] now in
                if !now.isCancelled { self?.onReturn() }
            }
        }

        override func viewDidAppear(_ animated: Bool) {
            super.viewDidAppear(animated)
            onReturn()
        }
    }
}

// MARK: - Thread

/// A bot's thread. The header floats over it as in Telegram: the round back
/// button, a glass capsule with the name and what the bot is doing, and the
/// bot's avatar. The capsule and the avatar both open the bot's page.
struct PhoneThread: View {
    var bot: Bot
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @State private var showsInfo = false

    var body: some View {
        let bot = store.bot(bot.id) ?? bot
        MainChrome {
            ThreadView(bot: bot)
        }
        // The name is what the back button of the bot's page says.
        .navigationTitle(bot.name)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .principal) {
                Button { app.showInfo($showsInfo) } label: { PhoneThreadTitle(bot: bot) }
                    .buttonStyle(.plain)
                    .accessibilityHint("Shows the bot's page")
                    .accessibilityIdentifier("thread.title")
            }
            ToolbarItem(placement: .topBarTrailing) {
                Button { app.findToken += 1 } label: {
                    Image(systemName: "magnifyingglass").font(.system(size: 15, weight: .semibold))
                        .foregroundStyle(AcornColor.ink)
                        .frame(width: 44, height: 44)
                        .contentShape(Circle())
                        .acornFloating(in: Circle(), interactive: true)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Find in thread")
                .accessibilityIdentifier("thread.find")
            }
            .sharedBackgroundVisibility(.hidden)
        }
        // Hidden while the thread covers the list. Tied to the list, not to
        // this page: as a fixed `.hidden` the bar came back only after a
        // swipe back had ended, with a jump. Now it comes back, animated,
        // while the list slides in (see `ReturnWatch`).
        .toolbar(app.botListOnScreen ? .visible : .hidden, for: .tabBar)
        .onAppear { app.botListOnScreen = false }
        .onChange(of: app.infoToken) { showsInfo.toggle() }
        .navigationDestination(isPresented: $showsInfo) {
            PhoneBotPage(botId: bot.id)
        }
    }
}

/// A group's thread. The same header as a bot's: the capsule shows the
/// group's name and who answers now; the stack of faces opens the group's
/// page, where each member opens its own chat.
struct PhoneGroupThread: View {
    var group: BotGroup
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @State private var showsInfo = false

    var body: some View {
        let group = store.group(group.id) ?? group
        MainChrome {
            ThreadView(group: group, standIn: store.standIn(for: group))
        }
        .navigationTitle(group.name)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItem(placement: .principal) {
                Button { app.showInfo($showsInfo) } label: { PhoneGroupTitle(group: group) }
                    .buttonStyle(.plain)
                    .accessibilityHint("Shows the group's members")
                    .accessibilityIdentifier("thread.title")
            }
            ToolbarItem(placement: .topBarTrailing) {
                Button { app.findToken += 1 } label: {
                    Image(systemName: "magnifyingglass").font(.system(size: 15, weight: .semibold))
                        .foregroundStyle(AcornColor.ink)
                        .frame(width: 44, height: 44)
                        .contentShape(Circle())
                        .acornFloating(in: Circle(), interactive: true)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("Find in thread")
                .accessibilityIdentifier("thread.find")
            }
            .sharedBackgroundVisibility(.hidden)
            ToolbarItem(placement: .topBarTrailing) {
                Button { app.showInfo($showsInfo) } label: {
                    GroupAvatar(group: group, size: 36)
                        .frame(width: 44, height: 44)
                        .contentShape(Circle())
                        .acornFloating(in: Circle(), interactive: true)
                }
                .buttonStyle(.plain)
                .accessibilityLabel("\(group.name), members")
                .accessibilityIdentifier("thread.avatar")
            }
            .sharedBackgroundVisibility(.hidden)
        }
        // As in a bot's thread: the tab bar follows the list (animated).
        .toolbar(app.botListOnScreen ? .visible : .hidden, for: .tabBar)
        .onAppear { app.botListOnScreen = false }
        .onChange(of: app.infoToken) { showsInfo.toggle() }
        .navigationDestination(isPresented: $showsInfo) {
            PhoneGroupPage(groupId: group.id)
        }
    }
}

/// The capsule of a group's thread header: the name, and who answers now
/// or the members.
struct PhoneGroupTitle: View {
    var group: BotGroup
    @Environment(AcornStore.self) private var store

    var body: some View {
        let status = GroupStatusText.text(group, store: store)
        VStack(spacing: 0) {
            Text(group.name)
                .font(.system(.subheadline, weight: .semibold))
                .foregroundStyle(AcornColor.ink)
                .lineLimit(1)
            HStack(spacing: 4) {
                if group.status.state != .idle { StatusDot(state: group.status.state, size: 6) }
                Text(status ?? store.members(of: group).map(\.name).formatted(.list(type: .and)))
                    .font(.caption2)
                    .foregroundStyle(group.status.state.isBusy ? AcornColor.accent : AcornColor.inkSecondary)
                    .lineLimit(1)
                    .contentTransition(.opacity)
            }
        }
        .padding(.horizontal, 18)
        .frame(minWidth: 120, maxWidth: 230, minHeight: 44)
        .contentShape(Capsule())
        .acornFloating(in: Capsule(), interactive: true)
        .animation(Motion.quick, value: status)
        .accessibilityElement(children: .combine)
    }
}

/// The group's page, pushed from its thread: the members (each opens its
/// own chat), how the group answers, and Edit.
struct PhoneGroupPage: View {
    var groupId: String
    @Environment(AcornStore.self) private var store

    var body: some View {
        if let group = store.group(groupId) {
            MainChrome { GroupInspector(group: group) }
                .navigationTitle("")
                .navigationBarTitleDisplayMode(.inline)
        } else {
            EmptyStateView(symbol: "questionmark", title: "Group not found", message: "It may have been deleted.")
        }
    }
}

/// The capsule in the middle of the thread header: the bot's avatar, its
/// name, and under the name what the bot is doing ("Idle", "Thinking…",
/// "Working · 2 queued"). One element, not a capsule and a separate avatar
/// button.
struct PhoneThreadTitle: View {
    var bot: Bot

    var body: some View {
        HStack(spacing: 8) {
            // 32 pt in the 44 pt capsule: 6 pt all round, so the avatar sits
            // in the capsule's round end.
            BlobView(avatar: bot.avatar, mood: BlobMood(bot.status))
                .frame(width: 32, height: 32)
            VStack(alignment: .leading, spacing: 0) {
                Text(bot.name)
                    .font(.system(.subheadline, weight: .semibold))
                    .foregroundStyle(AcornColor.ink)
                    .lineLimit(1)
                HStack(spacing: 4) {
                    if bot.status.state != .idle { StatusDot(state: bot.status.state, size: 6) }
                    Text(statusText)
                        .font(.caption2)
                        .foregroundStyle(bot.status.state.isBusy ? AcornColor.accent : AcornColor.inkSecondary)
                        .lineLimit(1)
                        .contentTransition(.opacity)
                }
            }
        }
        .padding(.leading, 6)
        .padding(.trailing, 16)
        .frame(maxWidth: 250, minHeight: 44)
        .contentShape(Capsule())
        .acornFloating(in: Capsule(), interactive: true)
        .animation(Motion.quick, value: statusText)
        .accessibilityElement(children: .combine)
    }

    private var statusText: String {
        var s: String
        switch bot.status.state {
        case .thinking: s = "Thinking…"
        case .working: s = bot.status.detail ?? "Working…"
        default: s = bot.status.detail ?? bot.status.state.label
        }
        if bot.status.queueLength > 0 { s += " · \(bot.status.queueLength) queued" }
        return s
    }
}

/// The bot's page, pushed from its thread (as a contact's page is in
/// Telegram): the card, the brain, memory, routines and files.
struct PhoneBotPage: View {
    var botId: String
    @Environment(AcornStore.self) private var store

    var body: some View {
        if let bot = store.bot(botId) {
            MainChrome { BotInspector(bot: bot) }
                .navigationTitle("")
                .navigationBarTitleDisplayMode(.inline)
        } else {
            EmptyStateView(symbol: "questionmark", title: "Bot not found", message: "It may have been deleted.")
        }
    }
}

// MARK: - Library

/// Routines, files, skills, usage, connections and secrets: what the Mac sidebar calls the Library.
struct PhoneLibrary: View {
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app

    enum Page: Hashable, CaseIterable { case routines, meetings, tasks, files, pages, skills, usage }

    var body: some View {
        List {
            if [Feature.routines, .meetings, .tasks].contains(where: store.has) {
                Section("What your bots do") {
                    row(.routines, nextRoutine)
                    row(.meetings, meetings)
                    row(.tasks, tasks)
                }
                .listRowBackground(AcornColor.surface)
            }
            Section("What they make and know") {
                row(.files, "Your folders and theirs")
                row(.pages, store.pages.first.map { "Newest: \($0.title)" } ?? "Small apps and documents that bots build")
                row(.skills, store.skills.isEmpty ? "Instructions any bot can follow" : store.skills.prefix(3).map(\.name).joined(separator: ", "))
            }
            .listRowBackground(AcornColor.surface)
            Section {
                row(.usage, "Tokens, cost and limits")
            }
            .listRowBackground(AcornColor.surface)
        }
        .scrollContentBackground(.hidden)
        .background(AcornColor.canvas)
        .navigationTitle("Library")
        .navigationDestination(for: TaskRoute.self) { PhoneTask(taskId: $0.id) }
        .navigationDestination(for: MeetingRoute.self) { r in
            MeetingView(meetingId: r.id).id(r.id)
                .onAppear { app.phoneLibraryPage = .meeting(r.id) }
        }
        .navigationDestination(for: Page.self) { page in
            LibraryPageView(page: page)
                .onAppear { app.phoneLibraryPage = page.sidebarItem }
        }
        .onAppear { app.phoneLibraryPage = nil }
        .refreshable { await store.refreshAll() }
        .task {
            await store.refreshRoutines()
            await store.refreshSkills()
            await store.refreshPages()
            await store.meetings.load()
        }
    }

    private var nextRoutine: String {
        let on = store.routines.filter(\.enabled)
        if let now = on.first(where: \.running) { return "\(now.name) is running" }
        if let next = on.filter({ $0.nextRunAt != nil }).min(by: { $0.nextRunAt! < $1.nextRunAt! }), let at = next.nextRunAt {
            return "Next: \(next.name), \(at.formatted(.relative(presentation: .named)))"
        }
        return on.isEmpty ? "Work that starts by itself" : "\(on.count) active"
    }

    private var meetings: String {
        if let now = store.meetings.now.first { return "Now: \(now.title)" }
        if let last = store.meetings.past.first { return "Last: \(last.title)" }
        return "Recordings, transcripts and notes"
    }

    private var tasks: String {
        let n = store.openTasks.count
        return n == 0 ? "Nothing is running" : n == 1 ? "1 is running" : "\(n) are running"
    }

    @ViewBuilder private func row(_ page: Page, _ detail: String) -> some View {
        if store.shows(page.sidebarItem) {
            NavigationLink(value: page) {
                HStack(spacing: 12) {
                    IconTile(symbol: page.symbol, tint: page.tint)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(page.title).font(.acornBody).foregroundStyle(AcornColor.ink)
                        Text(detail).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(2)
                    }
                }
                .padding(.vertical, 2)
            }
            .accessibilityIdentifier("library.\(page.title.lowercased())")
        }
    }
}

// MARK: - Appearance

/// Settings › Appearance on the phone: the system's settings rows instead
/// of the Mac page, whose three theme cards side by side need 700 points.
struct PhoneAppearanceSettings: View {
    @AppStorage("appearance") private var appearance: AppearanceMode = .system
    @AppStorage(AcornTheme.key) private var theme: AcornTheme = .acorn
    @AppStorage(ThreadDisplay.key) private var display = ThreadDisplay()
    @AppStorage(BusyDelivery.storageKey) private var busyEnter = BusyDelivery.queue.rawValue
    @AppStorage(SuggestedMessage.key) private var suggests = true
    @Environment(\.colorScheme) private var scheme
    /// The row a search hit asked for.
    var target: SettingsTarget?
    var token = 0
    @State private var glows: String?

    var body: some View {
        ScrollViewReader { proxy in
            list
                .task(id: token) {
                    guard let name = target?.row ?? target?.group else { return }
                    try? await Task.sleep(for: .milliseconds(250))
                    withAnimation(Motion.gentle(Motion.standard)) { proxy.scrollTo(name, anchor: .center); glows = name }
                    try? await Task.sleep(for: .seconds(1.8))
                    withAnimation(.easeOut(duration: 0.6)) { glows = nil }
                }
        }
    }

    private func row(_ name: String) -> Color { glows == name ? AcornColor.accentSoft : AcornColor.surface }

    private var list: some View {
        List {
            Section {
                HStack(alignment: .top, spacing: 10) {
                    ForEach(AcornTheme.allCases) { option in themeButton(option) }
                }
                .padding(.vertical, 6)
            } header: {
                Text("Theme")
            } footer: {
                Text(theme.note)
            }
            .listRowBackground(row("Theme"))
            .id("Theme")
            Section {
                Picker("Light or dark", selection: $appearance) {
                    ForEach(AppearanceMode.allCases) { Text($0.rawValue.capitalized).tag($0) }
                }
                .pickerStyle(.segmented)
                .accessibilityIdentifier("settings.appearance")
            } header: {
                Text("Light or dark")
            } footer: {
                Text("System follows your device.")
            }
            .listRowBackground(row("Light or dark"))
            .id("Light or dark")
            Section {
                Picker("Tool calls", selection: $display.toolCalls) {
                    ForEach(ThreadDisplay.ToolCalls.allCases) { Text($0.title).tag($0) }
                }
                .pickerStyle(.menu)
                .tint(AcornColor.inkSecondary)
                .accessibilityIdentifier("settings.thread.toolCalls")
                .listRowBackground(row("Tool calls"))
                .id("Tool calls")
                Toggle("Thinking", isOn: $display.showsThinking)
                    .listRowBackground(row("Thinking"))
                    .id("Thinking")
            } header: {
                Text("Thread")
            } footer: {
                Text(toolCallsNote)
            }
            Section {
                HStack { Text("Link previews"); Spacer(); LinkPreviewSwitch() }
            } footer: {
                Text(LinkPreviewSwitch.note)
            }
            .listRowBackground(row("Link previews"))
            .id("Link previews")
            Section {
                Picker("Send", selection: $busyEnter) {
                    ForEach(BusyDelivery.allCases) { Text($0.title).tag($0.rawValue) }
                }
                .pickerStyle(.segmented)
                .accessibilityIdentifier("settings.busyEnter")
            } header: {
                Text("While a bot works, Send…")
            } footer: {
                Text(BusyDelivery.note(BusyDelivery(rawValue: busyEnter) ?? .queue) + " Hold the send button for the others. Only on this \(AuthKind.device).")
            }
            .listRowBackground(row("While a bot works, Send…"))
            .id("While a bot works, Send…")
            Section {
                Toggle("Suggest the next message", isOn: $suggests).accessibilityIdentifier("settings.suggest")
            } footer: {
                Text("After an answer, in gray in the empty message field. “Use” takes it. It comes from a small, cheap model.")
            }
            .listRowBackground(row("Suggest the next message"))
            .id("Suggest the next message")
            Section {
                Toggle("Time", isOn: $display.summaryTime)
                Toggle("Tool count", isOn: $display.summaryTools)
                Toggle("Model", isOn: $display.summaryModel)
                Toggle("Tokens", isOn: $display.summaryTokens)
            } header: {
                Text("Line after each answer")
            } footer: {
                let sample = TurnSummaryView.parts(AppearanceSettings.sampleTurn, display: display) { _ in "Sonnet 5.5" }
                Text(sample.isEmpty ? "No line is shown." : sample.joined(separator: " · "))
                    .accessibilityIdentifier("settings.thread.summarySample")
            }
            .listRowBackground(row("Line after each answer"))
            .id("Line after each answer")
        }
        .tint(AcornColor.moss)
        .scrollContentBackground(.hidden)
        .background(AcornColor.canvas)
    }

    private func themeButton(_ option: AcornTheme) -> some View {
        let selected = theme == option
        return Button { theme = option } label: {
            VStack(spacing: 8) {
                // The sketch of one window, drawn at its own size and scaled to the column.
                GeometryReader { g in
                    ThemeSwatch(theme: option, mode: scheme == .dark ? .dark : .light)
                        .frame(width: 106, height: 76)
                        .scaleEffect(g.size.width / 106, anchor: .topLeading)
                }
                .aspectRatio(106 / 76, contentMode: .fit)
                .acornOutline(radius: Radius.m, stroke: selected ? AcornColor.accent : AcornColor.hairline, lineWidth: selected ? 2 : 1)
                Text(option.title).font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.ink)
                Image(systemName: selected ? "checkmark.circle.fill" : "circle")
                    .font(.system(size: 20))
                    .foregroundStyle(selected ? AcornColor.accent : AcornColor.inkTertiary)
            }
            .frame(maxWidth: .infinity)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(option.title)
        .accessibilityAddTraits(selected ? [.isButton, .isSelected] : .isButton)
        .accessibilityIdentifier("settings.theme.\(option.rawValue)")
    }

    private var toolCallsNote: String {
        switch display.toolCalls {
        case .steps: return "A card with a row for each step."
        case .line: return "One line, such as “Used 3 tools”. Tap it to see the steps."
        case .hidden: return "Not shown. Approvals and errors still appear."
        }
    }
}
#endif
