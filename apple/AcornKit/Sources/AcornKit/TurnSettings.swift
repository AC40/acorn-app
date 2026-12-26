import Foundation

extension AcornStore {
    // MARK: Turns that failed

    /// The bot goes on with the work of a failed turn.
    public func retry(_ item: Item) async throws { apply(.itemUpdated(try await api.retryItem(item.id))) }

    /// Goes on by itself when the limit starts again, or not.
    public func setAutoResume(_ item: Item, _ on: Bool) async throws { apply(.itemUpdated(try await api.setRecovery(item.id, auto: on))) }

    /// Reads the settings for turns that fail.
    public func loadTurnSettings() async { await refresh({ try await self.api.turnSettings() }) { self.turnSettings = $0 } }

    public func saveTurnSettings(_ s: TurnSettings) async throws {
        let before = turnSettings
        turnSettings = s
        do { turnSettings = try await api.saveTurnSettings(s) } catch {
            turnSettings = before
            throw AcornError.from(error)
        }
    }

    /// Whether an agent or provider can be used now (it is in the catalog of ready brains).
    public func isReady(_ brain: Brain) -> Bool {
        brain.kind == .acp ? brains.agents.contains { $0.id == brain.agentId } : brains.providers.contains { $0.id == brain.provider }
    }

    /// The brain that would stand in for a bot: its own choice, or the server's.
    public func fallbackBrain(for bot: Bot) -> Brain? {
        let brain: Brain? = switch bot.fallback?.mode ?? .default {
        case .off: nil
        case .own: bot.fallback?.brain
        case .default: turnSettings?.fallback
        }
        return brain.flatMap { $0.sameSource(as: bot.brain) && $0.model == bot.brain.model ? nil : $0 }
    }

    // MARK: Another brain

    /// What a switch loses.
    public func previewSwitch(botId: String, to brain: Brain) async throws -> SwitchPreview {
        do { return try await api.previewSwitch(bot: botId, to: brain) } catch { throw AcornError.from(error) }
    }
}
