import Foundation

/// Shared items on disk, in the folder of the app and its extensions.
///
/// An item is saved here, with its files, before the first try to send it.
/// So neither a missing network nor a closed share sheet loses it: the app
/// sends what is left. Each item has a folder:
/// `Outbox/<id>/item.json` and `Outbox/<id>/<file id>`.
public struct ShareOutbox: Sendable {
    let space: SharedSpace

    public init(space: SharedSpace = .current) { self.space = space }

    private var folder: URL { space.root.appendingPathComponent("Outbox", isDirectory: true) }
    private var staging: URL { space.root.appendingPathComponent("Staging", isDirectory: true) }
    /// For the bodies of uploads. Its files are never needed twice.
    var scratch: URL { space.root.appendingPathComponent("Staging/Bodies", isDirectory: true) }

    private func folder(of id: String) -> URL { folder.appendingPathComponent(id, isDirectory: true) }
    private func manifest(of id: String) -> URL { folder(of: id).appendingPathComponent("item.json") }
    public func url(of file: ShareFile, in id: String) -> URL { folder(of: id).appendingPathComponent(file.id) }

    // MARK: Before sending

    /// Files of a share sheet that is open now.
    public struct Stage: Sendable {
        public let id: String
        public let folder: URL
        public func url(of file: ShareFile) -> URL { folder.appendingPathComponent(file.id) }

        /// Takes a file along. The bytes are copied (without using space
        /// twice where the disk can do that): the other app may delete its own.
        public func add(copying url: URL, name: String? = nil, mimeType: String? = nil) throws -> ShareFile {
            let name = Self.fileName(name ?? url.lastPathComponent)
            let values = try url.resourceValues(forKeys: [.fileSizeKey, .isDirectoryKey])
            guard values.isDirectory != true else {
                throw AcornError(code: "share_folder", message: "“\(name)” is a folder.", hint: "Compress it first, then share the ZIP file.")
            }
            try Self.check(size: values.fileSize ?? 0, name: name)
            let file = ShareFile(name: name, mimeType: mimeType ?? ShareFile.mimeType(of: name), size: values.fileSize ?? 0)
            do { try FileManager.default.copyItem(at: url, to: self.url(of: file)) } catch { throw Self.disk(error) }
            return file
        }

        public func add(_ data: Data, name: String, mimeType: String? = nil) throws -> ShareFile {
            let name = Self.fileName(name)
            try Self.check(size: data.count, name: name)
            let file = ShareFile(name: name, mimeType: mimeType ?? ShareFile.mimeType(of: name), size: data.count)
            do { try data.write(to: url(of: file), options: SharedSpace.writing) } catch { throw Self.disk(error) }
            return file
        }

        public func remove(_ file: ShareFile) { try? FileManager.default.removeItem(at: url(of: file)) }
        public func discard() { try? FileManager.default.removeItem(at: folder) }

        static func fileName(_ s: String) -> String {
            let n = s.replacingOccurrences(of: "/", with: "-").trimmingCharacters(in: .whitespacesAndNewlines)
            return n.isEmpty ? "file" : n
        }

        static func check(size: Int, name: String) throws {
            guard size <= APIClient.maxUploadBytes else {
                throw AcornError(code: "share_too_large", message: "“\(name)” is too large.", hint: "A file can have at most 100 MB.")
            }
        }

        static func disk(_ error: any Error) -> AcornError {
            if (error as NSError).code == NSFileWriteOutOfSpaceError {
                return AcornError(code: "disk", message: "There is no space left on this device.")
            }
            return AcornError.from(error)
        }
    }

    public func stage() throws -> Stage {
        let s = Stage(id: UUID().uuidString.lowercased(), folder: staging.appendingPathComponent(UUID().uuidString, isDirectory: true))
        try space.makeFolder(space.root)
        try space.makeFolder(s.folder)
        return s
    }

    // MARK: Items

    /// Keeps the item. From now on it is sent, whatever happens to this process.
    public func save(_ item: ShareItem, from stage: Stage) throws {
        do {
            try space.makeFolder(folder)
            try AcornJSON.encoder.encode(item).write(to: stage.folder.appendingPathComponent("item.json"), options: SharedSpace.writing)
            // One step: an item is there with all its files, or not at all.
            try FileManager.default.moveItem(at: stage.folder, to: folder(of: item.id))
        } catch { throw Stage.disk(error) }
    }

    /// All items, oldest first.
    public func items() -> [ShareItem] {
        let ids = (try? FileManager.default.contentsOfDirectory(atPath: folder.path)) ?? []
        return ids.compactMap(item).sorted { ($0.createdAt, $0.id) < ($1.createdAt, $1.id) }
    }

