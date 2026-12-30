import Foundation

public struct SkillOrigin: Codable, Hashable, Sendable {
    @Lenient public var url: String
    public var commit: String?
    public init(url: String, commit: String? = nil) {
        self.url = url
        self.commit = commit
    }

    public var label: String {
        var s = url
        for prefix in ["https://", "http://", "www."] where s.hasPrefix(prefix) { s.removeFirst(prefix.count) }
        if s.hasSuffix("/") { s.removeLast() }
        guard let commit, !commit.isEmpty else { return s }
        return s + " · " + commit.prefix(7)
    }
}

public struct SkillFile: Codable, Hashable, Identifiable, Sendable {
    public enum Change: String, OpenEnum {
        case none, added, changed, removed
        public static var unknownValue: Self { .none }
    }
    public var path: String
    @Lenient public var size: Int
    @Lenient public var program: Bool
    @Lenient public var text: Bool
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

public struct SkillFileText: Codable, Hashable, Sendable {
    public var text: String?
    public var before: String?
    public init(text: String? = nil, before: String? = nil) {
        self.text = text
        self.before = before
    }
}

public struct ImportSkill: Codable, Hashable, Identifiable, Sendable {
    public var name: String
    @Lenient public var description: String
    @Lenient public var folder: String
    @Lenient public var files: [SkillFile]
    @Lenient public var leftOut: [String]
    @Lenient public var installed: Bool
    @Lenient public var same: Bool
    @Lenient public var edited: Bool
    public var id: String { name }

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
    private static let importTimeout: TimeInterval = 150

    public func openSkillImport(url: String) async throws -> SkillImport {
        try await request(.post, "/api/skill-imports", body: ["url": url], timeout: Self.importTimeout)
    }
    public func openSkillImport(zip: Data) async throws -> SkillImport {
        try await request(.post, "/api/skill-imports", data: zip, contentType: "application/zip", timeout: Self.importTimeout)
    }
    public func checkSkillUpdate(_ name: String) async throws -> SkillImport {
        try await request(.post, "/api/skills/\(Self.esc(name))/check-update", body: Empty(), timeout: Self.importTimeout)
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

public enum SkillInstructions {
    public static let maxBytes = 256 << 10

    public static func read(_ url: URL) throws -> String {
        let tooLarge = AcornError(code: "too_large", message: String(localized: "This is too large for a skill."), hint: String(localized: "A SKILL.md can have up to 256 KB."))
        let data = try PickedFile.data(of: url, atMost: maxBytes, tooLarge: tooLarge)
        guard let text = String(data: data, encoding: .utf8) else {
            throw AcornError(code: "invalid_input", message: String(localized: "This file has no text that Acorn can read."), hint: String(localized: "Choose a zip, a folder, or a SKILL.md."))
        }
        return text
    }
}

public enum FolderZip {
    public static let maxBytes = 60 << 20
    public static let maxFiles = 5000

    public static func data(of url: URL) throws -> Data {
        try PickedFile.access(url) { url in
            let isFolder = try url.resourceValues(forKeys: [.isDirectoryKey]).isDirectory == true
            return isFolder ? try zipped(url) : try PickedFile.data(of: url, atMost: maxBytes, tooLarge: tooLarge)
        }
    }

    private static func zipped(_ url: URL) throws -> Data {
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
