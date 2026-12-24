import Foundation
import Observation

/// The live state of one Acorn server: REST snapshots kept current by the
/// WebSocket. Views read from here; actions go through here.
@MainActor
@Observable
public final class AcornStore {
    public let account: ServerAccount
    public let api: APIClient

    // MARK: State

    public private(set) var serverInfo: ServerInfo?
    public private(set) var deviceId: String
    public private(set) var bots: [Bot] = []
    /// Group chats (several bots in one thread), most recently active first.
    public private(set) var groups: [BotGroup] = []
    public private(set) var approvals: [ApprovalRequest] = []
    public private(set) var notifications: [AcornNotification] = []
    /// How the user arranged the list of bots: pins, sections, hidden, muted.
    public internal(set) var chatList = ChatList()
    /// False on a server older than the arranged list, undo and restore.
    public internal(set) var supportsChatList = false
    /// Deleted things that can come back (Settings › Deleted); nil until read.
    public internal(set) var deletedThings: [DeletedThing]?
    /// Goes up when a memory came back, so an open memory list reads again.
    public internal(set) var memoriesTick = 0
    /// Backups, their schedule and the disk; nil until a screen asked for them.
    public internal(set) var backups: BackupOverview?
    /// The server's disk, from its last word about it.
    public internal(set) var disk: ServerDisk?
    @ObservationIgnored var restoreId: String??
    /// The last change of who may use what; the next one waits for it.
    @ObservationIgnored var accessChange: Task<Void, any Error>?
    @ObservationIgnored var backupsReader: Task<Void, Never>?
    public private(set) var routines: [Routine] = []
    /// Run history by routine id, newest first. Missing = not loaded yet.
    public private(set) var routineRuns: [String: [RoutineRun]] = [:]
    /// The apps whose events start routines, with the connected accounts;
    /// nil until a screen asked for them.
    public private(set) var eventCatalog: EventCatalog?
    /// Background tasks of all bots, newest first: the open ones and the
    /// latest that ended. Older ones come in with `loadBatch`.
    public private(set) var tasks: [BotTask] = []
    /// False when the server is older than background tasks.
    public private(set) var tasksSupported = true
    /// Tasks deleted since the app started.
    public private(set) var deletedTasks: Set<String> = []
    /// The side chat of each bot that has one, by bot id.
    public internal(set) var sides: [String: SideChat] = [:]
    /// Settings for turns that fail; nil until read, or on an older server.
    public internal(set) var turnSettings: TurnSettings?
    /// Which features are turned off; nil until read, or on an older server.
    var featureStates: FeatureStates?
    public private(set) var agents: [AgentInfo] = []
    public private(set) var providers: [ProviderInfo] = []
    public private(set) var brains = BrainCatalog()
    /// Nil until it is read, and on a server that cannot update agents.
    public private(set) var agentSettings: AgentSettings?
    public private(set) var templates: [BotTemplate] = []
    public private(set) var connections: [Connection] = []
    public private(set) var catalog: [ConnectionTemplate] = []
    public private(set) var channels: [Channel] = []
    /// The server answered 404 for /api/channels: it is older than channels.
    public private(set) var channelsUnsupported = false
    public private(set) var secrets: [Secret] = []
    public private(set) var rules: [ApprovalRule] = []
    public private(set) var devices: [Device] = []
    public private(set) var loginFlows: [String: LoginFlow] = [:]
    /// Installed skills (`$name`), by name.
    public private(set) var skills: [Skill] = []
    /// Plan limits and API key balances (`GET /api/usage/limits`); nil until read.
    public private(set) var usageLimits: [ProviderLimits]?
    /// Goes up when a turn ends, so an open usage page can read again.
    public private(set) var usageTick = 0
    /// The pages of all bots, newest change first, without their content.
    public private(set) var pages: [Page] = []
    /// Pages deleted since the app started (their cards show "Deleted").
    public private(set) var deletedPages: Set<String> = []
    /// The slash commands of each bot's agent, by bot id. Missing = not loaded yet.
    public private(set) var agentCommands: [String: [AgentCommand]] = [:]

    public private(set) var streamState: StreamState = .idle
    /// The bots are known: from the server, or kept from the last time.
    public private(set) var hasLoaded = false
    /// The last try to load the lists failed; the next connection loads them.
    @ObservationIgnored private var needsRefresh = false
    /// The lists were loaded again (the app keeps them for the next start).
    @ObservationIgnored public var onRefreshed: (() -> Void)?
    public private(set) var isRefreshing = false
    /// The last error from a background action, for a transient banner.
    public var lastError: AcornError?
    /// Set when the server refused this device's token.
    public private(set) var isUnauthorized = false

    // MARK: Client computer

    /// Set by the AcornComputer module when this Mac can serve bots.
    @ObservationIgnored public var computerExecutor: (any ComputerExecutor)?
    /// Whether the user allows bots to use this device.
    public private(set) var computerCapabilities: ComputerCapabilities?
    /// Requests running now (drives the "bot is using your Mac" overlay).
    public private(set) var activeComputerRequests: [ActiveComputerRequest] = []
    @ObservationIgnored private var computerTasks: [String: Task<Void, Never>] = [:]

    // MARK: Apple data

    /// Holds this device's calendar, contacts, … for bots (AcornApple).
    @ObservationIgnored public var appleHost: (any AppleDataHost)? { didSet { connectAppleHost() } }
    /// Which device offers what, and which bot may use it. Nil: not loaded, or an older server.
    public internal(set) var apple: AppleOverview?
    /// The user's mail accounts; nil until a page asked for them.
    public internal(set) var mail: MailOverview?
    /// Bots as chief of staff, by bot; only those a view asked for.
    public internal(set) var chiefs: [String: ChiefPage] = [:]
    @ObservationIgnored private var appleTasks: [String: Task<Void, Never>] = [:]

    // MARK: Private

    @ObservationIgnored private var stream: EventStream?
    @ObservationIgnored private var zoneObserver: NSObjectProtocol?
    @ObservationIgnored private var reportedZone: String?
    @ObservationIgnored private var threads: [String: ThreadStore] = [:]
    /// Where the newest page of each thread is kept between launches, so a
    /// thread opens with its messages instead of placeholders. Nil: no cache.
    @ObservationIgnored public var threadCacheDirectory: URL?
    /// Where unsent messages and the drafts of the message fields are kept. Nil: only in memory.
    /// Set it before `start()`.
    @ObservationIgnored public var outboxDirectory: URL?
    /// Messages this device has not handed to the server yet.
    @ObservationIgnored public private(set) lazy var outbox = Outbox(store: self, directory: outboxDirectory)
    /// What stands in the message fields.
    @ObservationIgnored private(set) lazy var openDrafts = OpenDrafts(url: outboxDirectory?.appendingPathComponent("drafts.json"))
    /// Calls Acorn recorded, joins or will join.
    @ObservationIgnored public private(set) lazy var meetings = MeetingStore(api: api, directory: threadCacheDirectory?.appendingPathComponent("meetings"))
    @ObservationIgnored private var eventListeners: [UUID: (ServerEvent) -> Void] = [:]
    @ObservationIgnored private var liveEventListeners: [UUID: (ServerEvent, Bool) -> Void] = [:]
    @ObservationIgnored private var fileIndex: [String: (at: Date, entries: [FileEntry])] = [:]

    public init(account: ServerAccount, transport: any HTTPTransport = URLSessionTransport()) {
        self.account = account
        self.deviceId = account.deviceId
        self.api = APIClient(baseURL: account.serverURL, token: account.token, transport: transport)
        featureStates = Self.keptFeatures(account.id)
    }

    // MARK: Lifecycle

    /// Loads everything and opens the live connection.
    public func start() {
        guard stream == nil else { return }
        let s = EventStream(api: api)
        s.onEvent = { [weak self] env in self?.apply(env.event, replayed: env.replayed) }
        s.onStateChange = { [weak self] state in
            self?.streamState = state
            if state == .unauthorized { self?.isUnauthorized = true }
            if state == .connected { self?.outbox.wake() }
        }
        s.onConnected = { [weak self] isReconnect in
            guard let self else { return }
            self.sendAppleReport()
            if isReconnect || self.needsRefresh { Task { await self.resync() } }
        }
        stream = s
        outbox.removeLeftovers(keep: Array(openDrafts.drafts.values))
        s.start()
        Task {
            await refreshAll()
            // The server came just after the lists were asked for.
            if needsRefresh, streamState == .connected { await resync() }
        }
        reportTimeZone()
        zoneObserver = NotificationCenter.default.addObserver(forName: .NSSystemTimeZoneDidChange, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { self?.reportTimeZone() }
        }
    }

