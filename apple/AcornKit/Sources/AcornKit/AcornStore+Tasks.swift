import Foundation
import Observation

extension AcornStore {
    // MARK: Background tasks

    public func refreshTasks() async { await refresh({ try await self.api.tasks() }) { self.take(tasks: $0) } }

    /// Tasks loaded for older cards stay; what the server lists wins.
    func take(tasks list: [BotTask]) {
        let ids = Set(list.map(\.id))
        let older = tasks.filter { !ids.contains($0.id) && !$0.state.isOpen }
        tasks = Self.sorted(list + older)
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
        guard let list = try? await api.tasks(batch: batchId) else { return }
        for t in list { upsertTask(t) }
    }

    /// Reads one task with its usage.
    public func loadTask(_ id: String) async throws {
        do { upsertTask(try await api.task(id)) } catch {
            if AcornError.from(error).status == 404 { dropTask(id) }
            throw error
        }
    }

    public func stopTask(_ id: String) async throws { upsertTask(try await api.stopTask(id)) }
    public func retryTask(_ id: String) async throws { upsertTask(try await api.retryTask(id)) }

    /// Stops the open tasks of a chat.
    public func stopTasks(chat ownerId: String) async throws {
        let open = openTasks(chat: ownerId)
        for batch in Set(open.map(\.batchId)) { try await stopTasks(batch: batch) }
    }

    /// Stops the open tasks that were started together. The server stops the
    /// queued ones first: one by one, each stop would start the next.
    public func stopTasks(batch batchId: String) async throws { try await api.stopTasks(batch: batchId) }

    public func deleteTask(_ id: String) async throws {
        // Deleted on another device meanwhile: that is what was asked for.
        do { try await api.deleteTask(id) } catch where AcornError.from(error).status == 404 {}
        dropTask(id)
    }

    /// Deletes all it can and then throws the first error.
    public func deleteTasks(_ ids: [String]) async throws {
        var failed: AcornError?
        for id in ids {
            do { try await deleteTask(id) } catch {
                let e = AcornError.from(error)
                failed = failed ?? e
                // Nobody answers: the others would only wait for the same.
                if e.isConnectivity || e.isUnauthorized { break }
            }
        }
        if let failed { throw failed }
    }

    func upsertTask(_ task: BotTask) {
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

    func dropTask(_ id: String) {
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
}
