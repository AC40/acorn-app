import Foundation
import Observation

extension AcornStore {
    // MARK: Secrets, connections, devices

    public func refreshSecrets() async {
        await refresh({ try await self.api.secrets() }) { self.secrets = $0.sorted { $0.name < $1.name } }
    }

    public func saveSecret(id: String?, _ input: SecretInput) async throws {
        let s = if let id { try await api.updateSecret(id, input) } else { try await api.createSecret(input) }
        secrets.upsert(s)
        secrets.sort { $0.name < $1.name }
    }

    public func deleteSecret(_ id: String) async throws {
        try await api.deleteSecret(id)
        secrets.removeAll { $0.id == id }
    }

    public func refreshConnections() async {
        async let c: Void = refresh({ try await self.api.connections() }) { self.connections = $0 }
        async let t: Void = refresh({ try await self.api.connectionCatalog() }) { self.catalog = $0 }
        _ = await (c, t)
    }

    @discardableResult
    public func saveConnection(id: String?, _ input: ConnectionInput) async throws -> Connection {
        let c = if let id { try await api.updateConnection(id, input) } else { try await api.createConnection(input) }
        connections.upsert(c)
        return c
    }

    public func deleteConnection(_ id: String) async throws {
        try await api.deleteConnection(id)
        connections.removeAll { $0.id == id }
    }

    public func testConnection(_ id: String) async throws {
        let c = try await api.testConnection(id)
        connections.change(c.id) { $0 = c }
    }

    /// What the server says after a change of who may use something.
    func takeAccess(_ now: AccessResult) {
        if let c = now.connection { connections.change(c.id) { $0 = c } }
        if let s = now.secret { secrets.change(s.id) { $0 = s } }
        for b in now.bots where bot(b.id) != nil { upsertBot(b) }
    }

    // MARK: Channels

    public func refreshChannels() async { await refresh({ try await self.api.channels() }) { self.channels = $0 } }

    @discardableResult
    public func saveChannel(id: String?, _ input: ChannelInput) async throws -> Channel {
        let c = if let id { try await api.updateChannel(id, input) } else { try await api.createChannel(input) }
        channels.upsert(c)
        return c
    }

    public func deleteChannel(_ id: String) async throws {
        try await api.deleteChannel(id)
        channels.removeAll { $0.id == id }
    }

    @discardableResult
    public func newChannelLink(_ id: String) async throws -> Channel {
        let c = try await api.newChannelLink(id)
        channels.upsert(c)
        return c
    }

    public func unlinkChannelChat(_ id: String, chatId: String) async throws {
        channels.upsert(try await api.unlinkChannelChat(id, chatId: chatId))
    }

    public func testChannel(_ id: String) async throws -> ChannelTestResult {
        let r = try await api.testChannel(id)
        channels.upsert(r.channel)
        return r
    }

    public func channelSignIn(_ id: String, _ input: EmailInput) async throws {
        channels.upsert(try await api.channelSignIn(id, input))
    }

    public func refreshDevices() async {
        await refresh({ try await self.api.devices() }) { self.devices = $0 }
    }

    public func revokeDevice(_ id: String) async throws {
        try await api.revokeDevice(id)
        devices.removeAll { $0.id == id }
    }

    func take(_ device: Device) {
        if let i = devices.firstIndex(where: { $0.id == device.id }) { devices[i] = device }
    }

    /// This device was limited: what it may not see any more goes.
    func forgetSetup() {
        routines = []
        routineRuns = [:]
        eventCatalog = nil
        skills = []
        rules = []
        agents = []
        providers = []
        agentSettings = nil
        connections = []
        channels = []
        secrets = []
        devices.removeAll { $0.id != deviceId }
        apple = nil
        mail = nil
        calendarAccounts = nil
        backups = nil
        deletedThings = nil
        usageLimits = nil
        spending = nil
        botLimits = nil
        fileIndex = [:]
        meetings.forgetForRestore()
    }
}