    /// Tells the server which time zone the user is in, so that "at 9" in a
    /// message or a routine means 9 where they are. Sent at start and when
    /// the device changes zone (a trip, daylight saving rules).
    private func reportTimeZone() {
        let zone = TimeZone.current.identifier
        guard zone != reportedZone else { return }
        Task {
            do {
                try await api.updateThisDevice(DevicePatch(timezone: zone))
                reportedZone = zone
            } catch {
                // An older server does not know the field; bots then use UTC.
            }
        }
    }

    /// Writes the drafts of the message fields to disk now (before the app quits on its own).
    public func saveDrafts() { openDrafts.save() }

    /// Puts a draft back into a thread's message field, below what stands
    /// there: a message that could not go out, for the user to send again.
    public func returnDraft(_ draft: MessageDraft, thread threadId: String) {
        openDrafts.add(draft, thread: threadId)
        returnedDrafts += 1
    }

    /// Counts `returnDraft`: an open message field takes its thread's draft again.
    public private(set) var returnedDrafts = 0

    public func stop() {
        if let zoneObserver { NotificationCenter.default.removeObserver(zoneObserver) }
        zoneObserver = nil
        outbox.stop()
        saveDrafts()
        stream?.stop()
        stream = nil
        for t in computerTasks.values { t.cancel() }
        computerTasks = [:]
        for t in appleTasks.values { t.cancel() }
        appleTasks = [:]
    }

    public func reconnectNow() { stream?.reconnectNow() }

    /// Loads the main lists. Errors go to `lastError`.
    public func refreshAll() async {
        isRefreshing = true
        defer { isRefreshing = false }
        async let info = try? api.info()
        async let botList = capture { try await self.api.bots() }
        async let approvalList = try? api.approvals(state: "pending")
        async let notes = try? api.notifications()
        async let routineList = try? api.routines()
        async let catalog = try? api.brains()
        async let skillList = try? api.skills()
        async let groupList = try? api.groups()
        async let pageList = try? api.pages()
        async let arranged: Void = refreshChatList()
        async let taskList: Void = refreshTasks()
        async let appleData = try? api.apple()
        async let turns: Void = loadTurnSettings()
        async let features: Void = loadFeatures()
        if let info = await info { serverInfo = info }
        // Before the lists: they must not show what is off.
        await features
        let list = await botList
        needsRefresh = list == nil
        if let list {
            bots = list.sorted { $0.sortDate > $1.sortDate }
            hasLoaded = true
        }
        if let list = await approvalList { approvals = list.sorted { $0.createdAt > $1.createdAt } }
        if let list = await notes { notifications = list.sorted { $0.sortDate > $1.sortDate } }
        if let list = await routineList { routines = list }
        if let c = await catalog { brains = c }
        if let list = await skillList { skills = list.sorted { $0.name.localizedStandardCompare($1.name) == .orderedAscending } }
        if let list = await groupList { groups = list.sorted { $0.sortDate > $1.sortDate } }
        if let list = await pageList { pages = list.sorted { $0.updatedAt > $1.updatedAt } }
        await arranged
        await adoptLocalMutes()
        await taskList
        await turns
        if let o = await appleData { apple = o }
        if !needsRefresh { onRefreshed?() }
    }

    func capture<T>(_ work: () async throws -> T) async -> T? {
        do { return try await work() } catch {
            report(error)
            return nil
        }
    }

    /// After a reconnect or `resync`: reload lists and catch up open threads.
    public func resync() async {
        await refreshAll()
        if mail != nil { try? await refreshMail() }
        for bot in chiefs.keys { try? await refreshChief(bot) }
        for botId in sides.keys { await loadSide(botId: botId) }
        for thread in threads.values { await thread.catchUp() }
        await meetings.resync()
    }

    public func report(_ error: any Error) {
        let e = AcornError.from(error)
        if e.code == "cancelled" { return }
        if e.isUnauthorized { isUnauthorized = true }
        lastError = e
    }

    /// The server put a backup back: what this app holds may be newer than
    /// what is true now. Everything is read again.
    func forgetForRestore() {
        deletedTasks = []
        deletedPages = []
        routineRuns = [:]
        agentCommands = [:]
        fileIndex = [:]
        loginFlows = [:]
        sides = [:]
        tasks = []
        memoriesTick += 1
        if let dir = threadCacheDirectory { try? FileManager.default.removeItem(at: dir) }
        for thread in threads.values { thread.forgetForRestore() }
        meetings.forgetForRestore()
        Task { await resync() }
    }

    // MARK: Lookups

    public func bot(_ id: String?) -> Bot? {
        guard let id else { return nil }
        return bots.first { $0.id == id || $0.handle == id }
    }

    public func thread(for bot: Bot) -> ThreadStore {
        if let t = threads[bot.threadId] { return t }
        // The stand-in for a side chat that has no thread yet.
        if let side = SideChat(draftThread: bot.threadId) { return thread(for: side) }
        let t = ThreadStore(threadId: bot.threadId, botId: bot.id, store: self)
        threads[bot.threadId] = t
        t.restoreCache()
        t.outboxChanged()
        return t
    }

    /// The thread of a side chat. Before the first question it is empty and
    /// not on the server yet (see `ThreadStore.send`).
    public func thread(for side: SideChat) -> ThreadStore {
        if let t = threads[side.threadId] { return t }
        let t = ThreadStore(threadId: side.threadId, botId: side.id, store: self, opensSideOf: side.isDraft ? side.botId : nil)
        threads[side.threadId] = t
        t.outboxChanged()
        return t
    }

    public func group(_ id: String?) -> BotGroup? {
        guard let id else { return nil }
        return groups.first { $0.id == id }
    }

    public func group(threadId: String) -> BotGroup? { groups.first { $0.threadId == threadId } }

    public func thread(for group: BotGroup) -> ThreadStore {
        if let t = threads[group.threadId] { return t }
        let t = ThreadStore(threadId: group.threadId, botId: group.id, store: self)
        threads[group.threadId] = t
        t.restoreCache()
        t.outboxChanged()
        return t
    }

    /// The thread when something showed it already.
    func threadIfOpen(_ threadId: String) -> ThreadStore? { threads[threadId] }

    /// The members of a group that still exist, in order (the lead first).
    public func members(of group: BotGroup) -> [Bot] { group.memberIds.compactMap { bot($0) } }

    /// The groups a bot is in.
    public func groups(of botId: String) -> [BotGroup] { groups.filter { $0.memberIds.contains(botId) } }

    /// The user marked this open thread unread; its badge shows although it is on screen.
    public func keepsUnread(thread id: String) -> Bool { threads[id]?.keepsUnread ?? false }

    /// Bots and groups in one list, most recently active first (D35).
    public var chats: [ChatEntry] {
        (bots.map(ChatEntry.bot) + groups.map(ChatEntry.group))
            .sorted { $0.sortDate > $1.sortDate }
    }

    /// Whether the bot or group that owns a thread works on something now.
    public func isBusy(ownerId: String) -> Bool {
        if let b = bot(ownerId) { return b.status.state.isBusy }
        if let g = group(ownerId) { return g.status.state.isBusy || g.status.queueLength > 0 }
        if let t = task(ownerId) { return t.state.isOpen }
        if let s = side(ownerId: ownerId) { return s.status.state.isBusy }
        return false
    }

    public var pendingApprovals: [ApprovalRequest] { approvals.filter { $0.state == .pending } }
    public var unreadNotifications: Int { inboxNotes.filter { !$0.read }.count }
    public var inboxCount: Int { pendingApprovals.count + unreadNotifications }
    public func routines(for botId: String) -> [Routine] { routines.filter { $0.botId == botId } }
    public func pendingApprovals(for botId: String) -> [ApprovalRequest] { pendingApprovals.filter { $0.botId == botId } }
    /// The pending approvals shown in one thread (a bot's own or a group's).
    public func pendingApprovals(thread threadId: String) -> [ApprovalRequest] { pendingApprovals.filter { $0.threadId == threadId } }

