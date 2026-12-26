import Foundation
import Observation

extension AcornStore {
    // MARK: Routines

    public func refreshRoutines() async {
        await refresh({ try await self.api.routines() }) { self.routines = $0 }
    }

    @discardableResult
    public func saveRoutine(id: String?, _ input: RoutineInput) async throws -> Routine {
        let r = if let id { try await api.updateRoutine(id, input) } else { try await api.createRoutine(input) }
        routines.upsert(r)
        return r
    }

    public func setRoutineEnabled(_ routine: Routine, _ enabled: Bool) async {
        routines.change(routine.id) { $0.enabled = enabled }
        do {
            let r = try await api.setRoutineEnabled(routine.id, enabled)
            routines.change(r.id) { $0 = r }
        } catch {
            routines.change(routine.id) { $0.enabled = !enabled }
            report(error)
        }
    }

    public func deleteRoutine(_ id: String) async throws {
        try await api.deleteRoutine(id)
        routines.removeAll { $0.id == id }
        routineRuns[id] = nil
    }

    /// Loads a routine's run history (live updates come with `routine.run`).
    public func refreshRuns(_ routineId: String) async {
        await refresh({ try await self.api.routineRuns(routineId) }) { self.routineRuns[routineId] = $0 }
    }

    public func forgetReports(_ id: String) async throws {
        try await api.forgetRoutineReports(id)
        routines.change(id) { $0.reportCount = 0 }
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

    public func refreshEventCatalog() async {
        await refresh({ try await self.api.eventCatalog() }) { self.eventCatalog = $0 }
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

    /// The address of an app's webhook, with this server in front of a path.
    public func fullURL(_ path: String) -> String { ServerAddress.full(path, server: account.serverURL) }

    /// The address a webhook trigger is called at, with this server in front
    /// of a bare path.
    public func webhookURL(_ info: WebhookInfo) -> String { info.fullURL(server: account.serverURL) }

    func mergeRun(_ run: RoutineRun) {
        guard var list = routineRuns[run.routineId] else { return }
        list.upsert(run)
        list.sort { ($0.startedAt, $0.id) > ($1.startedAt, $1.id) }
        routineRuns[run.routineId] = Array(list.prefix(50))
    }
}
