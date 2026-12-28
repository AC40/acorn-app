import Foundation

public struct ShareOutbox: Sendable {
    let space: SharedSpace

    public init(space: SharedSpace = .current) { self.space = space }

    private var folder: URL { space.root.appendingPathComponent("Outbox", isDirectory: true) }
    private var staging: URL { space.root.appendingPathComponent("Staging", isDirectory: true) }
    var scratch: URL { space.root.appendingPathComponent("Staging/Bodies", isDirectory: true) }

    private func folder(of id: String) -> URL { folder.appendingPathComponent(id, isDirectory: true) }
    private func manifest(of id: String) -> URL { folder(of: id).appendingPathComponent("item.json") }
    public func url(of file: ShareFile, in id: String) -> URL { folder(of: id).appendingPathComponent(file.id) }

    public struct Stage: Sendable {
        public let id: String
        public let folder: URL
        public func url(of file: ShareFile) -> URL { folder.appendingPathComponent(file.id) }

        public func add(copying url: URL, name: String? = nil, mimeType: String? = nil) throws -> ShareFile {
            let name = Self.fileName(name ?? url.lastPathComponent)
            let values = try url.resourceValues(forKeys: [.fileSizeKey, .isDirectoryKey])
            guard values.isDirectory != true else {
                throw AcornError(code: "share_folder", message: String(localized: "“\(name)” is a folder."), hint: String(localized: "Compress it first, then share the ZIP file."))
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
                throw AcornError(code: "share_too_large", message: String(localized: "“\(name)” is too large."), hint: String(localized: "A file can have at most 100 MB."))
            }
        }

        static func disk(_ error: any Error) -> AcornError {
            if (error as NSError).code == NSFileWriteOutOfSpaceError {
                return AcornError(code: "disk", message: String(localized: "There is no space left on this device."))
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

    public func save(_ item: ShareItem, from stage: Stage) throws {
        do {
            try space.makeFolder(folder)
            try AcornJSON.encoder.encode(item).write(to: stage.folder.appendingPathComponent("item.json"), options: SharedSpace.writing)
            try FileManager.default.moveItem(at: stage.folder, to: folder(of: item.id))
        } catch { throw Stage.disk(error) }
    }

    public func items() -> [ShareItem] {
        let ids = (try? FileManager.default.contentsOfDirectory(atPath: folder.path)) ?? []
        return ids.compactMap(item).sorted { ($0.createdAt, $0.id) < ($1.createdAt, $1.id) }
    }

    public func item(_ id: String) -> ShareItem? {
        guard let data = try? Data(contentsOf: manifest(of: id)) else { return nil }
        return try? AcornJSON.decoder.decode(ShareItem.self, from: data)
    }

    func updateIfPresent(_ item: ShareItem) {
        guard FileManager.default.fileExists(atPath: manifest(of: item.id).path), let data = try? AcornJSON.encoder.encode(item) else { return }
        try? data.write(to: manifest(of: item.id), options: SharedSpace.writing)
    }

    public func remove(_ id: String) {
        unlist(id)
        try? FileManager.default.removeItem(at: folder(of: id))
    }

    func unlist(_ id: String) { try? FileManager.default.removeItem(at: manifest(of: id)) }

    public func hand(from old: String, to new: String) {
        for var i in items() where i.accountId == old {
            i.accountId = new
            updateIfPresent(i)
        }
    }

    public func removeAll(account: String) { for i in items() where i.accountId == account { remove(i.id) } }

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

    public var recents: ShareRecents { space.read(.recents) ?? ShareRecents() }
    public func noteUse(of chat: String) {
        var r = recents
        r.note(chat)
        space.write(r, to: .recents)
    }
}

public struct ShareSender: Sendable {
    public enum Outcome: Hashable, Sendable {
        case sent(String?)
        case waiting(AcornError)
        case refused(AcornError)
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

    public func send(_ id: String, progress: @escaping @Sendable (Double) -> Void = { _ in }) async -> Outcome {
        guard let claim = outbox.claim(id) else { return .busy }
        defer { claim.release() }
        guard var item = outbox.item(id) else { return .busy }
        do {
            guard let account = credentials?.loadAccounts().first(where: { $0.id == item.accountId }) else {
                throw AcornError(code: "share_signed_out", message: String(localized: "Acorn is not connected to this server now."), hint: String(localized: "Open Acorn and pair it again."))
            }
            let api = APIClient(account: account, transport: transport)
            let sent = try await post(&item, api: api, progress: progress)
            outbox.remove(id)
            outbox.noteUse(of: item.chatId)
            return .sent(sent)
        } catch {
            let e = AcornError.from(error)
            if e.code == "cancelled" { return .waiting(e) }
            item.problem = .init(e, isFinal: !Self.canRetry(e))
            outbox.updateIfPresent(item)
            return Self.canRetry(e) ? .waiting(e) : .refused(e)
        }
    }

    static func canRetry(_ e: AcornError) -> Bool {
        if e.isConnectivity || e.isUnauthorized { return true }
        guard let s = e.status else { return e.code == "share_signed_out" }
        return s >= 500 || s == 408 || s == 429
    }

    private func post(_ item: inout ShareItem, api: APIClient, progress: @escaping @Sendable (Double) -> Void) async throws -> String? {
        let hasOldFiles = item.files.contains { $0.ref != nil }
        try await uploadFiles(of: &item, api: api, progress: progress)
        do { return try await message(item, api: api).id } catch {
            guard AcornError.from(error).status == 400, hasOldFiles else { throw error }
            for i in item.files.indices { item.files[i].ref = nil }
            try await uploadFiles(of: &item, api: api, progress: progress)
            return try await message(item, api: api).id
        }
    }

    private func message(_ item: ShareItem, api: APIClient) async throws -> Item {
        let refs = item.files.compactMap(\.ref)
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
            outbox.updateIfPresent(item)
        }
        progress(1)
    }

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
