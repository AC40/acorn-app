import Foundation
import Observation

extension AcornStore {
    public func refreshTasks() async { await refresh({ try await self.api.tasks() }) { self.take(tasks: $0) } }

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

    public func tasks(ids: [String]) -> [BotTask] {
        let wanted = Dictionary(ids.enumerated().map { ($1, $0) }, uniquingKeysWith: { a, _ in a })
        return tasks.filter { wanted[$0.id] != nil }.sorted { wanted[$0.id]! < wanted[$1.id]! }
    }

    public func openTasks(chat ownerId: String) -> [BotTask] {
        tasks.filter { $0.state.isOpen && ($0.groupId ?? $0.botId) == ownerId }.reversed()
    }

    public var openTasks: [BotTask] { tasks.filter(\.state.isOpen) }

    public func loadBatch(_ batchId: String) async throws {
        for t in try await api.tasks(batch: batchId) { upsertTask(t) }
    }

    public func loadTask(_ id: String) async throws {
        do { upsertTask(try await api.task(id)) } catch {
            if AcornError.from(error).status == 404 { dropTask(id) }
            throw error
        }
    }

    public func stopTask(_ id: String) async throws { upsertTask(try await api.stopTask(id)) }
    public func retryTask(_ id: String) async throws { upsertTask(try await api.retryTask(id)) }

    public func stopTasks(chat ownerId: String) async throws {
        let open = openTasks(chat: ownerId)
        for batch in Set(open.map(\.batchId)) { try await stopTasks(batch: batch) }
    }

    public func stopTasks(batch batchId: String) async throws { try await api.stopTasks(batch: batchId) }

    public func deleteTask(_ id: String) async throws {
        do { try await api.deleteTask(id) } catch where AcornError.from(error).status == 404 {}
        dropTask(id)
    }

    public func deleteTasks(_ ids: [String]) async throws {
        var failed: AcornError?
        for id in ids {
            do { try await deleteTask(id) } catch {
                let e = AcornError.from(error)
                failed = failed ?? e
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
        guard task.updatedAt.timeIntervalSince(tasks[i].updatedAt) > -0.002 else { return }
        var task = task
        if task.usage == nil { task.usage = tasks[i].usage }
        tasks[i] = task
    }

    func dropTask(_ id: String) {
        tasks.removeAll { $0.id == id }
        deletedTasks.insert(id)
    }

    private static func sorted(_ list: [BotTask]) -> [BotTask] {
        list.sorted { ($0.createdAt, $0.id) > ($1.createdAt, $1.id) }
    }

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