    public func agent(_ id: String?) -> AgentInfo? {
        guard let id else { return nil }
        return brains.agents.first { $0.id == id } ?? agents.first { $0.id == id }
    }

    public func provider(_ id: String?) -> ProviderInfo? {
        guard let id else { return nil }
        return brains.providers.first { $0.id == id } ?? providers.first { $0.id == id }
    }

    /// Models for the brain's agent or provider.
    public func models(for brain: Brain) -> [ModelInfo] {
        brain.kind == .acp ? agent(brain.agentId)?.models ?? [] : provider(brain.provider)?.models ?? []
    }

    /// "Claude Agent", "OpenAI" …
    public func sourceName(for brain: Brain) -> String {
        switch brain.kind {
        case .acp: return agent(brain.agentId)?.name ?? BrainNames.prettify(brain.agentId ?? "Agent")
        case .api: return provider(brain.provider)?.name ?? BrainNames.prettify(brain.provider ?? "API")
        case .unknown: return "Unknown brain"
        }
    }

    public func modelName(for brain: Brain) -> String? {
        guard let model = brain.model else { return nil }
        return models(for: brain).first { $0.id == model }?.name ?? BrainNames.prettify(model)
    }

    /// The model as a chip shows it, next to the logo: "Opus 5.5". An entry
    /// that only stands for another one ("Default (recommended)") shows that
    /// one, which agents name in the description.
    public func shortModelName(for brain: Brain) -> String? {
        modelName(for: brain).map { name in
            BrainNames.short(name, description: models(for: brain).first { $0.id == brain.model }?.description)
        }
    }

    /// Registers a closure for every live event (voice mode, overlays).
    public func addEventListener(_ listener: @escaping (ServerEvent) -> Void) -> UUID {
        let id = UUID()
        eventListeners[id] = listener
        return id
    }

    /// Like `addEventListener`, and also says whether the event is a replay
    /// after a reconnect (local notifications skip those).
    public func addLiveEventListener(_ listener: @escaping (_ event: ServerEvent, _ replayed: Bool) -> Void) -> UUID {
        let id = UUID()
        liveEventListeners[id] = listener
        return id
    }

    public func removeEventListener(_ id: UUID) {
        eventListeners[id] = nil
        liveEventListeners[id] = nil
    }

    // MARK: Events

    /// Applies one live event. Public so tests and caches can replay events.
    /// `replayed`: the event is a replay after a reconnect (see `EventEnvelope`).
    public func apply(_ event: ServerEvent, replayed: Bool = false) {
        switch event {
        case .hello(let h):
            deviceId = h.deviceId
            noticeRestore(h.restoreId)
        case .botUpdated(let bot):
            upsertBot(bot)
        case .botDeleted(let id):
            bots.removeAll { $0.id == id }
            sides[id] = nil
            tasks.removeAll { $0.botId == id }
        case .groupUpdated(let g):
            upsertGroup(g)
        case .groupDeleted(let id):
            groups.removeAll { $0.id == id }
            tasks.removeAll { $0.groupId == id }
        case .groupStatus(let s):
            if let i = groups.firstIndex(where: { $0.id == s.groupId }) { groups[i].status = s.status }
        case .botStatus(let s):
            if let i = bots.firstIndex(where: { $0.id == s.botId }) { bots[i].status = s.status }
        case .itemCreated(let item), .itemUpdated(let item):
            threads[item.threadId]?.apply(event)
            // Only news moves a bot up the list, as on the server: the steps
            // of a turn and a routine run that found nothing leave it where
            // it is. An update counts when it makes a newer item news (the
            // answer of a quiet run that did find something).
            if let i = bots.firstIndex(where: { $0.threadId == item.threadId }), Self.isNews(item) {
                var isNewer = true
                if case .itemUpdated = event { isNewer = item.createdAt > (bots[i].lastActivityAt ?? .distantPast) }
                if isNewer {
                    if let preview = Self.preview(for: item) { bots[i].lastItemPreview = preview }
                    bots[i].lastActivityAt = item.createdAt
                    sortBots()
                }
            } else if let i = groups.firstIndex(where: { $0.threadId == item.threadId }), Self.isNews(item) {
                var isNewer = true
                if case .itemUpdated = event { isNewer = item.createdAt > (groups[i].lastActivityAt ?? .distantPast) }
                if isNewer {
                    if let preview = Self.preview(for: item, inGroup: true) { groups[i].lastItemPreview = preview }
                    groups[i].lastActivityAt = item.createdAt
                    sortGroups()
                }
            }
        case .itemDelta(let d):
            threads[d.threadId]?.apply(event)
        case .approvalRequested(let a), .approvalResolved(let a):
            if let i = approvals.firstIndex(where: { $0.id == a.id }) { approvals[i] = a } else { approvals.insert(a, at: 0) }
            if a.state != .pending { approvals.removeAll { $0.id == a.id } }
            if let thread = threads[a.threadId] { thread.apply(event) }
        case .routineUpdated(let r):
            if let i = routines.firstIndex(where: { $0.id == r.id }) { routines[i] = r } else { routines.append(r) }
        case .routineDeleted(let id):
            routines.removeAll { $0.id == id }
            routineRuns[id] = nil
        case .routineRun(let run):
            mergeRun(run)
        case .taskUpdated(let t):
            upsertTask(t)
        case .taskDeleted(let id):
            dropTask(id)
        case .notification(let n):
            if let i = notifications.firstIndex(where: { $0.id == n.id }) { notifications[i] = n } else { notifications.insert(n, at: 0) }
        case .notificationUpdated(let n):
            replaceNotification(n)
        case .notificationDeleted(let id):
            notifications.removeAll { $0.id == id }
        case .chatListUpdated(let list):
            chatList = list
            supportsChatList = true
        case .deletedChanged:
            if deletedThings != nil { Task { await refreshDeleted() } }
            // A restored bot brings its background tasks back.
            if tasksSupported { Task { await refreshTasks() } }
        case .agentUpdated(let a):
            if let i = agents.firstIndex(where: { $0.id == a.id }) { agents[i] = a } else { agents.append(a) }
            if let i = brains.agents.firstIndex(where: { $0.id == a.id }) {
                if a.ready { brains.agents[i] = a } else { brains.agents.remove(at: i) }
            } else if a.ready {
                brains.agents.append(a)
            }
        case .favoriteModelsUpdated(let list):
            brains.favorites = list
        case .loginUpdated(let flow):
            loginFlows[flow.id] = flow
        case .connectionUpdated(let c):
            if let i = connections.firstIndex(where: { $0.id == c.id }) { connections[i] = c } else { connections.append(c) }
        case .channelUpdated(let c):
            upsertChannel(c)
        case .channelDeleted(let id):
            channels.removeAll { $0.id == id }
        case .botContext(let e):
            if let i = bots.firstIndex(where: { $0.id == e.botId }) { bots[i].context = e.context }
        case .sideUpdated(let e):
            setSide(e.side, botId: e.botId)
        case .skillsChanged(let e):
            if e.action == "deleted", let name = e.name { skills.removeAll { $0.name == name } }
            Task { await refreshSkills() }
        case .botCommands(let e):
            if let list = e.commands { agentCommands[e.botId] = list } else { Task { await loadCommands(botId: e.botId, force: true) } }
        case .computerRequest(let req):
            if req.action.hasPrefix("apple_") { handleAppleRequest(req) } else { handleComputerRequest(req) }
        case .computerCancel(let id):
            computerTasks[id]?.cancel()
            appleTasks[id]?.cancel()
        case .appleUpdated(let o):
            apple = o
        case .mailUpdated(let o):
            take(o)
        case .chiefUpdated(let bot):
            chiefChanged(bot)
        case .features(let s):
            take(s)
        case .backupsChanged:
            backupsChanged()
        case .serverDisk(let d):
            disk = d
            backups?.disk = d
        case .resync:
            Task { await resync() }
        case .usageLimits(let e):
            usageLimits = e.providers
        case .pageUpdated(let p):
            upsertPage(p)
        case .pageDeleted(let e):
            pages.removeAll { $0.id == e.id }
            deletedPages.insert(e.id)
        case .meetingUpdated, .meetingSegments, .meetingDeleted, .meetingSetup, .meetingsUpcoming:
            meetings.apply(event)
        case .turnCompleted:
            usageTick &+= 1
        case .turnStarted, .pong, .unknown, .pageData, .pageAction: // page data: see PageDataStore
            break
        }
        for listener in eventListeners.values { listener(event) }
        for listener in liveEventListeners.values { listener(event, replayed) }
    }

