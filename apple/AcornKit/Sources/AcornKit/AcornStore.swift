import Foundation
import Observation

@MainActor
@Observable
public final class AcornStore {
    public let account: ServerAccount
    public let api: APIClient

    public internal(set) var serverInfo: ServerInfo?
    public internal(set) var deviceId: String
    public internal(set) var bots: [Bot] = []
    public internal(set) var groups: [BotGroup] = []
    public internal(set) var approvals: [ApprovalRequest] = []
    public internal(set) var unconfirmedAnswers: Set<String> = []
    public internal(set) var notifications: [AcornNotification] = []
    public internal(set) var chatList = ChatList()
    @ObservationIgnored var savedChatList = ChatList()
    @ObservationIgnored var openChatListChanges = 0
    public internal(set) var deletedThings: [DeletedThing]?
    var memoryTicks: [String: Int] = [:]
    var sharedMemoryTick = 0
    public internal(set) var backups: BackupOverview?
    public internal(set) var disk: ServerDisk?
    @ObservationIgnored var restoreId: String??
    @ObservationIgnored var accessChange: Task<Void, any Error>?
    @ObservationIgnored var backupsReader: Task<Void, Never>?
    public internal(set) var routines: [Routine] = []
    public internal(set) var routineRuns: [String: [RoutineRun]] = [:]
    public internal(set) var eventCatalog: EventCatalog?
    public internal(set) var tasks: [BotTask] = []
    public internal(set) var deletedTasks: Set<String> = []
    public internal(set) var sides: [String: SideChat] = [:]
    public internal(set) var turnSettings: TurnSettings?
    public internal(set) var spending: Spending?
    public internal(set) var botLimits: BotLimitsState?
    var featureStates: FeatureStates?
    public internal(set) var deviceRights: DeviceRights?
    public internal(set) var agents: [AgentInfo] = []
    public internal(set) var providers: [ProviderInfo] = []
    public internal(set) var brains = BrainCatalog()
    public internal(set) var agentSettings: AgentSettings?
    public internal(set) var templates: [BotTemplate] = []
    public internal(set) var connections: [Connection] = []
    public internal(set) var catalog: [ConnectionTemplate] = []
    public internal(set) var channels: [Channel] = []
    public internal(set) var secrets: [Secret] = []
    public internal(set) var rules: [ApprovalRule] = []
    public internal(set) var declinedSuggestions: Set<String> = []
    @ObservationIgnored public var ownerCheck: OwnerCheck?
    public internal(set) var devices: [Device] = []
    public internal(set) var loginFlows: [String: LoginFlow] = [:]
    public internal(set) var skills: [Skill] = []
    public internal(set) var usageLimits: [ProviderLimits]?
    public internal(set) var usageTick = 0
    public internal(set) var pages: [Page] = []
    public internal(set) var deletedPages: Set<String> = []
    public internal(set) var agentCommands: [String: [AgentCommand]] = [:]

    public private(set) var streamState: StreamState = .idle
    public internal(set) var hasLoaded = false
    @ObservationIgnored private var needsRefresh = false
    @ObservationIgnored var listReads = 0
    @ObservationIgnored var eventsWhileReading: [ServerEvent] = []
    @ObservationIgnored private var connection = 0
    @ObservationIgnored private var firstLoad: Task<Void, Never>?
    @ObservationIgnored private var resyncing: (connection: Int, task: Task<Void, Never>)?
    @ObservationIgnored public var onRefreshed: (() -> Void)?
    public private(set) var isRefreshing = false
    public private(set) var lastError: AcornError?
    public private(set) var lastErrorIsLostLoad = false
    public private(set) var errorReports = 0

    public internal(set) var addresses = ServerAddresses()
    public internal(set) var addressInUse: URL?
    @ObservationIgnored public var onAddresses: ((ServerAddresses) -> Void)?

    @ObservationIgnored public var computerExecutor: (any ComputerExecutor)?
    public internal(set) var computerCapabilities: ComputerCapabilities?
    public internal(set) var activeComputerRequests: [ActiveComputerRequest] = []
    @ObservationIgnored var computerTasks: [String: Task<Void, Never>] = [:]
    @ObservationIgnored var computerThreads: [String: (bot: String, at: Date)] = [:]

