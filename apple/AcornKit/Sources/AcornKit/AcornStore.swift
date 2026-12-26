import Foundation
import Observation

/// The live state of one Acorn server: REST snapshots kept current by the
/// WebSocket. Views read from here. An action has a method here when it changes
/// what the store holds; a view calls every other one on `api`.
@MainActor
@Observable
public final class AcornStore {
    public let account: ServerAccount
    public let api: APIClient

    // MARK: State

    public internal(set) var serverInfo: ServerInfo?
    public internal(set) var deviceId: String
    public internal(set) var bots: [Bot] = []
    /// Group chats (several bots in one thread), most recently active first.
    public internal(set) var groups: [BotGroup] = []
    public internal(set) var approvals: [ApprovalRequest] = []
    /// Requests whose answer is on its way for more than a second. Their
    /// cards show the answer already, and say that it is not there yet.
    public internal(set) var unconfirmedAnswers: Set<String> = []
    public internal(set) var notifications: [AcornNotification] = []
    /// How the user arranged the list of bots: pins, sections, hidden, muted.
    public internal(set) var chatList = ChatList()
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
    public internal(set) var routines: [Routine] = []
    /// Run history by routine id, newest first. Missing = not loaded yet.
    public internal(set) var routineRuns: [String: [RoutineRun]] = [:]
    /// The apps whose events start routines, with the connected accounts;
    /// nil until a screen asked for them.
    public internal(set) var eventCatalog: EventCatalog?
    /// Background tasks of all bots, newest first: the open ones and the
    /// latest that ended. Older ones come in with `loadBatch`.
    public internal(set) var tasks: [BotTask] = []
    /// Tasks deleted since the app started.
    public internal(set) var deletedTasks: Set<String> = []
    /// The side chat of each bot that has one, by bot id.
    public internal(set) var sides: [String: SideChat] = [:]
    /// Settings for turns that fail; nil until read.
    public internal(set) var turnSettings: TurnSettings?
    /// The spending limits; nil until read.
    public internal(set) var spending: Spending?
    public internal(set) var botLimits: BotLimitsState?
    /// Which features are turned off; nil until read.
    var featureStates: FeatureStates?
    /// What this device may do; nil until the server has said it.
    public internal(set) var deviceRights: DeviceRights?
    public internal(set) var agents: [AgentInfo] = []
    public internal(set) var providers: [ProviderInfo] = []
    public internal(set) var brains = BrainCatalog()
    /// Nil until it is read.
    public internal(set) var agentSettings: AgentSettings?
    public internal(set) var templates: [BotTemplate] = []
    public internal(set) var connections: [Connection] = []
    public internal(set) var catalog: [ConnectionTemplate] = []
    public internal(set) var channels: [Channel] = []
    public internal(set) var secrets: [Secret] = []
    public internal(set) var rules: [ApprovalRule] = []
    /// Rule suggestions the user said no to since the app started; the server keeps them for good.
    public internal(set) var declinedSuggestions: Set<String> = []
    /// Set by the app: asks the owner before a high-risk request is allowed.
    @ObservationIgnored public var ownerCheck: OwnerCheck?
    public internal(set) var devices: [Device] = []
    public internal(set) var loginFlows: [String: LoginFlow] = [:]
    /// Installed skills (`$name`), by name.
    public internal(set) var skills: [Skill] = []
    /// Plan limits and API key balances (`GET /api/usage/limits`); nil until read.
    public internal(set) var usageLimits: [ProviderLimits]?
    /// Goes up when a turn ends, so an open usage page can read again.
    public internal(set) var usageTick = 0
    /// The pages of all bots, newest change first, without their content.
    public internal(set) var pages: [Page] = []
    /// Pages deleted since the app started (their cards show "Deleted").
    public internal(set) var deletedPages: Set<String> = []
    /// The slash commands of each bot's agent, by bot id. Missing = not loaded yet.
    public internal(set) var agentCommands: [String: [AgentCommand]] = [:]

