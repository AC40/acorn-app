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
                        .navigationDestination(for: ChatRoute.self) { route in
                            switch route {
                            case .chat(let id): PhoneChat(chatId: id)
                            case .task(let id): PhoneTask(taskId: id)
                            }
                        }
                }
            }
            Tab("Inbox", systemImage: "tray.fill", value: AppModel.PhoneTab.inbox) {
                NavigationStack { MainChrome { InboxView() } }
            }
            .badge(store.inboxCount)
            Tab("Library", systemImage: "square.stack.fill", value: AppModel.PhoneTab.library) {
                NavigationStack(path: $app.phoneLibraryPath) { PhoneLibrary() }
            }
            Tab("Settings", systemImage: "gearshape.fill", value: AppModel.PhoneTab.settings) {
                NavigationStack(path: $app.phoneSettingsPath) { SettingsList() }.modifier(ErrorsOnTop())
            }
        }
        // The tab bar stays while the reader scrolls: shrunk to one button it
        // hides how many bots wait for an answer.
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
        // A page that loaded something once would keep showing it for the next
        // server. The sheets stay: on an iPad the user changes the server in one.
        .id(ObjectIdentifier(store))
        .recordingStrip()
        .modifier(PadAdaptive())
        .chatSheets()
        // Over the tab bar, and over the message field in a thread.
        .undoToasts(isRoot: true, bottom: 72)
        .overlay(alignment: .bottom) { NoticeToast() }
        .sheet(item: $app.botSettings) { req in BotSettingsView(botId: req.botId, section: req.section).id(req.botId).environment(store).environment(app) }
        .sheet(isPresented: $app.showsNewBot) { NewBotSheet().environment(store).environment(app) }
        .sheet(isPresented: $app.showsNewGroup) { GroupEditor().environment(store).environment(app) }
        .sheet(item: $app.editGroup) { req in GroupEditor(groupId: req.groupId).environment(store).environment(app) }
        .routineSheets(app, store: store)
        .meetingSheets(app, store: store)
        .fullScreenCover(item: Binding(get: { app.phoneMeeting.map(MeetingRoute.init) }, set: { app.phoneMeeting = $0?.id })) { r in
            NavigationStack { MeetingView(meetingId: r.id, standalone: true).id(r.id) }
                .recordingStrip()
                .modifier(ErrorsOnTop())
                .environment(store).environment(app)
        }
        .modifier(SideSheet())
        // A page opened from a card or a link: full screen, with Share.
        .fullScreenCover(item: Binding(get: { app.phonePage.map(PageRoute.init) }, set: { app.phonePage = $0?.id })) { r in
            NavigationStack { PageView(pageId: r.id, standalone: true).id(r.id) }
                .modifier(ErrorsOnTop())
                .environment(store).environment(app)
        }
        // "Show in Files" on a file a bot sent.
        .sheet(item: $app.filesTarget) { t in
            NavigationStack {
                FilesView(root: t.root, path: t.path, open: t.open)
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
    /// What else matches: pages, files, meetings, messages, …
    @State private var search = AppSearch()
    /// Drag handles on the pins. A long press on a row opens its menu.
    @State private var ordering = EditMode.inactive
    @Environment(\.dynamicTypeSize) private var textSize

    var body: some View {
        // The keyboard adds a space after a word it completed: that alone is no search.
        let searches = !query.trimmed.isEmpty
        let found = searches ? store.chats(matching: query) : []
        // Beside an open page the page has the banner and the errors.
        PadOptional(plain: app.isWide) {
            List {
                if !searches, UpdateNotice.shared.stage != nil {
                    UpdateNoticeButton()
                        .listRowInsets(EdgeInsets(top: 6, leading: 16, bottom: 6, trailing: 16))
                        .listRowBackground(Color.clear).listRowSeparator(.hidden)
                }
                if app.isWide, !searches { PadInboxRow() }
                if store.bots.isEmpty {
                    if store.hasLoaded {
                        EmptyStateView(avatar: Avatar(colors: AcornColor.blobPalettes[2], seed: 9, shape: "rabbit"), title: String(localized: "No bots yet"), message: store.maySetUp ? String(localized: "Make one to get started.") : String(localized: "Make one on a device that may do everything.")) {
                            if store.maySetUp { Button("New Bot") { app.showsNewBot = true }.buttonStyle(.acornPrimary(small: true)) }
                        }
                        .listRowBackground(Color.clear)
                        .listRowSeparator(.hidden)
                    } else {
                        SkeletonRows(count: 4).listRowBackground(Color.clear).listRowSeparator(.hidden)
                    }
                }
                if !searches {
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
                    if search.only == nil { ForEach(found) { row($0) }.listSectionSeparator(.hidden) }
                }
                if app.isWide, !searches { PadLibraryRows() }
                if searches { PhoneFound(search: search) }
                if searches && found.isEmpty && search.groups.isEmpty && !search.searching && !search.isOffline && search.error == nil && !store.bots.isEmpty {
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
            .animation(Motion.standard, value: app.chatLayout.parts.map { [$0.title] + $0.visible.map(\.id) })
            .refreshable { await store.refreshAll() }
            .modifier(BotFileDrop())
        }
        .navigationTitle("Bots")
        .scrollDismissesKeyboard(.immediately)
        // The tab bar comes back while the list slides in. In a swipe back
        // that is when the finger lets go: until then the thread keeps its
        // message field, and keeps it when the swipe is given up.
        .background { ReturnWatch { if !app.isWide { withAnimation(.easeOut(duration: 0.25)) { app.botListOnScreen = true } } } }
        .onDisappear { if app.isWide || !app.phonePath.isEmpty { app.botListOnScreen = false } }
        .searchable(text: $query, prompt: "Search")
        .onChange(of: query) { _, text in if text.trimmed.isEmpty { search.show(only: nil) } }
        .task(id: [query, search.only?.rawValue]) {
            search.find(query, app: app, store: store, commands: nil)
            await search.ask(app: app, store: store) { nil }
        }
        .toolbar {
            ToolbarItem(placement: .topBarLeading) {
                @Bindable var app = app
                if ordering == .active {
                    Button("Done") { withAnimation(Motion.standard) { ordering = .inactive } }
                        .accessibilityIdentifier("bots.ordered")
                } else {
                Menu {
                    Toggle("Unread Only", systemImage: "envelope.badge", isOn: $app.chatPrefs.unreadOnly)
                    Divider()
                    Button("New Section…", systemImage: "folder.badge.plus") { app.namingSection = .new(chatId: nil) }
                    if store.chatList.pins.count > 1 {
                        Button("Reorder Pins", systemImage: "arrow.up.arrow.down") { withAnimation(Motion.standard) { ordering = .active } }
                    }
                } label: {
                    Image(systemName: app.chatPrefs.unreadOnly ? "line.3.horizontal.decrease.circle.fill" : "line.3.horizontal.decrease")
                }
                .tint(app.chatPrefs.unreadOnly ? AcornColor.accent : nil)
                .accessibilityLabel(app.chatPrefs.unreadOnly ? "List options, unread only is on" : "List options")
                .accessibilityIdentifier("bots.options")
                }
            }
            if store.maySetUp {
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
    }

    @ViewBuilder private func rows(_ part: ChatLayout.Part) -> some View {
        if part.kind == .pinned, ordering != .active, !textSize.isAccessibilitySize {
            PinGrid(entries: part.visible)
                .listRowInsets(EdgeInsets(top: 0, leading: 12, bottom: 8, trailing: 12))
                .listRowBackground(Color.clear).listRowSeparator(.hidden)
        } else if part.kind == .pinned {
            // Rows have handles to drag, and room for very large text.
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
        return Group {
            let words = ChatRow(entry: entry, showsUnread: !isOpen || store.keepsUnread(thread: entry.threadId))
            if app.isWide {
                Button { app.open(chat: entry.id) } label: { words }
                    .buttonStyle(.plain)
                    .modifier(PadRowBackground(isOpen: isOpen))
                    .listRowInsets(EdgeInsets(top: 6, leading: 14, bottom: 6, trailing: 16))
            } else {
                ListRowButton(ground: AcornColor.canvas, isOpen: app.phonePath.first == .chat(entry.id) && !app.botListOnScreen,
                              insets: EdgeInsets(top: 6, leading: 14, bottom: 6, trailing: 16)) { app.open(chat: entry.id) } label: { words }
            }
        }
            .accessibilityAddTraits(.isButton)
            // As in Messages and Telegram: read and pin on the left, quiet on the right.
            .swipeActions(edge: .leading) {
                let unread = entry.unreadCount > 0
                Button { if unread { app.markRead(entry) } else { app.markUnread(entry) } } label: {
                    Label(unread ? String(localized: "Read (mark)", defaultValue: "Read") : String(localized: "Unread"), systemImage: unread ? "envelope.open.fill" : "envelope.badge.fill")
                }
                .tint(AcornColor.sky)
                Button { app.setPinned(entry.id, !pinned) } label: { Label(pinned ? "Unpin" : "Pin", systemImage: pinned ? "pin.slash.fill" : "pin.fill") }
                    .tint(AcornColor.accent)
            }
            .swipeActions(edge: .trailing, allowsFullSwipe: false) {
                Button { app.setMuted(entry.id, !muted) } label: { Label(muted ? "Unmute" : "Mute", systemImage: muted ? "bell.fill" : "bell.slash.fill") }
                    .tint(AcornColor.inkTertiary)
            }
            .contextMenu { ChatMenuItems(chat: entry) }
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
                    Text(hit.title(in: store)).font(.acornHeadline).foregroundStyle(AcornColor.ink).lineLimit(1)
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

/// A chat. The header floats over it as in Telegram: the round back button,
/// and a glass capsule with the picture, the name and what goes on. The
/// capsule opens the page of the bot or the group.
struct PhoneChat: View {
    var chatId: String
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @State private var showsInfo = false

    var body: some View {
        if let chat = store.chat(chatId) { page(chat) } else { ChatNotFound() }
    }

    private func page(_ chat: ChatEntry) -> some View {
        MainChrome { ChatThread(chat: chat) }
            // The name is what the back button of the chat's page says.
            .navigationTitle(chat.name)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .principal) {
                    PhoneChatTitle(chat: chat)
                }
                // The system draws the button: its glass then turns into the
                // buttons of the next page, and answers a touch like the back button.
                ToolbarItem(placement: .topBarTrailing) {
                    Button("Find in Thread", systemImage: "magnifyingglass") { app.findToken += 1 }
                        .accessibilityIdentifier("thread.find")
                }
            }
            // Hidden while the thread covers the list. Tied to the list, not
            // to this page: a fixed `.hidden` gives the bar back only after a
            // swipe back has ended, with a jump. Tied to the list it slides in
            // with it (see `ReturnWatch`).
            .toolbar(app.botListOnScreen ? .visible : .hidden, for: .tabBar)
            .onAppear { app.botListOnScreen = false }
            .onChange(of: app.infoToken) { showsInfo.toggle() }
            .navigationDestination(isPresented: $showsInfo) { PhoneChatPage(chatId: chatId) }
    }
}

/// The capsule in the middle of the thread header: the picture, the name, and
/// under it what goes on ("Idle", "Thinking…", "Working · 2 queued") or, in a
/// quiet group, its members. One element, not a capsule and a separate button
/// for the picture. A tap opens the details; while the chat waits for you, a tap
/// on the words goes to what it waits for.
private struct PhoneChatTitle: View {
    var chat: ChatEntry
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app

    var body: some View {
        let waiting = store.waitingApproval(in: chat)
        ThreadTitle(name: chat.name, onPicture: { app.performFromMenu(.details) }, onWords: waiting.map { a in { app.open(approval: a) } }) {
            switch chat {
            case .bot(let bot): BlobView(avatar: bot.avatar, mood: BlobMood(bot.status))
            case .group(let group): GroupAvatar(group: group, size: 32)
            }
        } status: {
            if chat.state != .idle { StatusDot(state: chat.state, size: 6) }
            Text(words)
                .foregroundStyle(chat.state.isBusy ? AcornColor.accent : AcornColor.inkSecondary)
                .contentTransition(.opacity)
        }
        .animation(Motion.quick, value: words)
    }

    private var words: String {
        switch chat {
        case .group(let group):
            return GroupStatusText.text(group, store: store) ?? store.members(of: group).map(\.name).allOf
        case .bot(let bot):
            let s = bot.status
            let now = switch s.state {
            case .thinking: String(localized: "Thinking…")
            case .working: s.detail ?? String(localized: "Working…")
            case .waitingApproval: s.waitingText
            default: s.detail ?? s.state.label
            }
            return s.queueLength > 0 ? now + " · " + String(localized: "\(s.queueLength) queued") : now
        }
    }
}

/// The page of a bot or a group, pushed from its chat (as a contact's page is
/// in Telegram): the card, the brain, memory, routines and files, or the
/// members, each of which opens its own chat.
private struct PhoneChatPage: View {
    var chatId: String
    @Environment(AcornStore.self) private var store

    var body: some View {
        if let chat = store.chat(chatId) {
            MainChrome { ChatInspector(chat: chat).titleUnderHero(chat.name) }
        } else {
            ChatNotFound()
        }
    }
}

// MARK: - Library

/// The pages that the Mac sidebar calls the Library, each with what is new there.
struct PhoneLibrary: View {
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app

    var body: some View {
        List {
            if [Feature.routines, .meetings, .tasks].contains(where: store.has) {
                ListGroup(String(localized: "What your bots do")) {
                    row(.routines, nextRoutine)
                    row(.meetings, meetings)
                    row(.tasks, tasks)
                }
            }
            ListGroup(String(localized: "What they make and know")) {
                row(.files, String(localized: "Your folders and theirs"))
                row(.pages, store.pages.first.map { String(localized: "Newest: \($0.title)") } ?? String(localized: "Small apps and documents that bots build"))
                row(.skills, store.skills.isEmpty ? String(localized: "Instructions any bot can follow") : store.skills.prefix(3).map(\.name).joined(separator: ", "))
            }
            ListGroup(nil) {
                row(.usage, String(localized: "Tokens, cost and limits"))
            }
        }
        .scrollContentBackground(.hidden)
        .background(AcornColor.page)
        .navigationTitle("Library")
        .navigationDestination(for: TaskRoute.self) { PhoneTask(taskId: $0.id) }
        .navigationDestination(for: MeetingRoute.self) { r in
            MeetingView(meetingId: r.id).id(r.id)
                .onAppear { app.phoneLibraryPage = .meeting(r.id) }
        }
        .navigationDestination(for: LibraryPage.self) { page in
            MainChrome { LibraryPageView(page: page) }
                .onAppear { app.phoneLibraryPage = .library(page) }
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
        if let now = on.first(where: \.running) { return String(localized: "\(now.name) is running") }
        if let next = on.filter({ $0.nextRunAt != nil }).min(by: { $0.nextRunAt! < $1.nextRunAt! }), let at = next.nextRunAt {
            return String(localized: "Next: \(next.name), \(at.formatted(.relative(presentation: .named)))")
        }
        return on.isEmpty ? String(localized: "Work that starts by itself") : String(localized: "\(on.count) active")
    }

    private var meetings: String {
        if let now = store.meetings.now.first { return String(localized: "Now: \(now.title)") }
        if let last = store.meetings.past.first { return String(localized: "Last: \(last.title)") }
        return String(localized: "Recordings, transcripts and notes")
    }

    private var tasks: String {
        let open = store.openTasks
        return open.isEmpty ? String(localized: "Nothing is running") : TaskWords.open(open)
    }

    @ViewBuilder private func row(_ page: LibraryPage, _ detail: String) -> some View {
        if store.shows(page) {
            ListPageRow(symbol: page.symbol, tint: page.tint, title: page.title, text: detail, isOpen: app.phoneLibraryPage == .library(page)) {
                app.phoneLibraryPath.append(page)
            }
            .accessibilityIdentifier("library.\(page.name.key.lowercased())")
        }
    }
}
#endif
