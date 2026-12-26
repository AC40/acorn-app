import Foundation
import Observation

extension AcornStore {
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

    /// Makes a bot with the routines of its template. The bot stays when a
    /// routine cannot be saved, and the user hears which one is missing.
    @discardableResult
    public func createBot(_ input: BotInput, routines: [RoutineInput] = []) async throws -> Bot {
        let bot = try await api.createBot(input)
        upsertBot(bot)
        var missing: [String] = [], reason: AcornError?
        for var routine in routines {
            routine.botId = bot.id
            do { try await saveRoutine(id: nil, routine) } catch {
                missing.append(String(localized: "“\(routine.name)”"))
                reason = AcornError.from(error)
            }
        }
        if let reason {
            report(AcornError(code: "routine_missing", message: String(localized: "\(bot.name) is there, but without \(missing.allOf)."), hint: String(localized: "\(reason.message) Add what is missing again in Routines.")))
        }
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
        await refresh({ try await self.api.botTemplates() }) { self.templates = $0 }
    }
}