    public private(set) var streamState: StreamState = .idle
    /// The bots are known: from the server, or kept from the last time.
    public internal(set) var hasLoaded = false
    /// The last try to load the lists failed; the next connection loads them.
    @ObservationIgnored private var needsRefresh = false
    /// How many lists are being read now, and the events that came in meanwhile.
    @ObservationIgnored var listReads = 0
    @ObservationIgnored var eventsWhileReading: [ServerEvent] = []
    /// Counts the live connections, so that one connection reads everything again only once.
    @ObservationIgnored private var connection = 0
    @ObservationIgnored private var firstLoad: Task<Void, Never>?
    @ObservationIgnored private var resyncing: (connection: Int, task: Task<Void, Never>)?
    /// The lists were loaded again (the app keeps them for the next start).
    @ObservationIgnored public var onRefreshed: (() -> Void)?
    public private(set) var isRefreshing = false
    /// The last error from a background action, for a transient banner.
    public private(set) var lastError: AcornError?

    /// The other addresses of the server, and the one that answers now. See `ServerRoute`.
    public internal(set) var addresses = ServerAddresses()
    public internal(set) var addressInUse: URL?
    /// The app keeps the list with the sign-in.
    @ObservationIgnored public var onAddresses: ((ServerAddresses) -> Void)?

    // MARK: Client computer

    /// Set by the AcornComputer module when this Mac can serve bots.
    @ObservationIgnored public var computerExecutor: (any ComputerExecutor)?
    /// Whether the user allows bots to use this device.
    public internal(set) var computerCapabilities: ComputerCapabilities?
    /// Requests running now (drives the "bot is using your Mac" overlay).
    public internal(set) var activeComputerRequests: [ActiveComputerRequest] = []
    @ObservationIgnored var computerTasks: [String: Task<Void, Never>] = [:]
    /// The threads that used this device, with the time of the last sign of each.
    @ObservationIgnored var computerThreads: [String: (bot: String, at: Date)] = [:]

    // MARK: Apple data

    /// Holds this device's calendar, contacts, … for bots (AcornApple).
    @ObservationIgnored public var appleHost: (any AppleDataHost)? { didSet { connectAppleHost() } }
    /// Which device offers what, and which bot may use it. Nil: not loaded.
    public internal(set) var apple: AppleOverview?
    /// The user's mail accounts; nil until a page asked for them.
    public internal(set) var mail: MailOverview?
    /// The calendars that the server reads by itself. Nil: not loaded.
    public internal(set) var calendarAccounts: CalendarOverview?
    /// Bots as chief of staff, by bot; only those a view asked for.
    public internal(set) var chiefs: [String: ChiefPage] = [:]
    @ObservationIgnored var appleTasks: [String: Task<Void, Never>] = [:]

    // MARK: Private

    @ObservationIgnored private(set) var stream: EventStream?
    @ObservationIgnored private var zoneObserver: NSObjectProtocol?
    @ObservationIgnored private var reportedZone: String?
    @ObservationIgnored var threads: [String: ThreadStore] = [:]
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
    @ObservationIgnored var eventListeners: [UUID: (ServerEvent) -> Void] = [:]
    @ObservationIgnored var liveEventListeners: [UUID: (ServerEvent, Bool) -> Void] = [:]
    @ObservationIgnored var fileIndex: [String: (at: Date, entries: [FileEntry])] = [:]

    public init(account: ServerAccount, transport: any HTTPTransport = URLSessionTransport()) {
        self.account = account
        self.deviceId = account.deviceId
        self.api = APIClient(account: account, transport: transport, remembers: true)
        addresses = account.addresses ?? ServerAddresses()
        addressInUse = api.route?.current
        api.route?.onChange = { [weak self] url in Task { @MainActor in self?.addressInUse = url } }
        featureStates = Self.keptFeatures(account.id)
        deviceRights = Self.keptRights(account.id)
    }

    // MARK: Lifecycle

    /// Loads everything and opens the live connection.
    public func start() {
        guard stream == nil else { return }
        let s = EventStream(api: api)
        s.onEvent = { [weak self] env in self?.apply(env.event, replayed: env.replayed) }
        s.onStateChange = { [weak self] state in
            self?.streamState = state
            if state == .connected {
                self?.outbox.wake()
                Task { await self?.refreshAddresses() }
            }
        }
        s.onConnected = { [weak self] in self?.connected(isReconnect: $0) }
        stream = s
        outbox.removeLeftovers(keep: Array(openDrafts.drafts.values))
        s.start()
        firstLoad = Task {
            await refreshAll()
            // The server came just after the lists were asked for.
            if needsRefresh, streamState == .connected { await resync() }
        }
        zoneObserver = NotificationCenter.default.addObserver(forName: .NSSystemTimeZoneDidChange, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { self?.reportTimeZone() }
        }
    }

