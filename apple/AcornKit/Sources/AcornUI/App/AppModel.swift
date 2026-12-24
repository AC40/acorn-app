import SwiftUI
#if canImport(UIKit)
import UIKit
#endif

/// What the main window shows.
public enum SidebarItem: Hashable, Sendable {
    case inbox
    case bot(String)
    case group(String)
    case routines
    /// Background tasks of all bots.
    case tasks
    case files
    case skills
    case usage
    /// Library › Pages: the pages of all bots.
    case pages
    /// One page, open in the main window (Mac).
    case page(String)
    /// Library › Meetings: calls that were recorded, go on, or come up.
    case meetings
    /// One meeting, open in the main window (Mac, iPad with a sidebar).
    case meeting(String)
}

/// A folder to show on the Files page ("Show in Files" on a sent file).
public struct FilesTarget: Hashable, Sendable, Identifiable {
    public var id: UUID { token }
    public var root: FileRoot
    public var path: String
    public var token = UUID()
    public init(root: FileRoot, path: String) {
        self.root = root
        self.path = path
    }
}

/// App-wide state: paired servers, the active server's store, navigation,
/// deep links. Shared by the Mac and iPhone apps.
@MainActor
@Observable
public final class AppModel {
    public let credentials: any CredentialStore
    @ObservationIgnored let transport: any HTTPTransport

    public private(set) var accounts: [ServerAccount] = []
    public private(set) var store: AcornStore?

    /// Onboarding runs until the user finishes it (also after pairing).
    public var isOnboarding = false {
        didSet { if oldValue, !isOnboarding { notifier?.askOnce() } }
    }
    public var onboarding = OnboardingModel()

