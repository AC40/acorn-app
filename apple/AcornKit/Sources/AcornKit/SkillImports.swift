import Foundation

// Skills with all their files, from a repository, an address, a zip or a
// folder: first a look at what is in it, then the choice is installed.

/// Where an installed skill came from.
public struct SkillOrigin: Codable, Hashable, Sendable {
    @Lenient public var url: String
    public var commit: String?
    public init(url: String, commit: String? = nil) {
        self.url = url
        self.commit = commit
    }

    /// "github.com/anna/skills · 1a2b3c4", for a line of text.
    public var label: String {
        var s = url
        for prefix in ["https://", "http://", "www."] where s.hasPrefix(prefix) { s.removeFirst(prefix.count) }
        if s.hasSuffix("/") { s.removeLast() }
        guard let commit, !commit.isEmpty else { return s }
        return s + " · " + commit.prefix(7)
    }
}

/// One file of a skill folder.
public struct SkillFile: Codable, Hashable, Identifiable, Sendable {
    public enum Change: String, OpenEnum {
        case none, added, changed, removed
        public static var unknownValue: Self { .none }
    }
    public var path: String
    @Lenient public var size: Int
    /// It can be run.
    @Lenient public var program: Bool
    /// It can be shown as text.
    @Lenient public var text: Bool
    /// Against the installed skill.
    @Lenient public var change: Change
    public var id: String { path }

    public init(path: String, size: Int = 0, program: Bool = false, text: Bool = true, change: Change = .none) {
        self.path = path
        self.size = size
        self.program = program
        self.text = text
        self.change = change
    }
}

/// The text of a file and of the installed one it would replace. Nil: there
/// is none, or it is no text.
public struct SkillFileText: Codable, Hashable, Sendable {
    public var text: String?
    public var before: String?
    public init(text: String? = nil, before: String? = nil) {
        self.text = text
        self.before = before
    }
}

/// One skill of an import.
public struct ImportSkill: Codable, Hashable, Identifiable, Sendable {
    public var name: String
    @Lenient public var description: String
    @Lenient public var folder: String
    @Lenient public var files: [SkillFile]
    /// Links that lead out of the folder; they are not installed.
    @Lenient public var leftOut: [String]
    /// There is a skill of this name already.
    @Lenient public var installed: Bool
    /// It is installed exactly like this.
    @Lenient public var same: Bool
    /// The installed one was changed here since it was imported.
    @Lenient public var edited: Bool
    public var id: String { name }

    /// The programs that would be installed.
    public var programs: Int { files.count { $0.program && $0.change != .removed } }

    public init(name: String, description: String = "", folder: String = "", files: [SkillFile] = [], leftOut: [String] = [],
                installed: Bool = false, same: Bool = false, edited: Bool = false) {
        self.name = name
        self.description = description
        self.folder = folder
        self.files = files
        self.leftOut = leftOut
        self.installed = installed
        self.same = same
        self.edited = edited
    }
}

/// What a source holds. The server keeps it for half an hour, so that what
/// was shown is what gets installed.
public struct SkillImport: Codable, Hashable, Identifiable, Sendable {
    public struct Problem: Codable, Hashable, Sendable {
        @Lenient public var folder: String
        @Lenient public var reason: String
        public init(folder: String, reason: String) {
            self.folder = folder
            self.reason = reason
        }
    }
    public var id: String
    public var origin: SkillOrigin?
    @Lenient public var skills: [ImportSkill]
    @Lenient public var problems: [Problem]

    public init(id: String, origin: SkillOrigin? = nil, skills: [ImportSkill], problems: [Problem] = []) {
        self.id = id
        self.origin = origin
        self.skills = skills
        self.problems = problems
    }
}

extension APIClient {
    /// The server downloads a whole repository for this.
    private static let importTimeout: TimeInterval = 150

    private func skillImport(_ path: String, body: Data, contentType: String = "application/json") async throws -> SkillImport {
        var request = try makeRequest(.post, path, body: body, contentType: contentType)
        request.timeoutInterval = Self.importTimeout
        let data = try await raw(request)
        do { return try AcornJSON.decoder.decode(SkillImport.self, from: data) } catch { throw AcornError.from(error) }
    }

    public func openSkillImport(url: String) async throws -> SkillImport {
        try await skillImport("/api/skill-imports", body: AcornJSON.encoder.encode(["url": url]))
    }
    public func openSkillImport(zip: Data) async throws -> SkillImport {
        try await skillImport("/api/skill-imports", body: zip, contentType: "application/zip")
    }
    /// Fetches a skill again from where it came from. Installs nothing.
    public func checkSkillUpdate(_ name: String) async throws -> SkillImport {
        try await skillImport("/api/skills/\(Self.esc(name))/check-update", body: Data("{}".utf8))
    }
    public func skillImportFile(_ id: String, skill: String, path: String) async throws -> SkillFileText {
        try await request(.get, "/api/skill-imports/\(Self.esc(id))/file", query: [.init(name: "skill", value: skill), .init(name: "path", value: path)])
    }
    public func installSkills(_ id: String, names: [String], replace: [String]) async throws -> [Skill] {
        struct Body: Encodable { var skills: [String]; var replace: [String] }
        return try await request(.post, "/api/skill-imports/\(Self.esc(id))/install", body: Body(skills: names, replace: replace))
    }
    public func closeSkillImport(_ id: String) async throws { try await send(.delete, "/api/skill-imports/\(Self.esc(id))") }
    public func skillFile(_ name: String, path: String) async throws -> SkillFileText {
        try await request(.get, "/api/skills/\(Self.esc(name))/file", query: [.init(name: "path", value: path)])
    }
}

/// Packs a folder of this device into a zip, to send it to the server.
public enum FolderZip {
    /// What the server takes at most.
    public static let maxBytes = 60 << 20
    public static let maxFiles = 5000

    /// Zips a folder; a zip is read as it is. Not on the main thread.
    public static func data(of url: URL) throws -> Data {
        let scoped = url.startAccessingSecurityScopedResource()
        defer { if scoped { url.stopAccessingSecurityScopedResource() } }
        guard (try url.resourceValues(forKeys: [.isDirectoryKey])).isDirectory == true else {
            let size = try url.resourceValues(forKeys: [.fileSizeKey]).fileSize ?? 0
            guard size <= maxBytes else { throw tooLarge }
            return try Data(contentsOf: url)
        }
        // Somebody can pick their whole home folder: look before packing.
        var files = 0, bytes = 0
        let all = FileManager.default.enumerator(at: url, includingPropertiesForKeys: [.fileSizeKey])
        while let file = all?.nextObject() as? URL {
            files += 1
            bytes += (try? file.resourceValues(forKeys: [.fileSizeKey]).fileSize) ?? 0
            guard files <= maxFiles, bytes <= maxBytes else { throw tooLarge }
        }
        var failed: NSError?
        var result: Result<Data, any Error>?
        NSFileCoordinator().coordinate(readingItemAt: url, options: .forUploading, error: &failed) { zip in
            result = Result { try Data(contentsOf: zip) }
        }
        if let failed { throw failed }
        guard let result else { throw CocoaError(.fileReadUnknown) }
        return try result.get()
    }

    private static var tooLarge: AcornError {
        AcornError(code: "too_large", message: String(localized: "This is too large for a skill."), hint: String(localized: "Choose the skill's own folder, the one with the SKILL.md."))
    }
}