    /// The live connection is open, for the first time or again.
    func connected(isReconnect: Bool) {
        connection += 1
        sendAppleReport()
        if let caps = computerCapabilities { stream?.send(.computerStatus(caps)) }
        reportTimeZone()
        if isReconnect || needsRefresh { Task { await resync() } }
    }

    /// The demo: what its transport holds, without a connection (see `Demo`).
    public func startDemo() async {
        streamState = .connected
        await refreshAll()
    }

    /// Tells the server which time zone the user is in, so that "at 9" in a
    /// message or a routine means 9 where they are. Sent once, with
    /// the first connection, and when the device changes zone (a trip).
    private func reportTimeZone() {
        let zone = TimeZone.current.identifier
        guard zone != reportedZone else { return }
        Task {
            do {
                try await api.updateThisDevice(DevicePatch(timezone: zone))
                reportedZone = zone
            } catch {
                // The next connection tries again. Until then, bots use the zone the server knows.
            }
        }
    }

    /// Writes the drafts of the message fields to disk now (before the app quits on its own).
    public func saveDrafts() { openDrafts.save() }

    /// Ends all work for good. An answer that is still on its way changes
    /// nothing on the disk: the user may have just forgotten this server.
    public func stop() {
        firstLoad?.cancel()
        resyncing?.task.cancel()
        onRefreshed = nil
        meetings.stop()
        // A view that goes away after this can no longer save its thread.
        for t in threads.values { t.saveCacheSoon() }
        threadCacheDirectory = nil
        ThreadStore.finishWriting()
        if let zoneObserver { NotificationCenter.default.removeObserver(zoneObserver) }
        zoneObserver = nil
        outbox.stop()
        openDrafts.stop()
        stream?.stop()
        stream = nil
        for t in computerTasks.values { t.cancel() }
        computerTasks = [:]
        for t in appleTasks.values { t.cancel() }
        appleTasks = [:]
    }

    public func reconnectNow() { stream?.reconnectNow() }

    /// Loads the main lists. The first error goes to `lastError`, and the next
    /// connection reads the lists again.
    public func refreshAll() async {
        isRefreshing = true
        defer { isRefreshing = false }
        // The lists wait for the features: they must not show what is off.
        let features = Task { await loadFeatures() }
        /// Nil when the list came, or when this device may not see it.
        func load<T: Sendable>(_ get: @escaping @MainActor () async throws -> T, _ put: @escaping @MainActor (T) -> Void) async -> (any Error)? {
            do {
                try await readList({ let list = try await get(); _ = await features.value; return list }, put)
            } catch {
                let e = AcornError.from(error)
                return e.isDeviceLimit ? nil : e
            }
            return nil
        }
        async let bots = load({ try await self.api.bots() }) { self.take(bots: $0); self.hasLoaded = true }
        async let info = load({ try await self.api.info() }) { self.serverInfo = $0 }
        async let approvals = load({ try await self.api.approvals(state: "pending") }) { self.take(approvals: $0) }
        async let notes = load({ try await self.api.notifications() }) { self.take(notifications: $0) }
        async let routines = load({ try await self.api.routines() }) { self.routines = $0 }
        async let brains = load({ try await self.api.brains() }) { self.brains = $0 }
        async let skills = load({ try await self.api.skills() }) { self.take(skills: $0) }
        async let groups = load({ try await self.api.groups() }) { self.groups = $0.sorted { $0.sortDate > $1.sortDate } }
        async let pages = load({ try await self.api.pages() }) { self.take(pages: $0) }
        async let apple = load({ try await self.api.apple() }) { self.apple = $0 }
        async let chatList = load({ try await self.api.chatList() }) { self.chatList = $0 }
        async let tasks = load({ try await self.api.tasks() }) { self.take(tasks: $0) }
        async let turns = load({ try await self.api.turnSettings() }) { self.turnSettings = $0 }
        let botsProblem = await bots
        let others = await [features.value, info, approvals, notes, routines, brains, skills, groups, pages, apple, chatList, tasks, turns]
        let problem = botsProblem ?? others.compactMap { $0 }.first
        needsRefresh = problem != nil
        if let problem { report(problem) }
        if botsProblem == nil { onRefreshed?() }
    }

