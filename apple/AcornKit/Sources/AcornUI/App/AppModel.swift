import SwiftUI
#if canImport(UIKit)
import UIKit
#endif

public enum SidebarItem: Hashable, Sendable {
    case inbox
    case bot(String)
    case group(String)
    case library(LibraryPage)
    case page(String)
    case meeting(String)
}

public enum ChatRoute: Hashable, Sendable {
    case chat(String), task(String)

    var id: String {
        switch self {
        case .chat(let id), .task(let id): id
        }
    }
}

public struct FilesTarget: Hashable, Sendable, Identifiable {
    public var id: UUID { token }
    public var root: FileRoot
    public var path: String
    public var open: FileEntry?
    public var token = UUID()
    public init(root: FileRoot, path: String, open: FileEntry? = nil) {
        self.root = root
        self.path = path
        self.open = open
    }
}

@MainActor
@Observable
public final class AppModel {
    public let credentials: any CredentialStore
    @ObservationIgnored let transport: any HTTPTransport

    public private(set) var accounts: [ServerAccount] = []
    public private(set) var signInProblem: AcornError?
    public private(set) var store: AcornStore? {
        didSet { if store !== oldValue { endCall() } }
    }

    public var isOnboarding = false {
        didSet { if oldValue, !isOnboarding, !isDemo { notifier?.askOnce() } }
    }
    public var onboarding = OnboardingModel()