    // Navigation
    public var selection: SidebarItem? = .inbox {
        didSet { selectionChanged(from: oldValue) }
    }
    /// Where Back and Forward go (⌘[ and ⌘]).
    var history = NavHistory()
    /// Folds of this device, and the "Unread only" filter.
    public var chatPrefs = ChatListPrefs.load() {
        didSet { if chatPrefs != oldValue { chatPrefs.save() } }
    }
    /// Pinned Library pages and the Library's folds (Mac sidebar), of this device.
    public var libraryPrefs = LibraryPrefs.load() {
        didSet { if libraryPrefs != oldValue { libraryPrefs.save() } }
    }
    /// The same without the pages of features that are off: what is on screen.
    var library: LibraryPrefs {
        var p = libraryPrefs
        p.hidden = Set(LibraryPrefs.all.filter { store?.shows($0) == false })
        return p
    }
    /// The order of the list while ⌘ is held: rows must not move under a number.
    var heldLayout: ChatLayout?
    /// ⌘ is held: the rows show their numbers.
    public var showsChatNumbers = false
    /// The chat whose name is being changed.
    public var renamingChat: String?
    /// The snooze sheet of a note, the sheet for a copy of a bot, the name of a section, and a delete that must be confirmed.
    public var snoozing: SnoozeTarget?
    public var duplicatingBot: BotRef?
    public var namingSection: SectionNaming?
    public var confirmingDelete: Deletion?
    /// What can be undone right now (see `UndoToast`).
    public var undo: UndoOffer?
    @ObservationIgnored var undoHosts: Set<UUID> = []
    /// A window with one chat has a model of its own (Mac): its own thread
    /// tokens and sheets, and everything else goes to the main window's model.
    @ObservationIgnored public private(set) weak var parent: AppModel?
    public private(set) var windowChat: String?
    /// Set by the main window: opens a chat's own window, and brings the main window forward.
    @ObservationIgnored public var openChatWindow: ((String) -> Void)?
    @ObservationIgnored public var showMainWindow: (() -> Void)?
    /// The model of the main window.
    var root: AppModel { parent ?? self }
    public var showsInspector = true
    /// The background task open beside the chat (Mac); in a narrow window it
    /// takes the chat's place.
    public var openTask: String? {
        didSet { if openTask != nil { openSide = nil } }
    }
    /// The bot whose side question is open, in the same place (a sheet on
    /// the iPhone and in a chat's own window).
    public var openSide: String?
    /// The side panel, with the details or with a task. Hiding it also puts
    /// the task away.
    public var showsSidePanel: Bool {
        get { showsInspector || panel != nil }
        set {
            showsInspector = newValue
            if !newValue {
                openTask = nil
                openSide = nil
            }
        }
    }
    public var showsCommandPalette = false
    public var botSettings: BotSettingsRequest?
    public var showsNewBot = false
    /// The new-group sheet; `editGroup` opens it for an existing group.
    public var showsNewGroup = false
    public var editGroup: GroupEditRequest?
    /// A routine opened from a card in a thread.
    public var routineSheet: RoutineSheet?
    public var showsBrainPickerFor: String?
    /// Focus the composer (⌘L).
    public var composerFocusToken = 0
    /// Characters typed before the message field had the keyboard; the field takes them when it gets focus.
    public var composerTypeAhead = ""
    /// Open the file dialog of the message field (⇧⌘A) and voice mode (⇧⌘M).
    public var composerAttachToken = 0
    public var composerVoiceToken = 0
    /// A quote from the file viewer for the message field of a thread.
    var composerQuote: ComposerQuote?
    #if os(macOS)
    /// Take a picture of a window (⌥⌘5) or a part of the screen (⌥⌘4).
    public var composerCaptureToken = 0
    var composerCaptureKind: ScreenGrab.Kind = .window
    /// Esc while the message field does not have the keyboard.
    @ObservationIgnored var composerEscape: (() -> Bool)?
    /// Whether a message is being written, if only a file or a quote.
    @ObservationIgnored var composerHasDraft: (() -> Bool)?
    /// ⌘Return while the comment of a quote is being written: sends the
    /// message. False when no comment has the keyboard.
    @ObservationIgnored var composerSendFromComment: (() -> Bool)?
    #endif
    /// Start or stop dictation in the message field (⇧⌘D).
    public var composerDictateToken = 0
    /// Start what the message field holds as a background task (⌥⌘B).
    /// The page of keyboard shortcuts (⌘/).
    public var showsShortcuts = false
    /// "Send Feedback", also during the first setup, and what is written in it.
    public var showsFeedback = false
    var feedbackDraft = FeedbackDraft()
    #if os(macOS)
    /// The window as it was before the sheet came. It stays here unless the user adds it.
    var feedbackWindow: Data?
    #endif
    /// Find in the open thread: open the bar (⌘F), next and previous match
    /// (⌘G, ⇧⌘G), reply (⌥⌘R). The thread view watches the tokens.
    public var findToken = 0
    public var findNextToken = 0
    public var findPreviousToken = 0
    /// To the user's previous (-1) or next (1) question.
    public var questionToken = 0
    public var questionStep = -1
    public var replyToken = 0
    /// Edit the last queued message in the message field (⌥⌘E).
    public var editQueuedToken = 0
    /// The ⌘K palette shows only message hits ("Search All Messages").
    public var paletteMessagesOnly = false
    /// A message to scroll to once its bot's thread is open (a search hit
    /// from the palette or the iPhone bot list, a clicked notification, or a
    /// routine run from the run history).
    public var jumpTarget: JumpTarget?
    /// Show or hide the Mac sidebar (⌃⌘S).
    public var sidebarToggleToken = 0
    /// Opens the Mac Settings window. Set by the main window, which has
    /// SwiftUI's `openSettings`.
    @ObservationIgnored public var openSettingsWindow: (() -> Void)?
    /// The page and row Settings opens on next (a search hit, a link).
    public var settingsTarget: SettingsTarget?
    public var settingsToken = 0
    /// Settings › Connections opens the sheet for a new mail account.
    public var addsMailAccount = false
    /// Settings › Connections opens the list of all that can be connected.
    public var addsConnection = false
    /// What a key press just did, shown for a moment.
    public var notice: Notice?
    /// Local notifications (set by the app). Follows the active server.
    @ObservationIgnored public var notifier: LocalNotifier? {
        didSet { if let store { notifier?.attach(store) } }
    }
    /// App lock, widgets, share sheet, Siri (set by the app). Nil in previews and tests.
    public var system: SystemHub?
    /// The app lock covers everything now.
    public var isLocked: Bool { root.system?.lock.isLocked == true }
    /// Where "Back" on an open page goes (Mac): what the window showed before.
    public var pageReturn: SidebarItem?
    /// On iPhone: the page shown full screen over everything.
    public var phonePage: String?
    /// The same for a meeting that a card or a link opened.
    public var phoneMeeting: String?
    /// The moment an open meeting goes to (a search hit, a link).
    public var meetingTarget: MeetingTarget?
    public var meetingSheet: MeetingSheet?
    /// ⌘F in a meeting: search in its transcript; in the list: its search field.
    var meetingFindToken = 0
    /// Recording on this device, for the whole app: it goes on when the user opens another chat or server.
    public let recordings: RecordingDesk
    /// Plays the sound of a meeting, also while the user reads something else.
    @ObservationIgnored let meetingPlayer: MeetingPlayer
    /// The folder the Files page opens at next ("Show in Files"). On iPhone
    /// it opens Files in a sheet.
    public var filesTarget: FilesTarget?
    /// The window has a sidebar (Mac, and an iPad with room): `selection`
    /// says what is open. Without one the tabs below do. See `PadNavigation`.
    #if os(macOS)
    public let isWide = true
    #else
    public internal(set) var isWide = false
    /// iPad: the details have a place beside the chat.
    public internal(set) var panelFits = false
    /// iPad: Settings over the window with a sidebar.
    var showsPadSettings = false
    /// What the iPad's menu bar shows; see `MenuState.current`.
    var menuState: MenuState?
    var showsPadSidebar = true
    /// The Library page the tabs show.
    var phoneLibraryPage: SidebarItem?
    /// Opens or closes the page with the chat's details where they have no place beside it.
    var infoToken = 0
    #endif
    /// ⌘F on the Files page: its search field.
    public var filesSearchToken = 0
    /// On iPhone: the bot opened in the Bots tab.
    public var phonePath: [String] = []
    public var phoneTab: PhoneTab = .bots
    /// The pages open in the Settings and Library tabs. Kept here, not in
    /// the views: a theme change builds the views again, and the reader
    /// must stay on the page where they changed it.
    public var phoneSettingsPath: [SettingsSection] = []
    public var phoneLibraryPath = NavigationPath()
    /// True while the Bots list is on screen, also partly, during a swipe
    /// back from a thread. The tab bar follows it (see `PhoneThread`).
    public var botListOnScreen = true