    /// Reads a whole list and puts it in place. The answer can be older than
    /// events that came in while it was read, so those are applied to it again.
    func readList<T: Sendable>(_ get: @MainActor () async throws -> T, _ put: @MainActor (T) -> Void) async throws {
        listReads += 1
        defer {
            listReads -= 1
            if listReads == 0 { eventsWhileReading = [] }
        }
        put(try await get())
        for event in eventsWhileReading { applyToLists(event) }
    }

    /// `readList` for a screen: an error goes to `lastError`.
    func refresh<T: Sendable>(_ get: @MainActor () async throws -> T, _ put: @MainActor (T) -> Void) async {
        do { try await readList(get, put) } catch {
            // A list this device may not see is no fault.
            if !AcornError.from(error).isDeviceLimit { report(error) }
        }
    }

    func take(bots list: [Bot]) { bots = list.sorted { $0.sortDate > $1.sortDate } }
    func take(approvals list: [ApprovalRequest]) { approvals = list.sorted { $0.createdAt > $1.createdAt } }
    func take(notifications list: [AcornNotification]) { notifications = list.sorted { $0.sortDate > $1.sortDate } }
    func take(skills list: [Skill]) { skills = list.sorted { $0.name.localizedStandardCompare($1.name) == .orderedAscending } }
    func take(pages list: [Page]) { pages = list.sorted { $0.updatedAt > $1.updatedAt } }

    /// After a reconnect or `resync`: reload lists and catch up open threads.
    /// Callers on the same connection share one run. One of a new connection
    /// waits for the run before it, whose answers may be older than the gap.
    public func resync() async {
        if let resyncing, resyncing.connection == connection { return await resyncing.task.value }
        let before = resyncing?.task
        let task = Task {
            await before?.value
            await reloadAll()
        }
        let mine = connection
        resyncing = (mine, task)
        await task.value
        if resyncing?.connection == mine { resyncing = nil }
    }

    private func reloadAll() async {
        await refreshAll()
        if mail != nil { try? await refreshMail() }
        if calendarAccounts != nil { await refreshCalendars() }
        for bot in chiefs.keys { try? await refreshChief(bot) }
        // A bot can be deleted while no event reaches this app.
        sides = sides.filter { bot($0.key) != nil }
        for botId in sides.keys { await loadSide(botId: botId) }
        for thread in threads.values { await thread.catchUp() }
        await meetings.resync()
    }

    public func report(_ error: any Error) {
        let e = AcornError.from(error)
        if e.code == "cancelled" { return }
        lastError = e
    }

    /// Asks for something a server that stops refuses, and asks again when a
    /// server answers; `waits` is called once, before the first wait. Only a
    /// refusal is repeated: after a connection that broke off nobody knows
    /// whether it was done.
    public func acrossRestart<T>(waits: () -> Void = {}, _ ask: () async throws -> T) async throws -> T {
        let tries = 7 // about two minutes
        var attempt = 0
        while true {
            do { return try await ask() } catch let e as AcornError where e.isStopping && attempt < tries {
                if attempt == 0 { waits() }
                repeat {
                    try await Task.sleep(for: .seconds(outbox.backoff.delay(attempt: attempt)))
                    attempt += 1
                } while await (try? api.info()) == nil && attempt < tries
            }
        }
    }

    /// The user has seen the last error.
    public func clearError() { lastError = nil }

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
    /// not on the server yet (see `Outbox`).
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
        case .unknown: return String(localized: "Unknown brain")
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
}

extension Array where Element: Identifiable {
    /// Replaces the element with the same id, or adds this one at the end.
    mutating func upsert(_ element: Element) {
        if let i = firstIndex(where: { $0.id == element.id }) { self[i] = element } else { append(element) }
    }

    /// Changes the element with this id, if there is one.
    mutating func change(_ id: Element.ID, _ change: (inout Element) -> Void) {
        if let i = firstIndex(where: { $0.id == id }) { change(&self[i]) }
    }
}