    /// Whether an item moves its bot to the top of the list (see `IsNews` on the server).
    static func isNews(_ item: Item) -> Bool {
        switch item.kind {
        case .userMessage, .botMessage, .approval, .error, .files, .signIn, .routineSuggestion: return true
        case .assistantMessage, .routineNotice: return item.data?["quiet"]?.boolValue != true
        // Its notes are ready, or it failed.
        case .meeting:
            guard case .meeting(let d) = item.payload else { return false }
            return d.state == .failed || (d.state == .done && d.summary?.isEmpty == false)
        default: return false
        }
    }

    /// The list preview for an item. In a group the bot's name leads, as on the server.
    static func preview(for item: Item, inGroup: Bool = false) -> String? {
        switch item.kind {
        case .userMessage:
            if case .userMessage(let d) = item.payload, let src = d.source, src.kind == .email {
                return "Email: " + (src.subject.flatMap { $0.isEmpty ? nil : $0 } ?? "(no subject)")
            }
            return item.text.map { "You: " + $0 }
        case .assistantMessage, .botMessage:
            // The answer of a routine run that found nothing: not news.
            if item.data?["quiet"]?.boolValue == true { return nil }
            guard let text = item.text, !text.isEmpty else { return nil }
            if inGroup, let name = item.author.name, !name.isEmpty { return "\(name): \(text)" }
            return text
        case .approval: return "Needs your approval"
        case .routineRun:
            if case .routineRun(let r) = item.payload { return "Routine: \(r.routineName)" }
            return nil
        case .signIn, .routineSuggestion: return item.text
        case .routineNotice: return item.data?["quiet"]?.boolValue == true ? nil : item.text
        case .meeting:
            guard case .meeting(let d) = item.payload else { return item.text }
            return "Meeting: " + (d.title.isEmpty ? d.detail : d.title)
        case .error: return item.text.map { "⚠︎ " + $0 }
        case .files:
            if let t = item.text, !t.isEmpty { return t }
            if case .files(let d) = item.payload, let f = d.files.first { return "Sent " + f.name }
            return nil
        default: return nil
        }
    }

    func upsertBot(_ bot: Bot) {
        if let i = bots.firstIndex(where: { $0.id == bot.id }) { bots[i] = bot } else { bots.append(bot) }
        sortBots()
    }

    private func sortBots() { bots.sort { $0.sortDate > $1.sortDate } }

    /// Sets the order of a bot's queue at once (the server's `bot.status`
    /// then confirms it).
    func setQueueOrder(botId: String, _ ids: [String]) {
        if let i = bots.firstIndex(where: { $0.id == botId }) { bots[i].status.queue = ids }
    }

    private func upsertGroup(_ group: BotGroup) {
        if let i = groups.firstIndex(where: { $0.id == group.id }) { groups[i] = group } else { groups.append(group) }
        sortGroups()
    }

    private func sortGroups() { groups.sort { $0.sortDate > $1.sortDate } }

    /// Notes how far the chat with this id was read and what is still new.
    func setRead(botId: String, seq: Int, unread: Int) {
        if let i = bots.firstIndex(where: { $0.id == botId }) {
            bots[i].unreadCount = unread
            if let old = bots[i].lastReadSeq { bots[i].lastReadSeq = max(old, seq) }
        }
        if let i = groups.firstIndex(where: { $0.id == botId }) {
            groups[i].unreadCount = unread
            if let old = groups[i].lastReadSeq { groups[i].lastReadSeq = max(old, seq) }
        }
    }

    /// How far the server says a chat was read; nil for a task or an older server.
    func lastReadSeq(of id: String) -> Int? { bot(id)?.lastReadSeq ?? group(id)?.lastReadSeq }

    // MARK: Groups

    @discardableResult
    public func createGroup(_ input: GroupInput) async throws -> BotGroup {
        let group = try await api.createGroup(input)
        upsertGroup(group)
        return group
    }

    @discardableResult
    public func updateGroup(_ id: String, _ patch: GroupInput) async throws -> BotGroup {
        let group = try await api.updateGroup(id, patch)
        upsertGroup(group)
        return group
    }

    public func deleteGroup(_ id: String) async throws {
        try await api.deleteGroup(id)
        groups.removeAll { $0.id == id }
    }

    // MARK: Bots

    @discardableResult
    public func createBot(_ input: BotInput) async throws -> Bot {
        let bot = try await api.createBot(input)
        upsertBot(bot)
        return bot
    }

    @discardableResult
    public func updateBot(_ id: String, _ patch: BotPatch) async throws -> Bot {
        let bot = try await api.updateBot(id, patch)
        upsertBot(bot)
        return bot
    }

    public func deleteBot(_ id: String) async throws {
        try await api.deleteBot(id)
        bots.removeAll { $0.id == id }
    }

    @discardableResult
    public func switchBrain(botId: String, to brain: Brain) async throws -> Bot {
        let bot = try await api.switchBrain(botId, to: brain)
        upsertBot(bot)
        return bot
    }

    public func loadTemplates() async {
        if let t = await capture({ try await self.api.botTemplates() }) { templates = t }
    }

    // MARK: Approvals

    public func decide(_ approval: ApprovalRequest, _ decision: ApprovalDecision, optionId: String? = nil, answer: String? = nil) async throws {
        try await decide(approval, with: ApprovalDecisionRequest(decision, optionId: optionId, answer: answer))
    }

    /// Sends a decision with everything a card can add (rule, email, answers).
    public func decide(_ approval: ApprovalRequest, with body: ApprovalDecisionRequest) async throws {
        try await answering(approval) { try await self.api.decide(approval: approval.id, body) }
    }

    /// Puts the value a bot asked for into the server's vault.
    public func saveSecret(for approval: ApprovalRequest, value: String, allBots: Bool) async throws {
        try await answering(approval) { try await self.api.saveSecret(approval: approval.id, value: value, allBots: allBots) }
    }

    /// Takes the card from the list at once and puts it back if that failed.
    private func answering(_ approval: ApprovalRequest, _ send: () async throws -> Void) async throws {
        let index = approvals.firstIndex { $0.id == approval.id }
        approvals.removeAll { $0.id == approval.id }
        do {
            try await send()
        } catch {
            let e = AcornError.from(error)
            // Answered elsewhere or ended: it does not come back. Other
            // answers may be under way, so only this one is put back.
            if let index, e.code != "already_decided", !approvals.contains(where: { $0.id == approval.id }) {
                approvals.insert(approval, at: min(index, approvals.count))
            }
            throw e
        }
    }

    /// Gives an ended request back to its bot.
    public func askAgain(_ approval: ApprovalRequest) async throws {
        do { try await api.askAgain(approval: approval.id) } catch { throw AcornError.from(error) }
    }

    /// Allows what the safety check blocked. The card follows by event.
    public func overrule(_ approvalId: String) async throws {
        do { _ = try await api.overrule(approval: approvalId) } catch { throw AcornError.from(error) }
    }

    /// Makes a rule from something that was decided without a person.
    public func makeRule(from decision: AutoDecision, action: RuleAction, scope: RuleScope?) async throws -> ApprovalRule {
        do {
            let rule = try await api.makeRule(decision: decision.id, action: action, scope: scope)
            await loadRules()
            return rule
        } catch { throw AcornError.from(error) }
    }

    /// Decides an approval known only by id (a notification's Allow once or
    /// Deny button, which may come before the list has it).
    public func decide(approvalId id: String, _ decision: ApprovalDecision) async throws {
        if let approval = approvals.first(where: { $0.id == id }) {
            try await decide(approval, decision)
        } else {
            try await api.decide(approval: id, ApprovalDecisionRequest(decision))
        }
    }

    public func refreshApprovals() async {
        if let list = await capture({ try await self.api.approvals(state: "pending") }) { approvals = list.sorted { $0.createdAt > $1.createdAt } }
    }