    /// Set by the app when AcornComputer is linked (Mac only): makes the
    /// executor for a server's store (and hooks it up). Setting it applies it
    /// to the active store too.
    @ObservationIgnored public var makeComputerExecutor: ((AcornStore) -> (any ComputerExecutor)?)? {
        didSet { if let store { store.computerExecutor = makeComputerExecutor?(store) } }
    }

    /// This device's calendar, contacts, … for bots (set by the app).
    @ObservationIgnored public var appleData: (any AppleDataHost)? { didSet { store?.appleHost = appleData } }

    /// Bots · Inbox · Library (routines, files, skills, connections, secrets, as in the
    /// Mac sidebar) · Settings.
    public enum PhoneTab: Hashable, Sendable { case bots, inbox, library, settings }

    public struct GroupEditRequest: Identifiable, Hashable, Sendable {
        public var groupId: String
        public var id: String { groupId }
        public init(groupId: String) { self.groupId = groupId }
    }

    /// A message to show: the thread loads older pages until it is there.
    public struct JumpTarget: Hashable, Sendable {
        /// The bot or group whose thread holds the message.
        public var botId: String
        public var itemId: String
        public var seq: Int
        /// The search text, to mark the words in the thread.
        public var query: String?
        public var token = UUID()
        public init(botId: String, itemId: String, seq: Int, query: String? = nil) {
            self.botId = botId
            self.itemId = itemId
            self.seq = seq
            self.query = query
        }
    }

    /// Opens a bot's or group's thread at a message.
    public func open(hit: SearchHit, query: String?) {
        if let groupId = hit.groupId {
            jumpTarget = JumpTarget(botId: groupId, itemId: hit.itemId, seq: hit.seq, query: query)
            open(group: groupId)
            return
        }
        jumpTarget = JumpTarget(botId: hit.botId, itemId: hit.itemId, seq: hit.seq, query: query)
        open(bot: hit.botId)
    }