    public var selection: SidebarItem? = .inbox {
        didSet { selectionChanged(from: oldValue) }
    }
    var history = NavHistory()
    public var chatPrefs = ChatListPrefs.load() {
        didSet {
            guard chatPrefs != oldValue else { return }
            if !isDemo { chatPrefs.save() }
            if layoutUnderPointer != nil { pointerOverSidebar(false); pointerOverSidebar(true) }
        }
    }
    public var libraryPrefs = LibraryPrefs.load() {
        didSet { if libraryPrefs != oldValue, !isDemo { libraryPrefs.save() } }
    }
    var library: LibraryPrefs {
        var p = libraryPrefs
        p.hidden = Set(LibraryPage.allCases.filter { store?.shows($0) == false })
        return p
    }
    var heldLayout: ChatLayout?
    var layoutUnderPointer: ChatLayout?
    public var showsChatNumbers = false
    public var renamingChat: String?
    public var snoozing: SnoozeTarget?
    public var duplicatingBot: BotRef?
    public var sharingBot: BotRef?
    public var importingBot: BotFilePick?
    public var exportingChat: ChatEntry?
    public var namingSection: SectionNaming?
    public var confirmingDelete: ChatEntry?
    public var undo: UndoOffer?
    @ObservationIgnored var undoHosts: Set<UUID> = []
    @ObservationIgnored public private(set) weak var parent: AppModel?
    public private(set) var windowChat: String?
    @ObservationIgnored public var openChatWindow: ((String) -> Void)?
    @ObservationIgnored public var openPageWindow: ((String) -> Void)?
    @ObservationIgnored public var showMainWindow: (() -> Void)?
    var root: AppModel { parent ?? self }
    public var showsInspector = true
    public var floatsDetails = false
    public var floatsSidebar = false
    public var panel: PanelContent?
    let approvalKeys = ApprovalKeyring()
    public var openTask: String? { if case .task(let id)? = panel { id } else { nil } }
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
    public var showsNewGroup = false
    public var editGroup: GroupEditRequest?
    public var routineSheet: RoutineSheet?
    public var showsBrainPickerFor: String?
    public var composerFocusToken = 0
    public var composerTypeAhead = ""
    public var composerAttachToken = 0
    public var composerVoiceToken = 0
    var composerStart: ComposerStart?
    var composerQuote: ComposerQuote?
    @ObservationIgnored var composerHasDraft: (() -> Bool)?
    #if os(macOS)
    public var composerCaptureToken = 0
    var composerCaptureKind: ScreenGrab.Kind = .window
    @ObservationIgnored var composerEscape: (() -> Bool)?
    @ObservationIgnored public var botUsingThisMac: (() -> String?)?
    @ObservationIgnored var composerSendFromComment: (() -> Bool)?
    #endif
    public var composerDictateToken = 0
    public var showsShortcuts = false
    public var showsFeedback = false
    public var showsWhatsNew = false
    @ObservationIgnored var wasUsedBefore = false
    @ObservationIgnored var demoRecorder: (any MeetingRecording)?
    var feedbackDraft = FeedbackDraft()
    #if os(macOS)
    var feedbackWindow: Data?
    #endif
    public var findToken = 0
    public var findNextToken = 0
    public var findPreviousToken = 0
    public var questionToken = 0
    public var questionStep = -1
    public var replyToken = 0
    public var editQueuedToken = 0
    public var paletteMessagesOnly = false
    var shownSkill: SkillRef?
    var memoryQuery: String?
    public var jumpTarget: JumpTarget?
    public var sidebarToggleToken = 0
    var showsSidebar = true
    @ObservationIgnored public var openSettingsWindow: (() -> Void)?
    public var settingsTarget: SettingsTarget?
    public var settingsToken = 0
    public var addsMailAccount = false
    public var addsConnection = false
    public var notice: Notice?
    @ObservationIgnored public var notifier: LocalNotifier? {
        didSet { if let store { notifier?.attach(store) } }
    }
    public var system: SystemHub?
    public var isLocked: Bool { root.system?.lock.isLocked == true }
    public var pageReturn: SidebarItem?
    public var phonePage: String?
    public var phoneMeeting: String?
    public var meetingTarget: MeetingTarget?
    public var meetingSheet: MeetingSheet?
    var meetingFindToken = 0
    public let recordings: RecordingDesk
    #if os(macOS)
    public internal(set) var calls = CallDesk()
    #endif
    @ObservationIgnored let meetingPlayer: MeetingPlayer
    public var filesTarget: FilesTarget?
    #if os(macOS)
    public let isWide = true
    public internal(set) var panelFits = true
    #else
    public internal(set) var isWide = false
    public internal(set) var panelFits = false
    var showsPadSettings = false
    @ObservationIgnored var botSettingsAfterPadSettings: BotSettingsRequest?
    var menuState: MenuState?
    var phoneLibraryPage: SidebarItem?
    var infoToken = 0
    #endif
    public var filesSearchToken = 0
    public var phonePath: [ChatRoute] = []
    public var phoneTab: PhoneTab = .bots
    public var phoneSettingsPath: [SettingsSection] = []
    public var phoneLibraryPath = NavigationPath()
    public var botListOnScreen = true

    @ObservationIgnored public var makeComputerExecutor: ((AcornStore) -> (any ComputerExecutor)?)? {
        didSet { if let store { store.computerExecutor = makeComputerExecutor?(store) } }
    }

    @ObservationIgnored public var appleData: (any AppleDataHost)? { didSet { store?.appleHost = appleData } }

    public enum PhoneTab: Hashable, Sendable { case bots, inbox, library, settings }

    public struct GroupEditRequest: Identifiable, Hashable, Sendable {
        public var groupId: String
        public var id: String { groupId }
        public init(groupId: String) { self.groupId = groupId }
    }

    public struct JumpTarget: Hashable, Sendable {
        public var botId: String
        public var itemId: String
        public var seq: Int
        public var query: String?
        public var token = UUID()
        public init(botId: String, itemId: String, seq: Int, query: String? = nil) {
            self.botId = botId
            self.itemId = itemId
            self.seq = seq
            self.query = query
        }
    }

    public func open(hit: SearchHit, query: String?) {
        jumpTarget = JumpTarget(botId: hit.groupId ?? hit.botId, itemId: hit.itemId, seq: hit.seq, query: query)
        if let groupId = hit.groupId { open(group: groupId) } else { open(bot: hit.botId) }
    }