    public func item(_ id: String) -> ShareItem? {
        guard let data = try? Data(contentsOf: manifest(of: id)) else { return nil }
        return try? AcornJSON.decoder.decode(ShareItem.self, from: data)
    }

    /// Writes a changed item, but never brings a removed one back.
    func update(_ item: ShareItem) {
        guard FileManager.default.fileExists(atPath: manifest(of: item.id).path), let data = try? AcornJSON.encoder.encode(item) else { return }
        try? data.write(to: manifest(of: item.id), options: SharedSpace.writing)
    }

    public func remove(_ id: String) {
        // The list goes first: half a folder must not be read as an item.
        try? FileManager.default.removeItem(at: manifest(of: id))
        try? FileManager.default.removeItem(at: folder(of: id))
    }

    /// The user signed out of a server, or in again: its items cannot go anywhere.
    public func removeAll(account: String) { for i in items() where i.accountId == account { remove(i.id) } }

    /// Deletes what a share sheet left behind that was closed or stopped halfway.
    public func tidy(now: Date = Date(), olderThan age: TimeInterval = 86_400) {
        let fm = FileManager.default
        func old(_ url: URL) -> Bool {
            let date = (try? url.resourceValues(forKeys: [.contentModificationDateKey]))?.contentModificationDate
            return date.map { now.timeIntervalSince($0) > age } ?? false
        }
        for dir in [staging, scratch] {
            for url in (try? fm.contentsOfDirectory(at: dir, includingPropertiesForKeys: nil)) ?? [] where url != scratch && url.lastPathComponent != "Bodies" && old(url) {
                try? fm.removeItem(at: url)
            }
        }
        for url in (try? fm.contentsOfDirectory(at: folder, includingPropertiesForKeys: nil)) ?? []
        where !fm.fileExists(atPath: url.appendingPathComponent("item.json").path) && old(url) {
            try? fm.removeItem(at: url)
        }
    }

    // MARK: Who sends

    /// App and share sheet may both want to send an item. The one that has
    /// its claim does. A claim is a small file whose date is renewed while
    /// its owner works; an old one belongs to a process that ended. (No file
    /// lock: iOS ends an app that holds one when it goes to sleep.)
    static let claimLife: TimeInterval = 60

    func claim(_ id: String, now: Date = Date()) -> Claim? {
        let url = folder(of: id).appendingPathComponent("claim")
        let fm = FileManager.default
        if let date = (try? fm.attributesOfItem(atPath: url.path))?[.modificationDate] as? Date {
            guard abs(now.timeIntervalSince(date)) > Self.claimLife else { return nil }
            try? fm.removeItem(at: url)
        }
        let fd = open(url.path, O_CREAT | O_EXCL | O_WRONLY, 0o600)
        guard fd >= 0 else { return nil }
        close(fd)
        return Claim(url: url)
    }

    public func isBeingSent(_ id: String, now: Date = Date()) -> Bool {
        let url = folder(of: id).appendingPathComponent("claim")
        guard let date = (try? FileManager.default.attributesOfItem(atPath: url.path))?[.modificationDate] as? Date else { return false }
        return abs(now.timeIntervalSince(date)) <= Self.claimLife
    }

    final class Claim: Sendable {
        let url: URL
        private let beat: Task<Void, Never>

        init(url: URL) {
            self.url = url
            beat = Task {
                while !Task.isCancelled {
                    try? await Task.sleep(for: .seconds(ShareOutbox.claimLife / 4))
                    if Task.isCancelled { return }
                    try? FileManager.default.setAttributes([.modificationDate: Date()], ofItemAtPath: url.path)
                }
            }
        }

        func release() {
            beat.cancel()
            try? FileManager.default.removeItem(at: url)
        }
        deinit { beat.cancel() }
    }

    // MARK: Recents

    public var recents: ShareRecents { space.read(.recents) ?? ShareRecents() }
    public func noteUse(of chat: String) {
        var r = recents
        r.note(chat)
        space.write(r, to: .recents)
    }
}

/// Sends the items of the outbox.
public struct ShareSender: Sendable {
    public enum Outcome: Hashable, Sendable {
        /// The message's item id, to open it.
        case sent(String?)
        /// It stays and goes out later.
        case waiting(AcornError)
        /// The server said no; the user decides.
        case refused(AcornError)
        /// Another process sends it now, or it is gone.
        case busy
    }

    let space: SharedSpace
    let credentials: (any CredentialStore)?
    let transport: any HTTPTransport
    let files: any FileTransport
    public var outbox: ShareOutbox { ShareOutbox(space: space) }