    public func loadRules() async {
        if let list = await capture({ try await self.api.approvalRules() }) { rules = list }
    }

    public func saveRule(id: String?, _ input: ApprovalRuleInput) async throws {
        let rule = if let id { try await api.updateRule(id, input) } else { try await api.createRule(input) }
        if let i = rules.firstIndex(where: { $0.id == rule.id }) { rules[i] = rule } else { rules.append(rule) }
    }

    public func deleteRule(_ id: String) async throws {
        try await api.deleteRule(id)
        rules.removeAll { $0.id == id }
    }

    // MARK: Notifications

    public func refreshNotifications() async {
        if let list = await capture({ try await self.api.notifications() }) { notifications = list.sorted { $0.sortDate > $1.sortDate } }
    }

    public func markNotificationsRead(_ ids: [String]? = nil) async {
        let target = ids ?? inboxNotes.filter { !$0.read }.map(\.id)
        guard !target.isEmpty else { return }
        for i in notifications.indices where target.contains(notifications[i].id) { notifications[i].read = true }
        do {
            if ids == nil { try await api.markAllNotificationsRead() } else { try await api.markNotificationsRead(ids: target) }
        } catch { report(error) }
    }

    /// The reader has this thread on screen: the notes that came from it are
    /// read, as if opened in the inbox. These are the notes of the bot whose
    /// own thread it is, and notes that point at one of its items (a group's
    /// thread). A snoozed note waits for its time.
    @discardableResult
    func readNotes(seenIn thread: ThreadStore) -> Task<Void, Never>? {
        let ownThread = bot(thread.botId)?.threadId == thread.threadId
        let now = Date()
        var itemIds: Set<String>?
        var ids: [String] = []
        for n in notifications where !n.read && !(n.snoozedUntil.map { $0 > now } ?? false) {
            if ownThread, n.botId == thread.botId {
                ids.append(n.id)
            } else if let item = n.itemId {
                if itemIds == nil { itemIds = Set(thread.items.map(\.id)) }
                if itemIds!.contains(item) { ids.append(n.id) }
            }
        }
        guard !ids.isEmpty else { return nil }
        // At once, so that the next scroll step does not send them again.
        for i in notifications.indices where ids.contains(notifications[i].id) { notifications[i].read = true }
        return Task { [api] in
            do { try await api.markNotificationsRead(ids: ids) } catch { report(error) }
        }
    }

    /// Puts a changed note in its place, newest first.
    func replaceNotification(_ n: AcornNotification) {
        notifications.removeAll { $0.id == n.id }
        notifications.append(n)
        notifications.sort { $0.sortDate > $1.sortDate }
    }

    func removeNotification(_ id: String) { notifications.removeAll { $0.id == id } }

    // MARK: Background tasks

    public func refreshTasks() async {
        do {
            let list = try await api.tasks()
            tasksSupported = true
            // Tasks loaded for older cards stay; what the server lists wins.
            let ids = Set(list.map(\.id))
            let older = tasks.filter { !ids.contains($0.id) && !$0.state.isOpen }
            tasks = Self.sorted(list + older)
        } catch {
            if AcornError.from(error).status == 404 { tasksSupported = false }
        }
    }

    public func task(_ id: String?) -> BotTask? {
        guard let id else { return nil }
        return tasks.first { $0.id == id }
    }

    public func task(threadId: String) -> BotTask? { tasks.first { $0.threadId == threadId } }

    /// The tasks of a card, in the order they were started.
    public func tasks(ids: [String]) -> [BotTask] {
        let wanted = Dictionary(ids.enumerated().map { ($1, $0) }, uniquingKeysWith: { a, _ in a })
        return tasks.filter { wanted[$0.id] != nil }.sorted { wanted[$0.id]! < wanted[$1.id]! }
    }

    /// Open tasks that belong to a chat: a bot's own or a group's, oldest first.
    public func openTasks(chat ownerId: String) -> [BotTask] {
        tasks.filter { $0.state.isOpen && ($0.groupId ?? $0.botId) == ownerId }.reversed()
    }

    public var openTasks: [BotTask] { tasks.filter(\.state.isOpen) }

    /// Reads the tasks of a card that is older than the loaded list.
    public func loadBatch(_ batchId: String) async {
        guard tasksSupported, let list = try? await api.tasks(batch: batchId) else { return }
        for t in list { upsertTask(t) }
    }

    /// Reads one task with its usage.
    public func loadTask(_ id: String) async throws { upsertTask(try await api.task(id)) }

    public func stopTask(_ id: String) async throws { upsertTask(try await api.stopTask(id)) }
    public func retryTask(_ id: String) async throws { upsertTask(try await api.retryTask(id)) }

    /// Stops the open tasks of a chat.
    public func stopTasks(chat ownerId: String) async throws {
        let open = openTasks(chat: ownerId)
        for batch in Set(open.map(\.batchId)) { try await api.stopTasks(batch: batch) }
    }

    public func deleteTask(_ id: String) async throws {
        try await api.deleteTask(id)
        dropTask(id)
    }

    private func upsertTask(_ task: BotTask) {
        guard !deletedTasks.contains(task.id) else { return }
        guard let i = tasks.firstIndex(where: { $0.id == task.id }) else {
            tasks = Self.sorted(tasks + [task])
            return
        }
        // An answer of the server that was on its way while a newer event came in.
        // Live updates carry the same time; servers round it to milliseconds.
        guard task.updatedAt.timeIntervalSince(tasks[i].updatedAt) > -0.002 else { return }
        var task = task
        if task.usage == nil { task.usage = tasks[i].usage }
        tasks[i] = task
    }

    private func dropTask(_ id: String) {
        tasks.removeAll { $0.id == id }
        deletedTasks.insert(id)
    }

    /// Newest first. Ids sort by time, so tasks of one batch keep their order.
    private static func sorted(_ list: [BotTask]) -> [BotTask] {
        list.sorted { ($0.createdAt, $0.id) > ($1.createdAt, $1.id) }
    }

    /// A bot-shaped stand-in for a task, for the views made for a bot's
    /// thread: the task's id, title, thread and state, and its worker's face.
    /// Never sent to the server.
    public func standIn(for task: BotTask) -> Bot {
        let worker = bot(task.workerId) ?? bot(task.botId)
        let state: BotState = switch task.state {
        case .queued, .running: .working
        case .waiting: .waitingApproval
        case .failed: .error
        case .done, .stopped: .idle
        }
        return Bot(id: task.id, handle: task.id, name: worker?.name ?? "Bot", role: "",
                   avatar: worker?.avatar ?? Avatar(colors: ["#C9A27E", "#8FA98B", "#7E9CC9"], seed: 7), instructions: "",
                   brain: task.brain ?? worker?.brain ?? Brain(kind: .unknown), permissions: worker?.permissions ?? BotPermissions(),
                   approvalPreset: .balanced, connectionIds: [], secretIds: nil,
                   status: BotStatus(state: state, detail: task.state == .running ? BotTask.firstLine(task.activity) : nil, canSteer: task.canSteer ?? false),
                   threadId: task.threadId, createdAt: task.createdAt, updatedAt: task.updatedAt, unreadCount: 0,
                   lastItemPreview: nil, lastActivityAt: task.updatedAt)
    }

    // MARK: Routines

    public func refreshRoutines() async {
        if let list = await capture({ try await self.api.routines() }) { routines = list }
    }

    @discardableResult
    public func saveRoutine(id: String?, _ input: RoutineInput) async throws -> Routine {
        let r = if let id { try await api.updateRoutine(id, input) } else { try await api.createRoutine(input) }
        if let i = routines.firstIndex(where: { $0.id == r.id }) { routines[i] = r } else { routines.append(r) }
        return r
    }

    public func setRoutineEnabled(_ routine: Routine, _ enabled: Bool) async {
        if let i = routines.firstIndex(where: { $0.id == routine.id }) { routines[i].enabled = enabled }
        do {
            let r = try await api.setRoutineEnabled(routine.id, enabled)
            if let i = routines.firstIndex(where: { $0.id == r.id }) { routines[i] = r }
        } catch {
            if let i = routines.firstIndex(where: { $0.id == routine.id }) { routines[i].enabled = !enabled }
            report(error)
        }
    }