    /// Closes what covers the screen, so that the place a link or a
    /// notification leads to is not opened behind it. A form keeps what the
    /// user has typed.
    func uncover() {
        if case .detail? = routineSheet { routineSheet = nil }
        #if os(iOS)
        phonePage = nil
        phoneMeeting = nil
        filesTarget = nil
        #endif
    }

    /// Opens a bot's thread at the item of a routine run.
    public func open(run: RoutineRun, botId: String) {
        botSettings = nil
        if let itemId = run.itemId {
            jumpTarget = JumpTarget(botId: botId, itemId: itemId, seq: run.itemSeq ?? 0)
        }
        open(bot: botId)
    }

    public struct BotSettingsRequest: Identifiable, Hashable, Sendable {
        public var botId: String
        public var section: BotSettingsSection
        /// One sheet for all requests: a new one, from the Settings window for
        /// example, turns the page of the sheet that is open.
        public var id: String { "bot-settings" }
        public init(botId: String, section: BotSettingsSection = .profile) {
            self.botId = botId
            self.section = section
        }
    }

    public init(credentials: any CredentialStore = KeychainCredentialStore(), transport: any HTTPTransport = URLSessionTransport()) {
        self.credentials = credentials
        self.transport = transport
        recordings = RecordingDesk(directory: Self.recordingsDirectory)
        meetingPlayer = MeetingPlayer()
        accounts = credentials.loadAccounts()
        let activeId = UserDefaults.standard.string(forKey: "activeAccount")
        if let account = accounts.first(where: { $0.id == activeId }) ?? accounts.first {
            activate(account)
        } else {
            isOnboarding = true
        }
    }

    /// For previews and tests: an app model around an existing store.
    public init(store: AcornStore) {
        self.credentials = InMemoryCredentialStore([store.account])
        self.transport = store.api.transport
        self.accounts = [store.account]
        recordings = RecordingDesk(directory: nil)
        meetingPlayer = MeetingPlayer()
        self.store = store
        recordings.attach(store)
        if let first = store.bots.first { selection = .bot(first.id) }
    }

    /// The model of a window that shows one bot or group.
    init(window chatId: String, of parent: AppModel) {
        credentials = parent.credentials
        transport = parent.transport
        accounts = parent.accounts
        recordings = parent.recordings
        meetingPlayer = parent.meetingPlayer
        store = parent.store
        self.parent = parent
        windowChat = chatId
        selection = store?.chat(chatId)?.sidebarItem
        showsInspector = false
    }

    /// A chat window that opened before the bots were loaded.
    func adoptWindowChat() { selection = store?.chat(windowChat)?.sidebarItem }

    private func selectionChanged(from old: SidebarItem?) {
        guard selection != old else { return }
        if let windowChat {
            // This window shows its chat only; another page opens in the main window.
            let own = store?.chat(windowChat)?.sidebarItem
            guard selection != own else { return }
            let wanted = selection
            selection = own
            parent?.selection = wanted
            parent?.showMainWindow?()
            return
        }
        openTask = nil
        openSide = nil
        history.visit(from: old, to: selection)
    }

    // MARK: Accounts

    /// Forgets every saved server on this device (used by UI tests to start signed out).
    public static func forgetAllAccounts(credentials: any CredentialStore = KeychainCredentialStore()) {
        for account in credentials.loadAccounts() { SnapshotCache.remove(for: account) }
        try? credentials.saveAccounts([])
        UserDefaults.standard.removeObject(forKey: "activeAccount")
    }

    public func activate(_ account: ServerAccount) {
        store?.stop()
        let s = AcornStore(account: account, transport: transport)
        s.threadCacheDirectory = SnapshotCache.threadsDirectory(for: account)
        s.outboxDirectory = SnapshotCache.outboxDirectory(for: account)
        if let cached = SnapshotCache.load(for: account) { s.restore(cached) }
        s.onRefreshed = { [weak s] in s.map { SnapshotCache.save($0.snapshot, for: account) } }
        if let make = makeComputerExecutor { s.computerExecutor = make(s) }
        s.appleHost = appleData
        store = s
        meetingPlayer.stop()
        recordings.attach(s)
        UserDefaults.standard.set(account.id, forKey: "activeAccount")
        notifier?.attach(s)
        s.start()
        if case .bot(let id)? = selection, s.bot(id) == nil { selection = .inbox }
        if case .group(let id)? = selection, s.group(id) == nil { selection = .inbox }
    }

