import Foundation
import Observation

extension AcornStore {
    // MARK: Brains

    /// What can think for a new bot, each with its first model: the agents, then the keys.
    public var readyBrains: [Brain] {
        brains.agents.map { .acp($0.id, model: $0.models.first?.id) } + brains.providers.map { .api($0.id, model: $0.models.first?.id) }
    }

    public func refreshAgents() async {
        async let a: Void = refresh({ try await self.api.agents() }) { self.agents = $0 }
        async let p: Void = refresh({ try await self.api.providers() }) { self.providers = $0 }
        async let b: Void = refreshBrains()
        _ = await (a, p, b)
    }

    public func refreshBrains() async {
        await refresh({ try await self.api.brains() }) { self.brains = $0 }
    }

    /// Removes an installed agent from the server (refused while a bot runs on it).
    public func uninstallAgent(_ id: String) async throws {
        try await api.uninstallAgent(id)
        await refreshAgents()
    }

    public func installAgent(_ id: String) async throws {
        agents.change(id) { $0.installing = true }
        do { try await api.installAgent(id) } catch {
            agents.change(id) { $0.installing = false }
            throw error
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
            throw error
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
        agents.change(id, change)
        brains.agents.change(id, change)
    }

    public func checkAgentUpdates() async throws {
        agents = try await api.checkAgentUpdates()
    }

    public func loadAgentSettings() async { await refresh({ try await self.api.agentSettings() }) { self.agentSettings = $0 } }

    public func saveAgentSettings(_ s: AgentSettings) async throws {
        let before = agentSettings
        agentSettings = s
        do { agentSettings = try await api.saveAgentSettings(s) } catch {
            agentSettings = before
            throw error
        }
    }

    // MARK: Favorite models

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
            throw error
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
            do {
                let flow = try await api.loginFlow(id)
                loginFlows[id] = flow
                if flow.state.isFinished {
                    if flow.state == .succeeded { await refreshAgents() }
                    return
                }
            } catch {
                let e = AcornError.from(error)
                // A server that started again has forgotten the sign-in: it can no longer be finished.
                if !Task.isCancelled, !e.canWait {
                    loginFlows[id]?.state = .failed
                    loginFlows[id]?.message = e.message
                    return
                }
            }
            try? await Task.sleep(for: .seconds(2))
        }
    }

    public func saveProvider(_ id: String, _ input: ProviderInput) async throws {
        providers.upsert(try await api.saveProvider(id, input))
        await refreshBrains()
    }

    public func deleteProvider(_ id: String) async throws {
        try await api.deleteProvider(id)
        providers.removeAll { $0.id == id }
        await refreshBrains()
    }

    // MARK: Usage

    /// Reads plan limits and balances. `force` asks the server to read them again now.
    public func loadUsageLimits(force: Bool = false) async throws {
        usageLimits = try await api.usageLimits(refresh: force)
    }
}