    public func deleteRoutine(_ id: String) async throws {
        try await api.deleteRoutine(id)
        routines.removeAll { $0.id == id }
        routineRuns[id] = nil
    }

    public func runRoutine(_ id: String) async throws { try await api.runRoutine(id) }

    /// Loads a routine's run history (live updates come with `routine.run`).
    public func refreshRuns(_ routineId: String) async {
        if let runs = await capture({ try await self.api.routineRuns(routineId) }) { routineRuns[routineId] = runs }
    }

    public func routineReports(_ id: String) async throws -> [RoutineReport] { try await api.routineReports(id) }

    public func forgetReports(_ id: String) async throws {
        try await api.forgetRoutineReports(id)
        if let i = routines.firstIndex(where: { $0.id == id }) { routines[i].reportCount = 0 }
    }

    /// Resumes what the server paused: schedules after failed runs, watches
    /// after failed checks. `trigger` = only that one.
    public func resume(_ routine: Routine, trigger: String? = nil) async throws {
        var input = routine.input
        input.triggers = routine.triggers.map { t in
            var t = t
            if trigger == nil ? t.pausedReason != nil : t.id == trigger { t.paused = false }
            return t
        }
        try await saveRoutine(id: routine.id, input)
    }

    /// Adds a routine a bot suggested, as it is or as the user changed it.
    public func addSuggestion(_ item: Item, _ input: RoutineInput? = nil) async throws {
        let r = try await api.addSuggestion(item: item.id, routine: input)
        apply(.itemUpdated(r.item))
        if let routine = r.routine { apply(.routineUpdated(routine)) }
    }

    public func dismissSuggestion(_ item: Item) async throws {
        apply(.itemUpdated(try await api.dismissSuggestion(item: item.id).item))
    }

    public func dismissSignIn(_ item: Item) async throws {
        apply(.itemUpdated(try await api.dismissSignIn(item: item.id)))
    }

    public func runs(for routineId: String) -> [RoutineRun]? { routineRuns[routineId] }

    /// Stops a running run (cancels its turn, or takes it out of the queue).
    public func stopRun(_ run: RoutineRun) async throws { try await stopRun(routineId: run.routineId, runId: run.id) }

    public func stopRun(routineId: String, runId: String) async throws {
        mergeRun(try await api.stopRoutineRun(routine: routineId, run: runId))
    }

    /// The key and signing secret of a webhook trigger. Fetched only when
    /// the user asks to see or copy them; never kept.
    public func webhookSecrets(routineId: String, triggerId: String) async throws -> WebhookSecrets {
        try await api.webhookSecrets(routine: routineId, trigger: triggerId)
    }

    public func newWebhookKey(routineId: String, triggerId: String) async throws -> String {
        try await api.newWebhookKey(routine: routineId, trigger: triggerId).key
    }

    public func checkWatch(routineId: String, triggerId: String) async throws {
        try await api.checkWatch(routine: routineId, trigger: triggerId)
    }

    /// The secret an app signs its calls with; `secret` nil makes a new one.
    public func setSigningSecret(routineId: String, triggerId: String, secret: String?) async throws -> String {
        try await api.setSigningSecret(routine: routineId, trigger: triggerId, secret: secret)
    }

    public func deleteSigningSecret(routineId: String, triggerId: String) async throws {
        try await api.deleteSigningSecret(routine: routineId, trigger: triggerId)
    }

    public func refreshEventCatalog() async {
        if let c = await capture({ try await self.api.eventCatalog() }) { eventCatalog = c }
    }

    public func connectEventAccount(_ input: EventAccountInput) async throws -> EventAccount {
        let a = try await api.connectEventAccount(input)
        await refreshEventCatalog()
        return a
    }

    public func deleteEventAccount(_ id: String) async throws {
        try await api.deleteEventAccount(id)
        eventCatalog?.accounts.removeAll { $0.id == id }
    }

    public func eventOptions(account: String) async throws -> EventOptions { try await api.eventOptions(account: account) }

    public func eventSample(botId: String, event: EventConfig) async throws -> EventSample {
        try await api.eventSample(botId: botId, event: event)
    }

    /// The address of an app's webhook, with this server in front of a path.
    public func fullURL(_ path: String) -> String { ServerAddress.full(path, server: account.serverURL) }

    /// The address a webhook trigger is called at, with this server in front
    /// of a bare path.
    public func webhookURL(_ info: WebhookInfo) -> String { info.fullURL(server: account.serverURL) }

    private func mergeRun(_ run: RoutineRun) {
        guard var list = routineRuns[run.routineId] else { return }
        if let i = list.firstIndex(where: { $0.id == run.id }) { list[i] = run } else { list.append(run) }
        list.sort { ($0.startedAt, $0.id) > ($1.startedAt, $1.id) }
        routineRuns[run.routineId] = Array(list.prefix(50))
    }

    // MARK: Brains

    public func refreshAgents() async {
        async let a = capture { try await self.api.agents() }
        async let p = capture { try await self.api.providers() }
        async let b = try? api.brains()
        if let list = await a { agents = list }
        if let list = await p { providers = list }
        if let c = await b { brains = c }
    }

    public func refreshBrains() async {
        if let c = await capture({ try await self.api.brains() }) { brains = c }
    }

    /// Removes an installed agent from the server (refused while a bot runs on it).
    public func uninstallAgent(_ id: String) async throws {
        try await api.uninstallAgent(id)
        await refreshAgents()
    }

    public func installAgent(_ id: String) async throws {
        if let i = agents.firstIndex(where: { $0.id == id }) { agents[i].installing = true }
        do { try await api.installAgent(id) } catch {
            if let i = agents.firstIndex(where: { $0.id == id }) { agents[i].installing = false }
            throw AcornError.from(error)
        }
    }

    // MARK: Updates of agents

    /// Installed agents with a newer version, or with an update that runs.
    public var agentUpdates: [AgentInfo] {
        (agents.isEmpty ? brains.agents : agents).filter { $0.updateAvailable || $0.updating }
    }

    public func updateAgent(_ id: String) async throws {
        mark(id) { $0.updating = true; $0.updateError = nil }
        do { try await api.updateAgent(id) } catch {
            mark(id) { $0.updating = false }
            throw AcornError.from(error)
        }
    }

    /// Updates all agents that have a newer version. The first problem is
    /// thrown at the end, so that one agent does not hold up the others.
    public func updateAllAgents() async throws {
        var problem: (any Error)?
        for a in agentUpdates where !a.updating {
            do { try await updateAgent(a.id) } catch { problem = problem ?? error }
        }
        if let problem { throw problem }
    }

    private func mark(_ id: String, _ change: (inout AgentInfo) -> Void) {
        if let i = agents.firstIndex(where: { $0.id == id }) { change(&agents[i]) }
        if let i = brains.agents.firstIndex(where: { $0.id == id }) { change(&brains.agents[i]) }
    }

    public func checkAgentUpdates() async throws {
        do { agents = try await api.checkAgentUpdates() } catch { throw AcornError.from(error) }
    }

    /// Stays nil on an older server.
    public func loadAgentSettings() async {
        if let s = try? await api.agentSettings() { agentSettings = s }
    }

    public func saveAgentSettings(_ s: AgentSettings) async throws {
        let before = agentSettings
        agentSettings = s
        do { agentSettings = try await api.saveAgentSettings(s) } catch {
            agentSettings = before
            throw AcornError.from(error)
        }
    }

    // MARK: Favorite models

    /// False on a server older than favorites.
    public var favoritesSupported: Bool { brains.favorites != nil }

    public func isFavorite(_ brain: Brain) -> Bool {
        guard let list = brains.favorites, let model = FavoriteModel(brain) else { return false }
        return list.contains(model)
    }

    /// Marks a model on all devices, or takes the mark away.
    public func setFavorite(_ brain: Brain, _ on: Bool) async throws {
        guard let model = FavoriteModel(brain), var list = brains.favorites, list.contains(model) != on else { return }
        if on { list.append(model) } else { list.removeAll { $0 == model } }
        brains.favorites = list
        do { brains.favorites = try await api.setFavorite(model, on) } catch {
            // Only this one goes back: another change may have come in between.
            if on { brains.favorites?.removeAll { $0 == model } } else { brains.favorites?.append(model) }
            throw AcornError.from(error)
        }
    }