    /// Pairs with a server and makes it active.
    public func pair(server: URL, code: String) async throws -> PairResponse {
        let api = APIClient(baseURL: server, transport: transport)
        let response = try await api.pair(PairRequest(code: code, deviceName: Self.deviceName, platform: .current))
        let account = ServerAccount(serverURL: server, token: response.token, deviceId: response.device.id, serverName: response.server.name)
        accounts.removeAll { $0.serverURL == server }
        accounts.append(account)
        try credentials.saveAccounts(accounts)
        activate(account)
        return response
    }

    /// Forgets a server on this device.
    public func signOut(_ account: ServerAccount) {
        accounts.removeAll { $0.id == account.id }
        try? credentials.saveAccounts(accounts)
        SnapshotCache.remove(for: account)
        if store?.account.id == account.id {
            store?.stop()
            store = nil
            if let next = accounts.first { activate(next) } else {
                onboarding = OnboardingModel()
                isOnboarding = true
            }
        }
    }

    public func saveCache() {
        guard let store else { return }
        SnapshotCache.save(store.snapshot, for: store.account)
        store.saveThreadCaches()
    }

    public static var deviceName: String {
        #if os(macOS)
        return Host.current().localizedName ?? "Mac"
        #else
        return UIDevice.current.name
        #endif
    }

    // MARK: Deep links

    public func handle(url: URL) {
        guard let link = DeepLink(url: url) else { return }
        switch link {
        case .pair, .oauthDone: break
        default:
            uncover()
            botSettings = nil // saves by itself
        }
        switch link {
        case .pair(let server, let code):
            onboarding = OnboardingModel() // a new server: forget the last run's bot and brain
            onboarding.serverText = ServerAddress.display(server)
            onboarding.code = code ?? ""
            onboarding.step = .connect
            onboarding.autoConnect = code != nil
            isOnboarding = true
        case .bot(let id, let item):
            guard let bot = store?.bot(id) else { return }
            open(bot: bot.id, item: item)
        case .group(let id, let item):
            guard store?.group(id) != nil else { return }
            open(group: id, item: item)
        case .approval(let id):
            // At its card in the bot's or group's thread while it is open; else the inbox.
            if let a = store?.pendingApprovals.first(where: { $0.id == id }), let t = store?.task(threadId: a.threadId) {
                open(task: t, item: a.itemId)
            } else if let a = store?.pendingApprovals.first(where: { $0.id == id }), let g = store?.group(threadId: a.threadId) {
                open(group: g.id, item: a.itemId)
            } else if let a = store?.pendingApprovals.first(where: { $0.id == id }), store?.bot(a.botId) != nil {
                open(bot: a.botId, item: a.itemId)
            } else {
                selection = .inbox
                phoneTab = .inbox
            }
        case .inbox:
            selection = .inbox
            phoneTab = .inbox
        case .oauthDone:
            Task { await store?.refreshConnections() }
        case .page(let id):
            open(page: id)
        case .meeting(let id, let ms):
            open(meeting: id, atMs: ms)
        case .meetings:
            showMeetings()
        case .routine(let id):
            // The list is under it, for when it is gone meanwhile.
            showRoutines()
            routineSheet = .detail(id)
        case .routines:
            showRoutines()
        case .task(let id):
            Task {
                if store?.task(id) == nil { try? await store?.loadTask(id) }
                if let task = store?.task(id) { open(task: task) }
            }
        }
    }

    private func showRoutines() {
        selection = .routines
        phoneTab = .library
        #if os(iOS)
        phoneLibraryPath = NavigationPath([PhoneLibrary.Page.routines])
        #endif
    }

    /// Opens a page: in the main window on the Mac (Back returns to what it
    /// showed), full screen on iPhone.
    public func open(page id: String) {
        #if os(macOS)
        rememberReturn()
        selection = .page(id)
        #else
        uncover()
        phonePage = id
        #endif
    }

