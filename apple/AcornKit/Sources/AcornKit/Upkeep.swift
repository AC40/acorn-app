import Foundation

// Backups, instruction history, memory reach and file search: the calls and
// what the store keeps of them.

extension APIClient {
    // Backups
    public func backups() async throws -> BackupOverview { try await request(.get, "/api/backups") }
    public func startBackup() async throws -> BackupOverview { try await request(.post, "/api/backups", body: Empty()) }
    public func saveBackupSettings(_ s: BackupSettings) async throws -> BackupOverview { try await request(.patch, "/api/backups/settings", body: s) }
    public func cancelBackup() async throws { try await send(.post, "/api/backups/cancel", body: Empty()) }
    public func deleteBackup(_ id: String) async throws -> BackupOverview { try await request(.delete, "/api/backups/\(Self.esc(id))") }
    public func unlockBackup(_ id: String, password: String) async throws -> Backup {
        struct Body: Encodable { var password: String }
        var req = try makeRequest(.post, "/api/backups/\(Self.esc(id))/unlock", body: AcornJSON.encoder.encode(Body(password: password)))
        req.timeoutInterval = 3600 // the whole file is read
        do { return try AcornJSON.decoder.decode(Backup.self, from: await raw(req)) } catch { throw AcornError.from(error) }
    }
    /// Replaces everything on the server; the server makes a safety copy first.
    public func restoreBackup(_ id: String) async throws -> BackupOverview {
        struct Body: Encodable { var confirm = true }
        return try await request(.post, "/api/backups/\(Self.esc(id))/restore", body: Body())
    }
    public func storage() async throws -> ServerStorage { try await request(.get, "/api/storage") }

    /// Saves a backup in a file next to `folder`'s other files. With a
    /// password it is encrypted on the way. `size` is about what comes.
    public func downloadBackup(_ backup: Backup, password: String, to folder: URL, progress: @escaping @MainActor (Double) -> Void) async throws -> URL {
        struct Body: Encodable { var password: String }
        var req = try makeRequest(.post, "/api/backups/\(Self.esc(backup.id))/download", body: AcornJSON.encoder.encode(Body(password: password)))
        req.timeoutInterval = 3600
        let watcher = TransferWatcher()
        let poll = watcher.poll { task in Double(task.countOfBytesReceived) / Double(max(backup.size, 1)) } to: { progress($0) }
        defer { poll.cancel() }
        do {
            let (temp, response) = try await URLSession.shared.download(for: req, delegate: watcher)
            defer { try? FileManager.default.removeItem(at: temp) }
            try Self.check(response, data: { (try? Data(contentsOf: temp)) ?? Data() })
            let name = "Acorn \(backup.id).acornbackup"
            let out = folder.appendingPathComponent(name)
            try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
            try? FileManager.default.removeItem(at: out)
            try FileManager.default.moveItem(at: temp, to: out)
            // It holds secrets: nobody else on this device reads it.
            try? FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: out.path)
            return out
        } catch { throw AcornError.from(error) }
    }

    /// Sends a backup file to the server; it is not put back yet.
    public func uploadBackup(_ file: URL, progress: @escaping @MainActor (Double) -> Void) async throws -> Backup {
        var req = try makeRequest(.post, "/api/backups/upload")
        req.setValue("application/octet-stream", forHTTPHeaderField: "Content-Type")
        req.timeoutInterval = 3600
        let watcher = TransferWatcher()
        let poll = watcher.poll { task in Double(task.countOfBytesSent) / Double(max(task.countOfBytesExpectedToSend, 1)) } to: { progress($0) }
        defer { poll.cancel() }
        do {
            let (data, response) = try await URLSession.shared.upload(for: req, fromFile: file, delegate: watcher)
            try Self.check(response, data: { data })
            return try AcornJSON.decoder.decode(Backup.self, from: data)
        } catch { throw AcornError.from(error) }
    }

    static func check(_ response: URLResponse, data: () -> Data) throws {
        guard let http = response as? HTTPURLResponse else { throw URLError(.badServerResponse) }
        guard !(200..<300).contains(http.statusCode) else { return }
        if let env = try? AcornJSON.decoder.decode(ErrorEnvelope.self, from: data()) {
            throw AcornError(code: env.error.code, message: env.error.message, hint: env.error.hint, status: http.statusCode)
        }
        throw AcornError.httpStatus(http.statusCode)
    }

    // Instructions
    public func instructionHistory(bot: String) async throws -> [InstructionVersion] {
        try await request(.get, "/api/bots/\(Self.esc(bot))/instructions/history")
    }
    public func restoreInstructions(bot: String, version: Int) async throws -> Bot {
        struct Body: Encodable { var version: Int }
        return try await request(.post, "/api/bots/\(Self.esc(bot))/instructions/restore", body: Body(version: version))
    }

    // Memory
    public func memoryReach(bot: String) async throws -> MemoryReach { try await request(.get, "/api/bots/\(Self.esc(bot))/memory-reach") }

    // Files
    public func searchFiles(root: FileRoot, _ text: String, contents: Bool, path: String = "/", limit: Int = 200) async throws -> FileSearchPage {
        try await request(.get, "/api/files/search", query: [
            .init(name: "root", value: root.queryValue), .init(name: "q", value: text), .init(name: "contents", value: contents ? "true" : "false"),
            .init(name: "path", value: path), .init(name: "limit", value: String(limit)),
        ])
    }
}

/// Reads the progress of one transfer a few times a second.
private final class TransferWatcher: NSObject, URLSessionTaskDelegate, @unchecked Sendable {
    private let lock = NSLock()
    private var task: URLSessionTask?

    func urlSession(_ session: URLSession, didCreateTask task: URLSessionTask) {
        lock.withLock { self.task = task }
    }

    func poll(_ read: @escaping @Sendable (URLSessionTask) -> Double, to tell: @escaping @MainActor (Double) -> Void) -> Task<Void, Never> {
        Task { @MainActor in
            while !Task.isCancelled {
                if let t = lock.withLock({ task }) { tell(min(1, max(0, read(t)))) }
                try? await Task.sleep(for: .milliseconds(200))
            }
        }
    }
}

extension AcornStore {
    /// Reads the backups. An older server has none: the error says so.
    public func refreshBackups() async throws {
        let o = try await api.backups()
        backups = o
        if let d = o.disk { disk = d }
    }

    public func setBackups(_ o: BackupOverview) {
        backups = o
        if let d = o.disk { disk = d }
    }

    /// Events come several times a second while one is made: one read at a time.
    func backupsChanged() {
        guard backups != nil, backupsReader == nil else { return }
        backupsReader = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(120))
            self?.backupsReader = nil
            try? await self?.refreshBackups()
        }
    }

    /// `hello` names the last backup that was put back. The first one only
    /// says where this app starts.
    func noticeRestore(_ id: String?) {
        let before = restoreId
        restoreId = .some(id)
        if let before, before != id { forgetForRestore() }
        if backups != nil { Task { try? await refreshBackups() } }
    }
}

extension AcornStore {
    /// Brings back a version of a bot's instructions.
    @discardableResult
    public func restoreInstructions(bot id: String, version: Int) async throws -> Bot {
        let bot = try await api.restoreInstructions(bot: id, version: version)
        upsertBot(bot)
        return bot
    }
}
