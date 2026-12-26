import SwiftUI
#if canImport(UIKit)
import UIKit
#endif

/// What the main window shows.
public enum SidebarItem: Hashable, Sendable {
    case inbox
    case bot(String)
    case group(String)
    case library(LibraryPage)
    /// One page, open in the main window (Mac).
    case page(String)
    /// One meeting, open in the main window (Mac, iPad with a sidebar).
    case meeting(String)
}

/// A page of the Bots tab on the iPhone.
public enum ChatRoute: Hashable, Sendable {
    case chat(String), task(String)

    var id: String {
        switch self {
        case .chat(let id), .task(let id): id
        }
    }
}

/// A folder to show on the Files page ("Show in Files" on a sent file).
public struct FilesTarget: Hashable, Sendable, Identifiable {
    public var id: UUID { token }
    public var root: FileRoot
    public var path: String
    /// A file in it to open at once (a search hit).
    public var open: FileEntry?
    public var token = UUID()
    public init(root: FileRoot, path: String, open: FileEntry? = nil) {
        self.root = root
        self.path = path
        self.open = open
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
    /// The saved sign-ins could not be read. They are still there: nothing may be written over them.
    public private(set) var signInProblem: AcornError?
    public private(set) var store: AcornStore?

    /// Onboarding runs until the user finishes it (also after pairing).
    public var isOnboarding = false {
        didSet { if oldValue, !isOnboarding, !isDemo { notifier?.askOnce() } }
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
        didSet { if chatPrefs != oldValue, !isDemo { chatPrefs.save() } }
    }
    /// Pinned Library pages and the Library's folds (Mac sidebar), of this device.
    public var libraryPrefs = LibraryPrefs.load() {
        didSet { if libraryPrefs != oldValue, !isDemo { libraryPrefs.save() } }
    }
    /// The same without the pages of features that are off: what is on screen.
    var library: LibraryPrefs {
        var p = libraryPrefs
        p.hidden = Set(LibraryPage.allCases.filter { store?.shows($0) == false })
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
    /// The sheets for a bot as a file.
    public var sharingBot: BotRef?
    public var importingBot: BotFilePick?
    public var exportingChat: ChatEntry?
    public var namingSection: SectionNaming?
    public var confirmingDelete: ChatEntry?
    /// What can be undone right now (see `UndoToast`).
    public var undo: UndoOffer?
    @ObservationIgnored var undoHosts: Set<UUID> = []
    /// A window with one chat has a model of its own (Mac): its own thread
    /// tokens and sheets, and everything else goes to the main window's model.
    @ObservationIgnored public private(set) weak var parent: AppModel?
    public private(set) var windowChat: String?
    /// Set by the main window: opens a chat's own window, and brings the main window forward.
    @ObservationIgnored public var openChatWindow: ((String) -> Void)?
    @ObservationIgnored public var openPageWindow: ((String) -> Void)?
    @ObservationIgnored public var showMainWindow: (() -> Void)?
    /// The model of the main window.
    var root: AppModel { parent ?? self }
    public var showsInspector = true
    /// The background task or side question beside the chat (Mac, iPad); in a
    /// narrow window it takes the chat's place. A side question is a sheet on
    /// the iPhone and in a chat's own window.
    public var panel: PanelContent?
    public var openTask: String? { if case .task(let id)? = panel { id } else { nil } }
    /// The side panel, with the details or with a task. Hiding it also puts
    /// the task away.
    public var showsSidePanel: Bool {
        get { showsInspector || panel != nil }
        set {
            showsInspector = newValue
            if !newValue { panel = nil }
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
    /// What the message field of a chat does as soon as it is there (a control).
    var composerStart: ComposerStart?
    /// A quote from the file viewer for the message field of a thread.
    var composerQuote: ComposerQuote?
    /// Whether a message is being written, if only a file or a quote.
    @ObservationIgnored var composerHasDraft: (() -> Bool)?
    #if os(macOS)
    /// Take a picture of a window (⌥⌘5) or a part of the screen (⌥⌘4).
    public var composerCaptureToken = 0
    var composerCaptureKind: ScreenGrab.Kind = .window
    /// Esc while the message field does not have the keyboard.
    @ObservationIgnored var composerEscape: (() -> Bool)?
    /// ⌘Return while the comment of a quote is being written: sends the
    /// message. False when no comment has the keyboard.
    @ObservationIgnored var composerSendFromComment: (() -> Bool)?
    #endif
    /// Start or stop dictation in the message field (⇧⌘D).
    public var composerDictateToken = 0
    /// The page of keyboard shortcuts (⌘/).
    public var showsShortcuts = false
    /// "Send Feedback", also during the first setup, and what is written in it.
    public var showsFeedback = false
    /// The notes of this version (`WhatsNew`), and whether this device used Acorn before this start.
    public var showsWhatsNew = false
    @ObservationIgnored var wasUsedBefore = false
    /// Waits here while the demo is on: the demo records nothing.
    @ObservationIgnored var demoRecorder: (any MeetingRecording)?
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
    /// A skill the search opens, and the words a bot's memory opens with.
    var shownSkill: SkillRef?
    var memoryQuery: String?
    /// A message to scroll to once its bot's thread is open (a search hit
    /// from the palette or the iPhone bot list, a clicked notification, or a
    /// routine run from the run history).
    public var jumpTarget: JumpTarget?
    /// Show or hide the sidebar (⌃⌘S), and whether it is there. The window
    /// moves its columns itself and tells how they are.
    public var sidebarToggleToken = 0
    var showsSidebar = true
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
    /// says what is open. Without one the tabs below do. See PadNavigation.swift.
    #if os(macOS)
    public let isWide = true
    /// The window has room for the details beside the chat.
    public internal(set) var panelFits = true
    #else
    public internal(set) var isWide = false
    /// iPad: the details have a place beside the chat.
    public internal(set) var panelFits = false
    /// iPad: Settings over the window with a sidebar.
    var showsPadSettings = false
    /// Opens when that sheet is gone.
    @ObservationIgnored var botSettingsAfterPadSettings: BotSettingsRequest?
    /// What the iPad's menu bar shows; see `MenuState.current`.
    var menuState: MenuState?
    /// The Library page the tabs show.
    var phoneLibraryPage: SidebarItem?
    /// Opens or closes the page with the chat's details where they have no place beside it.
    var infoToken = 0
    #endif
    /// ⌘F on the Files page: its search field.
    public var filesSearchToken = 0
    /// On iPhone: what is open in the Bots tab, on top of the list.
    public var phonePath: [ChatRoute] = []
    public var phoneTab: PhoneTab = .bots
    /// The pages open in the Settings and Library tabs. Kept here, not in
    /// the views: a theme change builds the views again, and the reader
    /// must stay on the page where they changed it.
    public var phoneSettingsPath: [SettingsSection] = []
    public var phoneLibraryPath = NavigationPath()
    /// True while the Bots list is on screen, also partly, during a swipe
    /// back from a thread. The tab bar follows it (see `PhoneChat`).
    public var botListOnScreen = true

    /// Set by the app when AcornComputer is linked (Mac only): makes the
    /// executor for a server's store (and hooks it up). Setting it applies it
    /// to the active store too.
    @ObservationIgnored public var makeComputerExecutor: ((AcornStore) -> (any ComputerExecutor)?)? {
        didSet { if let store { store.computerExecutor = makeComputerExecutor?(store) } }
    }

    /// This device's calendar, contacts, … for bots (set by the app).
    @ObservationIgnored public var appleData: (any AppleDataHost)? { didSet { store?.appleHost = appleData } }

    /// Bots · Inbox · Library (the pages of the Mac sidebar) · Settings.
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
        jumpTarget = JumpTarget(botId: hit.groupId ?? hit.botId, itemId: hit.itemId, seq: hit.seq, query: query)
        if let groupId = hit.groupId { open(group: groupId) } else { open(bot: hit.botId) }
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
        /// The row that a search hit points at, until the page has taken it.
        public var spot: SettingsSpot?
        /// One sheet for all requests: a new one, from the Settings window for
        /// example, turns the page of the sheet that is open.
        public var id: String { "bot-settings" }
        public init(botId: String, section: BotSettingsSection = .profile, spot: SettingsSpot? = nil) {
            self.botId = botId
            self.section = section
            self.spot = spot
        }
    }

    public init(credentials: any CredentialStore = KeychainCredentialStore(), transport: any HTTPTransport = URLSessionTransport()) {
        self.credentials = credentials
        self.transport = transport
        recordings = RecordingDesk(directory: Self.recordingsDirectory)
        meetingPlayer = MeetingPlayer()
        readSignIn()
    }

    /// Reads the saved servers and opens the last one. Again when the keychain said no.
    public func readSignIn() {
        do {
            accounts = try credentials.readAccounts()
            signInProblem = nil
        } catch {
            signInProblem = AcornError.from(error)
            return
        }
        let activeId = UserDefaults.standard.string(forKey: "activeAccount")
        wasUsedBefore = activeId != nil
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
        store.ownerCheck = ownerCheck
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
        #if os(macOS)
        panelFits = false
        #endif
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
        panel = nil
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
        s.onAddresses = { [weak self] in self?.keep($0, of: account.id) }
        if let make = makeComputerExecutor { s.computerExecutor = make(s) }
        s.appleHost = appleData
        s.ownerCheck = ownerCheck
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
        var account = ServerAccount(serverURL: server, token: response.token, deviceId: response.device.id, serverName: response.server.name)
        if let old = accounts.last(where: { $0.serverURL == server }) { account = await account.keepingAddresses(of: old, transport: transport) }
        let before = accounts.filter { $0.serverURL == server }
        try save(accounts.filter { $0.serverURL != server } + [account])
        // What was written and recorded for this server is still to be sent.
        if let store, before.contains(where: { $0.id == store.account.id }) {
            store.stop()
            self.store = nil // stopped again later, it would write its drafts to the old place
        }
        for old in before {
            SnapshotCache.move(from: old, to: account)
            recordings.hand(from: old.id, to: account.id)
        }
        activate(account)
        store?.take(rights: response.device.rights)
        return response
    }

    /// The list changes only when the keychain has it: else a server that
    /// looks forgotten is back at the next start.
    private func save(_ list: [ServerAccount]) throws {
        try credentials.saveAccounts(list)
        accounts = list
    }

    private func keep(_ addresses: ServerAddresses, of id: String) {
        guard let i = accounts.firstIndex(where: { $0.id == id }) else { return }
        accounts[i].addresses = addresses
        try? credentials.saveAccounts(accounts)
    }

    /// Forgets a server on this device.
    public func signOut(_ account: ServerAccount) throws {
        if isDemo { leaveDemo(); return }
        try save(accounts.filter { $0.id != account.id })
        let isActive = store?.account.id == account.id
        // First: it writes its drafts when it stops.
        if isActive { store?.stop() }
        SnapshotCache.remove(for: account)
        ServerRoute.forgetLast(of: account)
        if isActive {
            store = nil
            if let next = accounts.first { activate(next) } else {
                forgetPlaces()
                onboarding = OnboardingModel()
                isOnboarding = true
            }
        }
    }

    /// Nothing of the server that is left is open, can be gone back to, or
    /// waits to open. A new field for such a thing belongs in here.
    func forgetPlaces() {
        meetingPlayer.stop()
        selection = .inbox
        history = NavHistory()
        panel = nil
        pageReturn = nil
        jumpTarget = nil
        filesTarget = nil
        meetingTarget = nil
        settingsTarget = nil
        memoryQuery = nil
        // Sheets
        botSettings = nil
        showsNewBot = false
        showsNewGroup = false
        editGroup = nil
        routineSheet = nil
        meetingSheet = nil
        snoozing = nil
        duplicatingBot = nil
        sharingBot = nil
        importingBot = nil
        exportingChat = nil
        namingSection = nil
        renamingChat = nil
        confirmingDelete = nil
        showsBrainPickerFor = nil
        shownSkill = nil
        addsMailAccount = false
        addsConnection = false
        showsShortcuts = false
        showsCommandPalette = false
        paletteMessagesOnly = false
        // The message field, and what is shown for a moment
        composerStart = nil
        composerQuote = nil
        composerTypeAhead = ""
        undo = nil
        notice = nil
        // iPhone and iPad
        phonePage = nil
        phoneMeeting = nil
        phonePath = []
        phoneTab = .bots
        phoneSettingsPath = []
        phoneLibraryPath = NavigationPath()
        #if os(iOS)
        showsPadSettings = false
        botSettingsAfterPadSettings = nil
        #endif
    }

    /// The demo's store, or none (see `startDemo`).
    func show(demo: AcornStore?) { store = demo }

    public func saveCache() {
        guard let store, !isDemo else { return }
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
        if BotFile.fits(url) {
            uncover()
            // Only a look: nothing is added before the user says so.
            importingBot = BotFilePick(url: url)
            return
        }
        guard let link = DeepLink(url: url) else { return }
        switch link {
        case .pair, .oauthDone: break
        default:
            uncover()
            botSettings = nil // saves by itself
        }
        switch link {
        case .pair(let server, let code):
            leaveDemo()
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
            if let a = store?.pendingApprovals.first(where: { $0.id == id }), store?.bot(a.botId) != nil {
                open(approval: a)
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
        selection = .library(.routines)
        phoneTab = .library
        #if os(iOS)
        phoneLibraryPath = NavigationPath([LibraryPage.routines])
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
        if let root = source.fileRoot { showFiles(in: root, path: source.folder) }
    }

    /// Opens a folder on the Files page.
    func showFiles(in root: FileRoot, path: String = "/") {
        filesTarget = FilesTarget(root: root, path: path)
        #if os(macOS)
        selection = .library(.files)
        #endif
    }

    public func open(bot id: String, item: String? = nil) { open(.bot(id), chat: id, item: item) }
    public func open(group id: String, item: String? = nil) { open(.group(id), chat: id, item: item) }

    /// Opens a bot's or a group's thread by id.
    func open(chat id: String, item: String? = nil) {
        if store?.group(id) != nil { open(group: id, item: item) } else { open(bot: id, item: item) }
    }

    private func open(_ place: SidebarItem, chat id: String, item: String?) {
        if handsOver(id) { parent?.open(place, chat: id, item: item); parent?.showMainWindow?(); return }
        uncover()
        selection = place
        phoneTab = .bots
        phonePath = [.chat(id)]
        guard let item, let store else { return }
        // A clicked notification: scroll to the item once the thread shows it.
        let chat = store.chat(id)
        let seq = chat.flatMap { store.thread(for: $0).item(item)?.seq } ?? 0
        if seq == 0 { locate(item, openedChat: chat?.id ?? id) } else { jumpTarget = JumpTarget(botId: chat?.id ?? id, itemId: item, seq: seq) }
    }

    /// Opens a background task: beside its chat on the Mac (or beside the
    /// list of tasks when that is open), pushed on the iPhone.
    public func open(task: BotTask, item: String? = nil) {
        uncover()
        let chat = task.groupId ?? task.botId
        if isWide, selection != .library(.tasks) {
            let there: SidebarItem = task.groupId != nil ? .group(chat) : .bot(chat)
            if selection != there { selection = there }
        }
        if isWide { panel = .task(task.id) }
        #if os(iOS)
        if isWide {} else if phoneTab == .library {
            phoneLibraryPath.append(TaskRoute(id: task.id))
        } else if phonePath.last != .task(task.id) {
            phoneTab = .bots
            phonePath = [.chat(chat), .task(task.id)]
        }
        #endif
        if let item {
            jumpTarget = JumpTarget(botId: task.id, itemId: item, seq: store.flatMap { $0.thread(for: $0.standIn(for: task)).item(item)?.seq } ?? 0)
        }
    }

    /// Opens the chat at the card of the task's batch.
    public func showInChat(_ task: BotTask) {
        open(chat: task.groupId ?? task.botId, item: task.cardItemId.isEmpty ? nil : task.cardItemId)
    }

    /// Deletes a task and leaves its view.
    public func delete(task: BotTask) {
        if panel == .task(task.id) { panel = nil }
        phonePath.removeAll { $0 == .task(task.id) }
        store?.attempt { try await $0.deleteTask(task.id) }
    }

    /// Opens the thread where an approval waits, at its card.
    public func open(approval a: ApprovalRequest) { open(thread: a.threadId, of: a.botId, item: a.itemId) }

    /// Opens the thread of something that was decided without a person, at its card when it has one.
    public func open(decision d: AutoDecision) { open(thread: d.threadId, of: d.botId, item: d.itemId) }

    /// A task's thread, a group's or the bot's own.
    private func open(thread: String, of botId: String, item: String?) {
        if let t = store?.task(threadId: thread) { open(task: t, item: item) }
        else { open(chat: store?.group(threadId: thread)?.id ?? botId, item: item) }
    }

    /// The group list changed: an open group that is gone (deleted here or
    /// elsewhere) leaves the window on the Inbox.
    public func groupsChanged(to ids: [String]) {
        leaveGoneChats()
        if case .group(let id)? = selection, !ids.contains(id) { selection = .inbox }
    }

    /// The bot list changed. When the open bot is gone (deleted here, on
    /// another device or by a manager bot), the window moves to the bot that
    /// took its place in the list, or to the Inbox, instead of an empty page.
    public func botsChanged(from old: [String], to new: [String]) {
        leaveGoneChats()
        guard case .bot(let id)? = selection, !new.contains(id) else { return }
        if let i = old.firstIndex(of: id),
           let next = old[(i + 1)...].first(where: new.contains) ?? old[..<i].last(where: new.contains) {
            selection = .bot(next)
        } else {
            selection = .inbox
        }
    }

    private func leaveGoneChats() {
        phonePath.removeAll { route in
            switch route {
            case .chat(let id): store?.chat(id) == nil
            case .task(let id): store?.task(id) == nil
            }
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

    /// The same server with a new sign-in: unsent messages and drafts go along.
    static func move(from old: ServerAccount, to new: ServerAccount) {
        guard old.id != new.id else { return }
        if let from = outboxDirectory(for: old)?.deletingLastPathComponent(), let to = outboxDirectory(for: new)?.deletingLastPathComponent() {
            try? FileManager.default.moveItem(at: from, to: to)
            // Not moved: better a folder too many than a lost message.
            if FileManager.default.fileExists(atPath: from.path) { return }
        }
        remove(for: old)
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
    /// app when AcornComputer is linked.
    @Entry public var computerSettingsView: (() -> AnyView)? = nil
}
