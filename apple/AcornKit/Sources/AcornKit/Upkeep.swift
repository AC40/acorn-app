import Foundation

extension APIClient {
    public func backups() async throws -> BackupOverview { try await request(.get, "/api/backups") }
    public func startBackup() async throws -> BackupOverview { try await request(.post, "/api/backups", body: Empty()) }
    public func saveBackupSettings(_ s: BackupSettings) async throws -> BackupOverview { try await request(.patch, "/api/backups/settings", body: s) }
    public func cancelBackup() async throws { try await send(.post, "/api/backups/cancel", body: Empty()) }
    public func deleteBackup(_ id: String) async throws -> BackupOverview { try await request(.delete, "/api/backups/\(Self.esc(id))") }
    public func unlockBackup(_ id: String, password: String) async throws -> Backup {
        struct Body: Encodable { var password: String }
        return try await request(.post, "/api/backups/\(Self.esc(id))/unlock", body: Body(password: password), timeout: 3600)
    }
    public func restoreBackup(_ id: String) async throws -> BackupOverview {
        struct Body: Encodable { var confirm = true }
        return try await request(.post, "/api/backups/\(Self.esc(id))/restore", body: Body())
    }
    public func storage() async throws -> ServerStorage { try await request(.get, "/api/storage") }

    public func downloadBackup(_ backup: Backup, password: String, to folder: URL, progress: @escaping @MainActor (Double) -> Void) async throws -> URL {
        struct Body: Encodable { var password: String }
        let req = try makeRequest(.post, "/api/backups/\(Self.esc(backup.id))/download", body: AcornJSON.encoder.encode(Body(password: password)))
        let size = Double(max(backup.size, 1))
        let watcher = DownloadWatcher { bytes in Task { @MainActor in progress(min(1, Double(bytes) / size)) } }
        let file = try await download(req, watcher: watcher) { _ in folder.appendingPathComponent("Acorn \(backup.id).acornbackup") }
        try? FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: file.path)
        return file
    }

    public func uploadBackup(_ file: URL, by files: any FileTransport = URLSessionFileTransport(configuration: patient),
                             progress: @escaping @MainActor (Double) -> Void) async throws -> Backup {
        try needsServer()
        var req = try makeRequest(.post, "/api/backups/upload")
        req.setValue("application/octet-stream", forHTTPHeaderField: "Content-Type")
        req.timeoutInterval = 3600
        do {
            let (data, response) = try await files.upload(addressed(req), file: file) { part in Task { @MainActor in progress(part) } }
            guard (200..<300).contains(response.statusCode) else { throw AcornError.answer(status: response.statusCode, body: data) }
            return try Self.read(data)
        } catch { throw AcornError.from(error) }
    }

    @Sendable public static func patient() -> URLSessionConfiguration {
        let c = URLSessionConfiguration.ephemeral
        c.timeoutIntervalForRequest = 3600
        return c
    }

    public func instructionHistory(bot: String) async throws -> [InstructionVersion] {
        try await request(.get, "/api/bots/\(Self.esc(bot))/instructions/history")
    }
    public func restoreInstructions(bot: String, version: Int) async throws -> Bot {
        struct Body: Encodable { var version: Int }
        return try await request(.post, "/api/bots/\(Self.esc(bot))/instructions/restore", body: Body(version: version))
    }

    public func memoryReach(bot: String) async throws -> MemoryReach { try await request(.get, "/api/bots/\(Self.esc(bot))/memory-reach") }

    public func searchFiles(root: FileRoot, _ text: String, contents: Bool, path: String = "/", limit: Int = 200) async throws -> FileSearchPage {
        try await request(.get, "/api/files/search", query: [
            .init(name: "root", value: root.queryValue), .init(name: "q", value: text), .init(name: "contents", value: contents ? "true" : "false"),
            .init(name: "path", value: path), .init(name: "limit", value: String(limit)),
        ])
    }
}

extension AcornStore {
    public func refreshBackups() async throws {
        setBackups(try await api.backups())
    }

    public func setBackups(_ o: BackupOverview) {
        backups = o
        if let d = o.disk { disk = d }
    }

    func backupsChanged() {
        guard backups != nil, backupsReader == nil else { return }
        backupsReader = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(120))
            self?.backupsReader = nil
            try? await self?.refreshBackups()
        }
    }

    func noticeRestore(_ id: String?) {
        let before = restoreId
        restoreId = .some(id)
        if let before, before != id { forgetForRestore() }
        if backups != nil { Task { try? await refreshBackups() } }
    }
}

extension AcornStore {
    @discardableResult
    public func restoreInstructions(bot id: String, version: Int) async throws -> Bot {
        let bot = try await api.restoreInstructions(bot: id, version: version)
        upsertBot(bot)
        return bot
    }
}