    @ObservationIgnored public var appleHost: (any AppleDataHost)? { didSet { connectAppleHost() } }
    public internal(set) var apple: AppleOverview?
    public internal(set) var mail: MailOverview?
    public internal(set) var calendarAccounts: CalendarOverview?
    @ObservationIgnored var appleTasks: [String: Task<Void, Never>] = [:]

    @ObservationIgnored private(set) var stream: EventStream?
    @ObservationIgnored var streamBackoff = Backoff()
    @ObservationIgnored private var zoneObserver: NSObjectProtocol?
    @ObservationIgnored private var reportedZone: String?
    @ObservationIgnored var threads: [String: ThreadStore] = [:]
    @ObservationIgnored public var threadCacheDirectory: URL?
    @ObservationIgnored public var outboxDirectory: URL?
    @ObservationIgnored public private(set) lazy var outbox = Outbox(store: self, directory: outboxDirectory)
    @ObservationIgnored private(set) lazy var openDrafts = OpenDrafts(url: outboxDirectory?.appendingPathComponent("drafts.json"))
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
        api.route?.onAnswer = { [weak self] in Task { @MainActor in self?.stream?.serverAnswered() } }
        api.route?.onFailure = { [weak self] in Task { @MainActor in self?.stream?.requestFailed() } }
        featureStates = Self.keptFeatures(account.id)
        deviceRights = Self.keptRights(account.id)
    }

    public func start() {
        guard stream == nil else { return }
        let s = EventStream(api: api, backoff: streamBackoff)
        s.onEvent = { [weak self] env in self?.apply(env.event, replayed: env.replayed) }
        s.onStateChange = { [weak self] state in
            self?.streamState = state
            if state == .connected {
                self?.settleConnectionError()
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
            if needsRefresh, streamState == .connected { await resync() }
        }
        zoneObserver = NotificationCenter.default.addObserver(forName: .NSSystemTimeZoneDidChange, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { self?.reportTimeZone() }
        }
    }

    func connected(isReconnect: Bool) {
        connection += 1
        sendAppleReport()
        if let caps = computerCapabilities { stream?.send(.computerStatus(caps)) }
        reportTimeZone()
        if isReconnect || needsRefresh { Task { await resync() } }
    }

    public func startDemo() async {
        streamState = .connected
        await refreshAll()
    }

    private func reportTimeZone() {
        let zone = TimeZone.current.identifier
        guard zone != reportedZone else { return }
        Task {
            do {
                try await api.updateThisDevice(DevicePatch(timezone: zone))
                reportedZone = zone
            } catch {
            }
        }
    }

    public func saveDrafts() { openDrafts.save() }

    public func stop() {
        firstLoad?.cancel()
        resyncing?.task.cancel()
        onRefreshed = nil
        meetings.saveAndStopWriting()
        for t in threads.values { t.saveCacheSoon() }
        threadCacheDirectory = nil
        ThreadCacheWriter.finish()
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

    public func refreshAll() async {
        isRefreshing = true
        defer { isRefreshing = false }
        let features = Task { await loadFeatures() }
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
        async let chatList = load({ try await self.api.chatList() }) { self.take(chatList: $0) }
        async let tasks = load({ try await self.api.tasks() }) { self.take(tasks: $0) }
        async let turns = load({ try await self.api.turnSettings() }) { self.turnSettings = $0 }
        let botsProblem = await bots
        let others = await [features.value, info, approvals, notes, routines, brains, skills, groups, pages, apple, chatList, tasks, turns]
        let problem = botsProblem ?? others.compactMap { $0 }.first
        needsRefresh = problem != nil
        if let problem { report(problem, inBackground: true) }
        if botsProblem == nil { onRefreshed?() }
    }

    func readList<T: Sendable>(_ get: @MainActor () async throws -> T, _ put: @MainActor (T) -> Void) async throws {
        listReads += 1
        defer {
            listReads -= 1
            if listReads == 0 { eventsWhileReading = [] }
        }
        put(try await get())
        for event in eventsWhileReading { applyToLists(event) }
    }

    func refresh<T: Sendable>(_ get: @MainActor () async throws -> T, _ put: @MainActor (T) -> Void) async {
        do { try await readList(get, put) } catch {
            if !AcornError.from(error).isDeviceLimit { report(error, inBackground: true) }
        }
    }

    func take(bots list: [Bot]) { bots = list.sorted { $0.sortDate > $1.sortDate } }
    func take(approvals list: [ApprovalRequest]) { approvals = list.sorted { $0.createdAt > $1.createdAt } }
    func take(notifications list: [AcornNotification]) { notifications = list.sorted { $0.sortDate > $1.sortDate } }
    func take(skills list: [Skill]) { skills = list.sorted { $0.name.localizedStandardCompare($1.name) == .orderedAscending } }
    func take(chatList list: ChatList) {
        chatList = list
        savedChatList = list
    }
    func take(pages list: [Page]) { pages = list.sorted { $0.updatedAt > $1.updatedAt } }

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
        sides = sides.filter { bot($0.key) != nil }
        for botId in sides.keys { await loadSide(botId: botId) }
        for thread in threads.values { await thread.catchUp() }
        await meetings.resync()
        memoryChanged(nil)
    }

    public func report(_ error: any Error, inBackground: Bool = false) {
        let e = AcornError.from(error)
        if e.code == "cancelled" { return }
        let isLostLoad = inBackground && e.isLostConnection
        if isLostLoad, lastError != nil, !lastErrorIsLostLoad { return }
        lastErrorIsLostLoad = isLostLoad
        lastError = e
        errorReports += 1
    }

    public func acrossRestart<T>(waits: () -> Void = {}, _ ask: () async throws -> T) async throws -> T {
        let tries = 7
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

    public func clearError() { lastError = nil }

    private func settleConnectionError() {
        guard lastError?.isLostConnection == true else { return }
        lastError = lastErrorIsLostLoad ? nil : .unfinished
    }

    func forgetForRestore() {
        deletedTasks = []
        deletedPages = []
        routineRuns = [:]
        agentCommands = [:]
        fileIndex = [:]
        loginFlows = [:]
        sides = [:]
        tasks = []
        memoryChanged(nil)
        if let dir = threadCacheDirectory { try? FileManager.default.removeItem(at: dir) }
        for thread in threads.values { thread.forgetForRestore() }
        meetings.forgetForRestore()
        Task { await resync() }
    }

    public func bot(_ id: String?) -> Bot? {
        guard let id else { return nil }
        return bots.first { $0.id == id || $0.handle == id }
    }

    public func thread(for bot: Bot) -> ThreadStore {
        if let t = threads[bot.threadId] { return t }
        if let side = SideChat(draftThread: bot.threadId) { return thread(for: side) }
        let t = ThreadStore(threadId: bot.threadId, botId: bot.id, store: self)
        threads[bot.threadId] = t
        t.restoreCache()
        t.outboxChanged()
        return t
    }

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

    func threadIfOpen(_ threadId: String) -> ThreadStore? { threads[threadId] }

    public func members(of group: BotGroup) -> [Bot] { group.memberIds.compactMap { bot($0) } }

    public func groups(of botId: String) -> [BotGroup] { groups.filter { $0.memberIds.contains(botId) } }

    public func keepsUnread(thread id: String) -> Bool { threads[id]?.keepsUnread ?? false }

    public var chats: [ChatEntry] {
        (bots.map(ChatEntry.bot) + groups.map(ChatEntry.group))
            .sorted { $0.sortDate > $1.sortDate }
    }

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
    public func pendingApprovals(thread threadId: String) -> [ApprovalRequest] { pendingApprovals.filter { $0.threadId == threadId } }

    public func agent(_ id: String?) -> AgentInfo? {
        guard let id else { return nil }
        return brains.agents.first { $0.id == id } ?? agents.first { $0.id == id }
    }

    public func provider(_ id: String?) -> ProviderInfo? {
        guard let id else { return nil }
        return brains.providers.first { $0.id == id } ?? providers.first { $0.id == id }
    }

    public func models(for brain: Brain) -> [ModelInfo] {
        brain.kind == .acp ? agent(brain.agentId)?.models ?? [] : provider(brain.provider)?.models ?? []
    }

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

    public func shortModelName(for brain: Brain) -> String? {
        modelName(for: brain).map { name in
            BrainNames.short(name, description: models(for: brain).first { $0.id == brain.model }?.description)
        }
    }

    public func addEventListener(_ listener: @escaping (ServerEvent) -> Void) -> UUID {
        let id = UUID()
        eventListeners[id] = listener
        return id
    }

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
    mutating func upsert(_ element: Element) {
        if let i = firstIndex(where: { $0.id == element.id }) { self[i] = element } else { append(element) }
    }

    mutating func change(_ id: Element.ID, _ change: (inout Element) -> Void) {
        if let i = firstIndex(where: { $0.id == id }) { change(&self[i]) }
    }
}