    public func startLogin(agentId: String, methodId: String? = nil) async throws -> LoginFlow {
        let flow = try await api.startLogin(agent: agentId, methodId: methodId)
        loginFlows[flow.id] = flow
        return flow
    }

    /// Polls a login flow (in case events are missed) until it finishes.
    public func followLogin(_ id: String) async {
        while !Task.isCancelled {
            if let flow = try? await api.loginFlow(id) {
                loginFlows[id] = flow
                if flow.state.isFinished {
                    if flow.state == .succeeded { await refreshAgents() }
                    return
                }
            }
            try? await Task.sleep(for: .seconds(2))
        }
    }

    public func saveProvider(_ id: String, _ input: ProviderInput) async throws {
        let p = try await api.saveProvider(id, input)
        if let i = providers.firstIndex(where: { $0.id == p.id }) { providers[i] = p } else { providers.append(p) }
        await refreshBrains()
    }

    public func deleteProvider(_ id: String) async throws {
        try await api.deleteProvider(id)
        providers.removeAll { $0.id == id }
        await refreshBrains()
    }

    // MARK: Skills and agent commands

    public func refreshSkills() async {
        if let list = await capture({ try await self.api.skills() }) { skills = list.sorted { $0.name.localizedStandardCompare($1.name) == .orderedAscending } }
    }

    // MARK: Pages

    public func page(_ id: String?) -> Page? {
        guard let id else { return nil }
        return pages.first { $0.id == id }
    }

    public func refreshPages() async {
        if let list = await capture({ try await self.api.pages() }) { pages = list.sorted { $0.updatedAt > $1.updatedAt } }
    }

    /// A page with its content (and the list brought up to date with it).
    public func loadPage(_ id: String) async throws -> Page {
        do {
            let p = try await api.page(id)
            upsertPage(p.summary)
            return p
        } catch let e as AcornError where e.status == 404 {
            pages.removeAll { $0.id == id }
            deletedPages.insert(id)
            throw e
        }
    }

    public func deletePage(_ id: String) async throws {
        try await api.deletePage(id)
        pages.removeAll { $0.id == id }
        deletedPages.insert(id)
    }

    @discardableResult
    public func restorePage(_ id: String, version: Int) async throws -> Page {
        let p = try await api.restorePage(id, version: version)
        upsertPage(p.summary)
        return p
    }

    private func upsertPage(_ page: Page) {
        var p = page
        p.content = nil
        deletedPages.remove(p.id)
        if let i = pages.firstIndex(where: { $0.id == p.id }) {
            // An event can come after the answer that already carried a newer version.
            guard p.version >= pages[i].version else { return }
            pages[i] = p
        } else {
            pages.append(p)
        }
        pages.sort { $0.updatedAt > $1.updatedAt }
    }

    // MARK: Usage

    /// Reads plan limits and balances. `force` asks the server to read them again now.
    public func loadUsageLimits(force: Bool = false) async throws {
        usageLimits = try await api.usageLimits(refresh: force)
    }

    public func usageReport(range: UsageRange, botId: String? = nil) async throws -> UsageReport {
        try await api.usage(range: range, botId: botId)
    }

    /// One skill with its SKILL.md.
    public func skillDetail(_ name: String) async throws -> Skill { try await api.skill(name) }

    @discardableResult
    public func addSkill(_ input: SkillInput) async throws -> Skill {
        let skill = try await api.createSkill(input)
        upsertSkill(skill)
        return skill
    }

    @discardableResult
    public func updateSkill(_ name: String, content: String) async throws -> Skill {
        let skill = try await api.updateSkill(name, content: content)
        upsertSkill(skill)
        return skill
    }

    public func deleteSkill(_ name: String) async throws {
        try await api.deleteSkill(name)
        skills.removeAll { $0.name == name }
    }

    private func upsertSkill(_ skill: Skill) {
        var s = skill
        s.content = nil
        if let i = skills.firstIndex(where: { $0.name == s.name }) { skills[i] = s } else { skills.append(s) }
        skills.sort { $0.name < $1.name }
    }

    /// Loads the slash commands of a bot's agent (once, unless forced).
    public func loadCommands(botId: String, force: Bool = false) async {
        guard force || agentCommands[botId] == nil else { return }
        if let list = try? await api.commands(bot: botId) { agentCommands[botId] = list }
    }

    /// Files under a root, a few folders deep, for `@` search. Kept for a
    /// minute; the walk stops after `limit` entries or 30 folders.
    public func indexedFiles(root: FileRoot, depth: Int = 3, limit: Int = 800) async -> [FileEntry] {
        let key = root.queryValue
        if let hit = fileIndex[key], Date().timeIntervalSince(hit.at) < 60 { return hit.entries }
        var out: [FileEntry] = []
        var seen = Set<String>()
        var queue: [(path: String, level: Int)] = [("/", 1)]
        var listed = 0
        while !queue.isEmpty, out.count < limit, listed < 30 {
            let (path, level) = queue.removeFirst()
            listed += 1
            guard let entries = try? await api.files(root: root, path: path) else { continue }
            for e in entries where seen.insert(e.path).inserted {
                // Hidden files and folders (".git", ".cache") are noise here.
                if e.name.hasPrefix(".") { continue }
                out.append(e)
                if e.isDir, level < depth { queue.append((e.path, level + 1)) }
            }
        }
        fileIndex[key] = (Date(), out)
        return out
    }

    // MARK: Secrets, connections, devices

    public func refreshSecrets() async {
        if let list = await capture({ try await self.api.secrets() }) { secrets = list.sorted { $0.name < $1.name } }
    }

    public func saveSecret(id: String?, _ input: SecretInput) async throws {
        let s = if let id { try await api.updateSecret(id, input) } else { try await api.createSecret(input) }
        if let i = secrets.firstIndex(where: { $0.id == s.id }) { secrets[i] = s } else { secrets.append(s) }
        secrets.sort { $0.name < $1.name }
    }

    public func deleteSecret(_ id: String) async throws {
        try await api.deleteSecret(id)
        secrets.removeAll { $0.id == id }
    }

    public func refreshConnections() async {
        async let c = capture { try await self.api.connections() }
        async let cat = try? api.connectionCatalog()
        if let list = await c { connections = list }
        if let list = await cat { catalog = list }
    }

    @discardableResult
    public func saveConnection(id: String?, _ input: ConnectionInput) async throws -> Connection {
        let c = if let id { try await api.updateConnection(id, input) } else { try await api.createConnection(input) }
        if let i = connections.firstIndex(where: { $0.id == c.id }) { connections[i] = c } else { connections.append(c) }
        return c
    }

    public func deleteConnection(_ id: String) async throws {
        try await api.deleteConnection(id)
        connections.removeAll { $0.id == id }
    }

    public func testConnection(_ id: String) async throws {
        let c = try await api.testConnection(id)
        if let i = connections.firstIndex(where: { $0.id == c.id }) { connections[i] = c }
    }

    /// What the server says after a change of who may use something.
    func takeAccess(_ now: AccessResult) {
        if let c = now.connection, let i = connections.firstIndex(where: { $0.id == c.id }) { connections[i] = c }
        if let s = now.secret, let i = secrets.firstIndex(where: { $0.id == s.id }) { secrets[i] = s }
        for b in now.bots where bot(b.id) != nil { upsertBot(b) }
    }

    // MARK: Channels

    public func refreshChannels() async {
        do {
            channels = try await api.channels()
            channelsUnsupported = false
        } catch {
            let e = AcornError.from(error)
            if e.status == 404 { channelsUnsupported = true } else { report(e) }
        }
    }

    private func upsertChannel(_ c: Channel) {
        if let i = channels.firstIndex(where: { $0.id == c.id }) { channels[i] = c } else { channels.append(c) }
    }

    @discardableResult
    public func saveChannel(id: String?, _ input: ChannelInput) async throws -> Channel {
        let c = if let id { try await api.updateChannel(id, input) } else { try await api.createChannel(input) }
        upsertChannel(c)
        return c
    }

    public func deleteChannel(_ id: String) async throws {
        try await api.deleteChannel(id)
        channels.removeAll { $0.id == id }
    }

    @discardableResult
    public func newChannelLink(_ id: String) async throws -> Channel {
        let c = try await api.newChannelLink(id)
        upsertChannel(c)
        return c
    }