    public init(space: SharedSpace = .current, credentials: (any CredentialStore)? = SharedCredentialStore.current,
                transport: any HTTPTransport = URLSessionTransport(), files: any FileTransport = URLSessionFileTransport()) {
        self.space = space
        self.credentials = credentials
        self.transport = transport
        self.files = files
    }

    /// - progress: 0…1 over all files.
    public func send(_ id: String, progress: @escaping @Sendable (Double) -> Void = { _ in }) async -> Outcome {
        guard let claim = outbox.claim(id) else { return .busy }
        defer { claim.release() }
        guard var item = outbox.item(id) else { return .busy }
        do {
            guard let account = credentials?.loadAccounts().first(where: { $0.id == item.accountId }) else {
                throw AcornError(code: "share_signed_out", message: "Acorn is not connected to this server now.", hint: "Open Acorn and pair it again.")
            }
            let api = APIClient(baseURL: account.serverURL, token: account.token, transport: transport)
            let sent = try await post(&item, api: api, progress: progress)
            outbox.remove(id)
            outbox.noteUse(of: item.chatId)
            return .sent(sent)
        } catch {
            let e = AcornError.from(error)
            // Stopped (the sheet was closed, the app went to sleep): not a failure.
            if e.code == "cancelled" { return .waiting(e) }
            item.tries += 1
            item.problem = .init(e, isFinal: !Self.canRetry(e))
            outbox.update(item)
            return Self.canRetry(e) ? .waiting(e) : .refused(e)
        }
    }

    /// The same try may work later: no network, a server that starts, a
    /// device that must be paired again.
    static func canRetry(_ e: AcornError) -> Bool {
        if e.isConnectivity || e.isUnauthorized { return true }
        guard let s = e.status else { return e.code == "share_signed_out" }
        return s >= 500 || s == 408 || s == 429
    }

    private func post(_ item: inout ShareItem, api: APIClient, progress: @escaping @Sendable (Double) -> Void) async throws -> String? {
        // The answer to an earlier try may have been lost on the way. An
        // older server would then make the message twice.
        if item.tries > 0, let page = try? await api.items(thread: item.threadId, limit: 100),
           let there = page.items.first(where: { $0.clientId == item.id }) { return there.id }
        try await uploadFiles(of: &item, api: api, progress: progress)
        do { return try await message(item, api: api).id } catch {
            // The server no longer has a file that was sent long ago.
            guard AcornError.from(error).status == 400, item.tries > 0, item.files.contains(where: { $0.ref != nil }) else { throw error }
            for i in item.files.indices { item.files[i].ref = nil }
            try await uploadFiles(of: &item, api: api, progress: progress)
            return try await message(item, api: api).id
        }
    }

    private func message(_ item: ShareItem, api: APIClient) async throws -> Item {
        let refs = item.files.compactMap(\.ref)
        // Tries count from here: this request may arrive although its answer does not.
        var tried = item
        tried.tries += 1
        outbox.update(tried)
        return try await api.sendMessage(thread: item.threadId, SendMessageRequest(text: item.text, attachments: refs.isEmpty ? nil : refs, clientId: item.id))
    }

    private func uploadFiles(of item: inout ShareItem, api: APIClient, progress: @escaping @Sendable (Double) -> Void) async throws {
        let total = Double(max(1, item.files.reduce(0) { $0 + max($1.size, 1) }))
        var done = Double(item.files.filter { $0.ref != nil }.reduce(0) { $0 + max($1.size, 1) })
        try space.makeFolder(outbox.scratch)
        for i in item.files.indices where item.files[i].ref == nil {
            try Task.checkCancellation()
            let f = item.files[i], before = done, share = Double(max(f.size, 1))
            progress(before / total)
            item.files[i].ref = try await api.upload(file: outbox.url(of: f, in: item.id), name: f.name, mimeType: f.mimeType, scratch: outbox.scratch, by: files) {
                progress((before + share * $0) / total)
            }
            done += share
            // Not again after a break.
            outbox.update(item)
        }
        progress(1)
    }

    /// Sends all that waits, one after another. Stops at the first sign that
    /// the server cannot be reached.
    @discardableResult
    public func sendWaiting() async -> [Outcome] {
        outbox.tidy()
        var out: [Outcome] = []
        for item in outbox.items() where item.isWaiting {
            if Task.isCancelled { break }
            let o = await send(item.id)
            out.append(o)
            if case .waiting(let e) = o, e.isConnectivity || e.code == "cancelled" { break }
        }
        return out
    }
}
