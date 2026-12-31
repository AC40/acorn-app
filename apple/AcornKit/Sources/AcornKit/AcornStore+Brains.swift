import Foundation
import Observation

extension AcornStore {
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

    public func isFavorite(_ brain: Brain) -> Bool {
        guard let list = brains.favorites, let model = FavoriteModel(brain) else { return false }
        return list.contains(model)
    }

    public func setFavorite(_ brain: Brain, _ on: Bool) async throws {
        guard let model = FavoriteModel(brain), var list = brains.favorites, list.contains(model) != on else { return }
        if on { list.append(model) } else { list.removeAll { $0 == model } }
        brains.favorites = list
        do { brains.favorites = try await api.setFavorite(model, on) } catch {
            if on { brains.favorites?.removeAll { $0 == model } } else { brains.favorites?.append(model) }
            throw error
        }
    }

    public func startLogin(agentId: String, methodId: String? = nil) async throws -> LoginFlow {
        let flow = try await api.startLogin(agent: agentId, methodId: methodId)
        loginFlows[flow.id] = flow
        return flow
    }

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
                if !Task.isCancelled, !e.canWait {
                    loginFlows[id]?.state = .failed
                    loginFlows[id]?.message = e.message
                    return
                }
            }
            try? await Task.sleep(for: .seconds(2))
        }
    }

    @discardableResult
    public func saveProvider(_ id: String, _ input: ProviderInput) async throws -> ProviderInfo {
        let wasThere = providers.contains { $0.id == id }
        let saved = try await api.saveProvider(id, input)
        if let format = input.kind, saved.kind != format {
            if wasThere { providers.upsert(saved) } else { try? await api.deleteProvider(id) }
            throw await api.versionMismatch()
        }
        providers.upsert(saved)
        await refreshBrains()
        return providers.first { $0.id == id } ?? saved
    }

    public func deleteProvider(_ id: String) async throws {
        try await api.deleteProvider(id)
        providers.removeAll { $0.id == id }
        await refreshBrains()
    }

    public func loadUsageLimits(force: Bool = false) async throws {
        usageLimits = try await api.usageLimits(refresh: force)
    }
}