    public func unlinkChannelChat(_ id: String, chatId: String) async throws {
        upsertChannel(try await api.unlinkChannelChat(id, chatId: chatId))
    }

    public func testChannel(_ id: String) async throws -> ChannelTestResult {
        let r = try await api.testChannel(id)
        upsertChannel(r.channel)
        return r
    }

    public func channelSignIn(_ id: String, _ input: EmailInput) async throws {
        upsertChannel(try await api.channelSignIn(id, input))
    }

    public func refreshDevices() async {
        if let list = await capture({ try await self.api.devices() }) { devices = list }
    }

    public func revokeDevice(_ id: String) async throws {
        try await api.revokeDevice(id)
        devices.removeAll { $0.id == id }
    }

    // MARK: Client computer

    /// Turns "Let bots use this device" on or off and reports capabilities.
    public func setComputerCapabilities(_ caps: ComputerCapabilities) async {
        computerCapabilities = caps
        stream?.send(.computerStatus(caps))
        do { try await api.updateThisDevice(DevicePatch(computer: caps)) } catch { report(error) }
    }

    private func handleComputerRequest(_ req: ComputerRequest) {
        guard let executor = computerExecutor, computerCapabilities?.enabled == true else {
            stream?.send(.computerResponse(ComputerResponse(requestId: req.requestId, ok: false, result: nil,
                                                            error: "This device does not allow bots to use it. Turn on \"Let bots use this Mac\" in Acorn settings.")))
            return
        }
        activeComputerRequests.append(ActiveComputerRequest(request: req, startedAt: Date()))
        computerTasks[req.requestId] = Task { [weak self] in
            let response: ComputerResponse
            do {
                let result = try await executor.perform(req)
                try Task.checkCancellation()
                response = ComputerResponse(requestId: req.requestId, ok: true, result: result, error: nil)
            } catch is CancellationError {
                response = ComputerResponse(requestId: req.requestId, ok: false, result: nil, error: "Canceled.")
            } catch {
                let message = (error as? LocalizedError)?.errorDescription ?? error.localizedDescription
                response = ComputerResponse(requestId: req.requestId, ok: false, result: nil, error: message)
            }
            guard let self else { return }
            self.stream?.send(.computerResponse(response))
            self.activeComputerRequests.removeAll { $0.id == req.requestId }
            self.computerTasks[req.requestId] = nil
        }
    }

    /// Stops every running computer action (the overlay's Stop button).
    public func stopAllComputerActions() {
        for t in computerTasks.values { t.cancel() }
    }

    // MARK: Apple data

    private func connectAppleHost() {
        appleHost?.onChange = { [weak self] in self?.sendAppleReport() }
        sendAppleReport()
    }

    /// Tells the server what this device offers now.
    private func sendAppleReport() {
        guard let appleHost else { return }
        stream?.send(.appleStatus(appleHost.report))
    }

    /// Allowed without "Let bots use this Mac": the switches of Apple data
    /// are their own, and the host checks them.
    private func handleAppleRequest(_ req: ComputerRequest) {
        guard let appleHost else {
            stream?.send(.computerResponse(ComputerResponse(requestId: req.requestId, ok: false, result: nil, error: "This app does not offer Apple data.", code: "unknown_action")))
            return
        }
        appleTasks[req.requestId] = Task { [weak self] in
            let response: ComputerResponse
            do {
                response = ComputerResponse(requestId: req.requestId, ok: true, result: try await appleHost.perform(req), error: nil)
            } catch is CancellationError {
                response = ComputerResponse(requestId: req.requestId, ok: false, result: nil, error: "Canceled.")
            } catch {
                let e = AcornError.from(error)
                response = ComputerResponse(requestId: req.requestId, ok: false, result: nil, error: e.message, code: e.code)
            }
            self?.stream?.send(.computerResponse(response))
            self?.appleTasks[req.requestId] = nil
        }
    }

    public func refreshApple() async { if let o = try? await api.apple() { apple = o } }

    /// Sets the kinds a bot may use. Shows the change at once and takes it
    /// back when the server refuses.
    public func setAppleKinds(_ kinds: Set<AppleKind>, bot botId: String) async throws {
        let before = apple
        let list = AppleKind.allCases.filter(kinds.contains).map(\.rawValue)
        apple?.bots[botId] = list
        do { apple = try await api.setAppleKinds(bot: botId, list) } catch {
            apple = before
            throw error
        }
    }
}

extension AcornStore {

    // MARK: Snapshot (offline cache, previews, tests)

    public struct Snapshot: Codable, Sendable {
        public var serverInfo: ServerInfo?
        public var bots: [Bot]
        public var approvals: [ApprovalRequest]
        public var notifications: [AcornNotification]
        public var routines: [Routine]
        public var brains: BrainCatalog
        /// Optional: caches written before groups existed have none.
        public var groups: [BotGroup]?
        /// Optional: caches of servers and apps without an arranged list have none.
        public var chatList: ChatList?
        public init(serverInfo: ServerInfo? = nil, bots: [Bot] = [], approvals: [ApprovalRequest] = [], notifications: [AcornNotification] = [],
                    routines: [Routine] = [], brains: BrainCatalog = BrainCatalog(), groups: [BotGroup] = [],
                    chatList: ChatList? = nil) {
            self.chatList = chatList
            self.groups = groups
            self.serverInfo = serverInfo
            self.bots = bots
            self.approvals = approvals
            self.notifications = notifications
            self.routines = routines
            self.brains = brains
        }
    }

    /// Writes the newest page of every loaded thread to the thread cache.
    public func saveThreadCaches() {
        for t in threads.values { t.saveCache() }
        meetings.saveNow()
    }

    public var snapshot: Snapshot {
        Snapshot(serverInfo: serverInfo, bots: bots, approvals: approvals, notifications: notifications, routines: routines, brains: brains, groups: groups,
                 chatList: supportsChatList ? chatList : nil)
    }

    /// Shows cached state at once while the live data loads.
    public func restore(_ s: Snapshot) {
        serverInfo = s.serverInfo
        bots = s.bots.sorted { $0.sortDate > $1.sortDate }
        groups = (s.groups ?? []).sorted { $0.sortDate > $1.sortDate }
        approvals = s.approvals
        notifications = s.notifications
        routines = s.routines
        brains = s.brains
        if let list = s.chatList {
            chatList = list
            supportsChatList = true
        }
        hasLoaded = true
    }
}

/// Fallback display names for ids like "claude-acp" or "gpt-5.2-codex".
public enum BrainNames {
    /// See `AcornStore.shortModelName`. The description of a "default" entry
    /// starts with the model: "Opus 5.5", "Opus 5.5 with 1M context · Best for…".
    static func short(_ name: String, description: String?) -> String {
        if name.lowercased().hasPrefix("default"), let description {
            var model = description
            for end in [" · ", " with ", " - ", ", ", ". "] { model = model.components(separatedBy: end)[0] }
            if model.count <= 24, model.contains(where: \.isNumber) { return model }
        }
        return name.replacingOccurrences(of: " (recommended)", with: "")
    }

    public static func prettify(_ id: String) -> String {
        let known: [String: String] = [
            "claude-acp": "Claude Agent", "codex-acp": "Codex", "gemini-cli": "Gemini CLI", "opencode": "OpenCode",
            "anthropic": "Anthropic", "openai": "OpenAI", "openrouter": "OpenRouter", "google": "Google", "elevenlabs": "ElevenLabs",
        ]
        if let k = known[id] { return k }
        let cleaned = id.replacingOccurrences(of: "-acp", with: "").replacingOccurrences(of: "_", with: " ")
        // The parts of a version are one number: "opus-5-5" is Opus 5.5. A date stays apart.
        let whole = cleaned.replacing(/-(\d{1,2})-(\d{1,2})(?=-|$)/) { "-\($0.1).\($0.2)" }
        return whole.split(separator: "-").map { part in
            let s = String(part)
            if s.allSatisfy({ $0.isNumber || $0 == "." }) { return s }
            if ["gpt", "ai", "cli", "acp"].contains(s.lowercased()) { return s.uppercased() }
            return s.prefix(1).uppercased() + s.dropFirst()
        }.joined(separator: " ")
    }
}