    /// Shows a sent file's folder on the Files page.
    public func showInFiles(_ source: FileSource) {
        guard let root = source.fileRoot else { return }
        filesTarget = FilesTarget(root: root, path: source.folder)
        #if os(macOS)
        selection = .files
        #endif
    }

    public func open(bot id: String, item: String? = nil) {
        if handsOver(id) { parent?.open(bot: id, item: item); parent?.showMainWindow?(); return }
        uncover()
        selection = .bot(id)
        phoneTab = .bots
        phonePath = [id]
        // A clicked notification: scroll to the item once the thread shows it.
        if let item {
            let bot = store?.bots.first { $0.id == id || $0.handle == id }
            let seq = bot.flatMap { b in store?.thread(for: b).item(item)?.seq } ?? 0
            if seq == 0 { locate(item, openedChat: bot?.id ?? id); return }
            jumpTarget = JumpTarget(botId: bot?.id ?? id, itemId: item, seq: seq)
        }
    }

    public func open(group id: String, item: String? = nil) {
        if handsOver(id) { parent?.open(group: id, item: item); parent?.showMainWindow?(); return }
        uncover()
        selection = .group(id)
        phoneTab = .bots
        phonePath = [id]
        if let item, let group = store?.group(id) {
            let seq = store?.thread(for: group).item(item)?.seq ?? 0
            if seq == 0 { locate(item, openedChat: id); return }
            jumpTarget = JumpTarget(botId: id, itemId: item, seq: seq)
        }
    }

    /// Opens a background task: beside its chat on the Mac (or beside the
    /// list of tasks when that is open), pushed on the iPhone.
    public func open(task: BotTask, item: String? = nil) {
        uncover()
        let chat = task.groupId ?? task.botId
        if isWide, selection != .tasks {
            let there: SidebarItem = task.groupId != nil ? .group(chat) : .bot(chat)
            if selection != there { selection = there }
        }
        if isWide { openTask = task.id }
        #if os(iOS)
        if isWide {} else if phoneTab == .library {
            phoneLibraryPath.append(TaskRoute(id: task.id))
        } else if phonePath.last != task.id {
            let inChat = phoneTab == .bots && phonePath.last == chat
            phoneTab = .bots
            phonePath = inChat ? phonePath + [task.id] : [chat, task.id]
        }
        #endif
        if let item {
            jumpTarget = JumpTarget(botId: task.id, itemId: item, seq: store.flatMap { $0.thread(for: $0.standIn(for: task)).item(item)?.seq } ?? 0)
        }
    }

    /// Opens the chat at the card of the task's batch.
    public func showInChat(_ task: BotTask) {
        let card = task.cardItemId.isEmpty ? nil : task.cardItemId
        if let g = task.groupId { open(group: g, item: card) } else { open(bot: task.botId, item: card) }
    }

    /// Deletes a task and leaves its view.
    public func delete(task: BotTask) {
        if openTask == task.id { openTask = nil }
        phonePath.removeAll { $0 == task.id }
        store?.attempt { try await $0.deleteTask(task.id) }
    }

    /// Opens the thread where an approval waits: a task's, a group's or the bot's own.
    public func open(approval a: ApprovalRequest) {
        if let t = store?.task(threadId: a.threadId) { open(task: t, item: a.itemId) }
        else if let g = store?.group(threadId: a.threadId) { open(group: g.id, item: a.itemId) } else { open(bot: a.botId, item: a.itemId) }
    }

    /// Opens the thread of something that was decided without a person, at its card when it has one.
    public func open(decision d: AutoDecision) {
        if let t = store?.task(threadId: d.threadId) { open(task: t, item: d.itemId) }
        else if let g = store?.group(threadId: d.threadId) { open(group: g.id, item: d.itemId) } else { open(bot: d.botId, item: d.itemId) }
    }

    /// The group list changed: an open group that is gone (deleted here or
    /// elsewhere) leaves the window on the Inbox.
    public func groupsChanged(to ids: [String]) {
        phonePath.removeAll { id in store?.bot(id) == nil && !ids.contains(id) && store?.task(id) == nil }
        if case .group(let id)? = selection, !ids.contains(id) { selection = .inbox }
    }

