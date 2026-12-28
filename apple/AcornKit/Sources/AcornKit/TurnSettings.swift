import Foundation

extension AcornStore {
    public func retry(_ item: Item) async throws { apply(.itemUpdated(try await api.retryItem(item.id))) }

    public func setAutoResume(_ item: Item, _ on: Bool) async throws { apply(.itemUpdated(try await api.setRecovery(item.id, auto: on))) }

    public func loadTurnSettings() async { await refresh({ try await self.api.turnSettings() }) { self.turnSettings = $0 } }

    public func saveTurnSettings(_ s: TurnSettings) async throws {
        let before = turnSettings
        turnSettings = s
        do { turnSettings = try await api.saveTurnSettings(s) } catch {
            turnSettings = before
            throw AcornError.from(error)
        }
    }

    public func isReady(_ brain: Brain) -> Bool {
        brain.kind == .acp ? brains.agents.contains { $0.id == brain.agentId } : brains.providers.contains { $0.id == brain.provider }
    }

    public func fallbackBrain(for bot: Bot) -> Brain? {
        let brain: Brain? = switch bot.fallback?.mode ?? .default {
        case .off: nil
        case .own: bot.fallback?.brain
        case .default: turnSettings?.fallback
        }
        return brain.flatMap { $0.sameSource(as: bot.brain) && $0.model == bot.brain.model ? nil : $0 }
    }

    public func previewIfContextIsLost(botId: String, to brain: Brain) async throws -> SwitchPreview? {
        let preview = try await previewSwitch(botId: botId, to: brain)
        return preview.losesContext ? preview : nil
    }

    public func previewSwitch(botId: String, to brain: Brain) async throws -> SwitchPreview {
        do { return try await api.previewSwitch(bot: botId, to: brain) } catch { throw AcornError.from(error) }
    }
}