    func uncover() {
        if case .detail? = routineSheet { routineSheet = nil }
        #if os(iOS)
        phonePage = nil
        phoneMeeting = nil
        filesTarget = nil
        #endif
    }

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
        readSignIn()
    }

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

    func adoptWindowChat() { selection = store?.chat(windowChat)?.sidebarItem }

    private func selectionChanged(from old: SidebarItem?) {
        guard selection != old else { return }
        if let windowChat {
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

    public func pair(server: URL, code: String) async throws -> PairResponse {
        let api = APIClient(baseURL: server, transport: transport)
        let response = try await api.pair(PairRequest(code: code, deviceName: Self.deviceName, platform: .current))
        var account = ServerAccount(serverURL: server, token: response.token, deviceId: response.device.id, serverName: response.server.name)
        if let old = accounts.last(where: { $0.serverURL == server }) { account = await account.keepingAddresses(of: old, transport: transport) }
        let before = accounts.filter { $0.serverURL == server }
        try save(accounts.filter { $0.serverURL != server } + [account])
        if before.contains(where: { $0.id == store?.account.id }) { retireStore() }
        for old in before {
            SnapshotCache.move(from: old, to: account)
            recordings.hand(from: old.id, to: account.id)
        }
        activate(account)
        store?.take(rights: response.device.rights)
        return response
    }

    private func retireStore() {
        store?.stop()
        store = nil
    }

    private func save(_ list: [ServerAccount]) throws {
        try credentials.saveAccounts(list)
        accounts = list
    }

    private func keep(_ addresses: ServerAddresses, of id: String) {
        guard let i = accounts.firstIndex(where: { $0.id == id }) else { return }
        accounts[i].addresses = addresses
        try? credentials.saveAccounts(accounts)
    }

    public func signOut(_ account: ServerAccount) throws {
        if isDemo { leaveDemo(); return }
        try save(accounts.filter { $0.id != account.id })
        let isActive = store?.account.id == account.id
        if isActive { retireStore() }
        SnapshotCache.remove(for: account)
        ServerRoute.forgetLast(of: account)
        if isActive {
            if let next = accounts.first { activate(next) } else {
                forgetPlaces()
                onboarding = OnboardingModel()
                isOnboarding = true
            }
        }
    }

    func forgetPlaces() {
        meetingPlayer.stop()
        selection = .inbox
        history = NavHistory()
        panel = nil
        floatsDetails = false
        floatsSidebar = false
        pageReturn = nil
        jumpTarget = nil
        filesTarget = nil
        meetingTarget = nil
        settingsTarget = nil
        memoryQuery = nil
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
        composerStart = nil
        composerQuote = nil
        composerTypeAhead = ""
        undo = nil
        notice = nil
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

    public func handle(url: URL) {
        if BotFile.fits(url) {
            uncover()
            importingBot = BotFilePick(url: url)
            return
        }
        guard let link = DeepLink(url: url) else { return }
        switch link {
        case .pair, .oauthDone: break
        default:
            uncover()
            botSettings = nil
        }
        switch link {
        case .pair(let server, let code):
            leaveDemo()
            onboarding = OnboardingModel()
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

    public func open(page id: String) {
        #if os(macOS)
        rememberReturn()
        selection = .page(id)
        #else
        uncover()
        phonePage = id
        #endif
    }

    public func showInFiles(_ source: FileSource) {
        if let root = source.fileRoot { showFiles(in: root, path: source.folder) }
    }

    func showFiles(in root: FileRoot, path: String = "/") {
        filesTarget = FilesTarget(root: root, path: path)
        #if os(macOS)
        selection = .library(.files)
        #endif
    }

    public func open(bot id: String, item: String? = nil) { open(.bot(id), chat: id, item: item) }
    public func open(group id: String, item: String? = nil) { open(.group(id), chat: id, item: item) }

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
        let chat = store.chat(id)
        let seq = chat.flatMap { store.thread(for: $0).item(item)?.seq } ?? 0
        if seq == 0 { locate(item, openedChat: chat?.id ?? id) } else { jumpTarget = JumpTarget(botId: chat?.id ?? id, itemId: item, seq: seq) }
    }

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

    public func showInChat(_ task: BotTask) {
        open(chat: task.groupId ?? task.botId, item: task.cardItemId.isEmpty ? nil : task.cardItemId)
    }

    public func delete(task: BotTask) {
        if panel == .task(task.id) { panel = nil }
        phonePath.removeAll { $0 == .task(task.id) }
        store?.attempt { try await $0.deleteTask(task.id) }
    }

    public func open(approval a: ApprovalRequest) { open(thread: a.threadId, of: a.botId, item: a.itemId) }

    public func open(decision d: AutoDecision) { open(thread: d.threadId, of: d.botId, item: d.itemId) }

    private func open(thread: String, of botId: String, item: String?) {
        if let t = store?.task(threadId: thread) { open(task: t, item: item) }
        else { open(chat: store?.group(threadId: thread)?.id ?? botId, item: item) }
    }

    public func groupsChanged(to ids: [String]) {
        leaveGoneChats()
        if case .group(let id)? = selection, !ids.contains(id) { selection = .inbox }
    }

    public func botsChanged(from old: [String], to new: [String]) {
        leaveGoneChats()
        if let id = botOnCall?.id, !new.contains(id) { endCall() }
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

    public var botOnCall: Bot? {
        #if os(macOS)
        root.calls.current?.bot
        #else
        nil
        #endif
    }

    var hasLiveCall: Bool {
        #if os(macOS)
        root.calls.current?.hasStopped == false
        #else
        false
        #endif
    }

    func showsCall(with botId: String) -> Bool {
        #if os(macOS)
        root.calls.isOnScreen(with: botId)
        #else
        false
        #endif
    }

    func showCall() {
        #if os(macOS)
        root.calls.show()
        #endif
    }

    func endCall() {
        #if os(macOS)
        if parent == nil { calls.end() }
        #endif
    }

    #if os(macOS)
    func muteCallForOtherSound() {
        guard let bot = botOnCall, calls.muteForOtherSound() else { return }
        notice = Notice(text: String(localized: "Muted your call with \(bot.name)"), symbol: "mic.slash.fill")
    }
    #endif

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

enum SnapshotCache {
    static func url(for account: ServerAccount) -> URL? {
        let dir = UserFolders.support.appendingPathComponent("Acorn/Cache")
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

    static func threadsDirectory(for account: ServerAccount) -> URL? {
        url(for: account).map { $0.deletingPathExtension().appendingPathExtension("threads") }
    }

    static func outboxDirectory(for account: ServerAccount) -> URL? {
        url(for: account).map { $0.deletingPathExtension().appendingPathExtension("unsent").appendingPathComponent(Outbox.folderName) }
    }

    static func move(from old: ServerAccount, to new: ServerAccount) {
        guard old.id != new.id else { return }
        if let from = outboxDirectory(for: old)?.deletingLastPathComponent(), let to = outboxDirectory(for: new)?.deletingLastPathComponent() {
            try? FileManager.default.moveItem(at: from, to: to)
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

public struct VoiceModeContext {
    public var store: AcornStore
    public var bot: Bot
    public var thread: ThreadStore
    public var attach: (any LiveVoice) -> Void = { _ in }
    public var dismiss: () -> Void
}

@MainActor
public protocol LiveVoice: AnyObject {
    var isMuted: Bool { get set }
    var hasStopped: Bool { get }
    func stop()
}

extension EnvironmentValues {
    @Entry public var voiceModeView: ((VoiceModeContext) -> AnyView)? = nil

    @Entry public var computerSettingsView: (() -> AnyView)? = nil
}