    /// The bot list changed. When the open bot is gone (deleted here, on
    /// another device or by a manager bot), the window moves to the bot that
    /// took its place in the list, or to the Inbox, instead of an empty page.
    public func botsChanged(from old: [String], to new: [String]) {
        phonePath.removeAll { id in !new.contains(id) && store?.group(id) == nil && store?.task(id) == nil }
        guard case .bot(let id)? = selection, !new.contains(id) else { return }
        if let i = old.firstIndex(of: id),
           let next = old[(i + 1)...].first(where: new.contains) ?? old[..<i].last(where: new.contains) {
            selection = .bot(next)
        } else {
            selection = .inbox
        }
    }

    /// A window for one chat opens no other chat.
    private func handsOver(_ id: String) -> Bool { windowChat != nil && store?.chat(id)?.id != windowChat }

    public var selectedBot: Bot? {
        if case .bot(let id)? = selection { return store?.bot(id) }
        return nil
    }

    public var selectedGroup: BotGroup? {
        if case .group(let id)? = selection { return store?.group(id) }
        return nil
    }
}

/// Caches the last known lists so the app opens instantly, even offline.
enum SnapshotCache {
    static func url(for account: ServerAccount) -> URL? {
        guard let dir = FileManager.default.urls(for: .applicationSupportDirectory, in: .userDomainMask).first?.appendingPathComponent("Acorn/Cache") else { return nil }
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        let name = account.id.data(using: .utf8)!.base64EncodedString().replacingOccurrences(of: "/", with: "_")
        return dir.appendingPathComponent(name + ".json")
    }

    static func load(for account: ServerAccount) -> AcornStore.Snapshot? {
        guard let url = url(for: account), let data = try? Data(contentsOf: url) else { return nil }
        return try? AcornJSON.decoder.decode(AcornStore.Snapshot.self, from: data)
    }

    static func save(_ snapshot: AcornStore.Snapshot, for account: ServerAccount) {
        guard let url = url(for: account), let data = try? AcornJSON.encoder.encode(snapshot) else { return }
        try? data.write(to: url, options: .atomic)
    }

    /// The newest page of each thread (see `ThreadStore.restoreCache`).
    static func threadsDirectory(for account: ServerAccount) -> URL? {
        url(for: account).map { $0.deletingPathExtension().appendingPathExtension("threads") }
    }

    /// Unsent messages (see `Outbox`).
    static func outboxDirectory(for account: ServerAccount) -> URL? {
        url(for: account).map { $0.deletingPathExtension().appendingPathExtension("unsent").appendingPathComponent(Outbox.folderName) }
    }

    static func remove(for account: ServerAccount) {
        guard let url = url(for: account) else { return }
        try? FileManager.default.removeItem(at: url)
        if let threads = threadsDirectory(for: account) { try? FileManager.default.removeItem(at: threads) }
        if let outbox = outboxDirectory(for: account) { try? FileManager.default.removeItem(at: outbox.deletingLastPathComponent()) }
    }
}

// MARK: - Integration points

/// Context handed to the voice mode view (provided by AcornVoice).
public struct VoiceModeContext {
    public var store: AcornStore
    public var bot: Bot
    public var thread: ThreadStore
    public var dismiss: () -> Void
}

extension EnvironmentValues {
    /// The voice mode view. Set by the app when AcornVoice is linked; the
    /// composer shows a voice button only when this is set.
    @Entry public var voiceModeView: ((VoiceModeContext) -> AnyView)? = nil

    /// The Mac "Computer" settings section (permissions, toggle). Set by the
    /// app when AcornComputer is linked; otherwise a built-in fallback shows.
    @Entry public var computerSettingsView: ((AcornStore) -> AnyView)? = nil
}

extension EnvironmentValues {
    /// Snapshot tests only: lay out the Mac window without split-view materials.
    @Entry public var acornFlatChrome = false
}

extension View {
    /// Snapshot tests only: see `acornFlatChrome`.
    public func acornFlatChrome(_ on: Bool = true) -> some View { environment(\.acornFlatChrome, on) }
}
