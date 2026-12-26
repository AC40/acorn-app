import Foundation

// A bot as a file (.acornbot): what a file of one's own bot would hold, and
// the file of somebody else, to look at before anything of it is saved.

/// What a file of a bot would hold (`GET /api/bots/{id}/share`).
public struct BotShare: Codable, Hashable, Sendable {
    public struct Routine: Codable, Hashable, Identifiable, Sendable {
        public var id: String
        @Lenient public var name: String
        @Lenient public var when: String
    }
    public struct Skill: Codable, Hashable, Identifiable, Sendable {
        public var name: String
        @Lenient public var description: String
        @Lenient public var files: Int
        @Lenient public var programs: Int
        /// A text of the bot names it.
        @Lenient public var used: Bool
        public var id: String { name }
    }
    public struct Page: Codable, Hashable, Identifiable, Sendable {
        public var id: String
        @Lenient public var title: String
        @Lenient public var format: PageFormat
    }
    /// Something in the texts that looks private.
    public struct Finding: Codable, Hashable, Sendable {
        public enum Kind: String, OpenEnum {
            case secret, mail, phone, address, server
            public static var unknownValue: Self { .secret }
        }
        /// `bot`, `routine:<id>`, `page:<id>` or `skill:<name>`.
        @Lenient public var part: String
        @Lenient public var `where`: String
        @Lenient public var kind: Kind
        @Lenient public var text: String
        /// In skills the server only looks for secrets, and changes nothing.
        public var isInSkill: Bool { part.hasPrefix("skill:") }
    }
    public var name: String
    @Lenient public var fileName: String
    @Lenient public var routines: [Routine]
    @Lenient public var skills: [Skill]
    @Lenient public var pages: [Page]
    /// Names only.
    @Lenient public var connections: [String]
    @Lenient public var secrets: [String]
    @Lenient public var leftOut: [String]
    @Lenient public var findings: [Finding]

    /// The findings in what is going into the file.
    public func findings(for choice: BotShareChoice) -> [Finding] {
        let parts = Set(["bot"] + choice.routines.map { "routine:" + $0 } + choice.pages.map { "page:" + $0 } + choice.skills.map { "skill:" + $0 })
        return findings.filter { parts.contains($0.part) }
    }
}

/// What of a bot goes into its file.
public struct BotShareChoice: Encodable, Hashable, Sendable {
    public var routines: Set<String>
    public var skills: Set<String>
    public var pages: Set<String>
    /// Leaves mail addresses and the like in the texts.
    public var keepPrivate: Bool
    public init(routines: Set<String> = [], skills: Set<String> = [], pages: Set<String> = [], keepPrivate: Bool = false) {
        self.routines = routines
        self.skills = skills
        self.pages = pages
        self.keepPrivate = keepPrivate
    }
}

/// What is in a file (`POST /api/bot-imports`). Nothing of it is saved yet.
public struct BotImport: Codable, Hashable, Identifiable, Sendable {
    public struct Routine: Codable, Hashable, Sendable {
        @Lenient public var name: String
        @Lenient public var prompt: String
        @Lenient public var when: String
        /// Why it cannot be saved here.
        public var problem: String?
    }
    /// A connection or a secret, by name. `id` when there is one here.
    public struct Need: Codable, Hashable, Sendable {
        public var name: String
        public var id: String?
        /// The file names it. Not so: it is open to every bot here.
        @Lenient public var asked: Bool
        @Lenient public var everyBot: Bool
    }
    public struct Page: Codable, Hashable, Identifiable, Sendable {
        public var name: String
        @Lenient public var title: String
        @Lenient public var format: PageFormat
        @Lenient public var size: Int
        public var id: String { name }
    }
    public var id: String
    @Lenient public var name: String
    @Lenient public var role: String
    @Lenient public var instructions: String
    public var avatar: Avatar
    /// What it ran on; a wish.
    public var brain: Brain?
    @Lenient public var brainReady: Bool
    @Lenient public var approvalPreset: ApprovalPreset
    /// The file asked for looser approvals than it gets.
    @Lenient public var loosened: Bool
    /// What it asks for, not what it gets.
    public var permissions: BotPermissions
    @Lenient public var routines: [Routine]
    @Lenient public var connections: [Need]
    @Lenient public var secrets: [Need]
    @Lenient public var pages: [Page]
    public var skills: SkillImport?
    @Lenient public var notes: [String]
}

/// What the user said yes to. All else stays off.
public struct BotInstall: Encodable, Hashable, Sendable {
    public var name: String
    public var brain: Brain?
    public var permissions = BotPermissions(shell: false, network: false, messageBots: false)
    public var connections: Set<String> = []
    public var secrets: Set<String> = []
    public var skills: Set<String> = []
    /// Skills that may take the place of installed ones.
    public var replace: Set<String> = []
    public var routines = true
    public var pages = true
    public init(name: String, brain: Brain? = nil) {
        self.name = name
        self.brain = brain
    }
}

/// The file on this device.
public enum BotFile {
    public static let ending = "acornbot"
    /// What the server takes at most.
    static let maxBytes = 60 << 20

    public static func fits(_ url: URL) -> Bool { url.isFileURL && url.pathExtension.lowercased() == ending }

    /// Not on the main thread.
    public static func data(of url: URL) throws -> Data {
        let scoped = url.startAccessingSecurityScopedResource()
        defer { if scoped { url.stopAccessingSecurityScopedResource() } }
        guard (try url.resourceValues(forKeys: [.fileSizeKey]).fileSize ?? 0) <= maxBytes else {
            throw AcornError(code: "too_large", message: String(localized: "This file is too large for a bot."), hint: String(localized: "Ask for a file with fewer skills or pages."))
        }
        return try Data(contentsOf: url)
    }
}

extension BotPermissions {
    public subscript(ability: BotAbility) -> Bool {
        get { self[keyPath: ability.key] }
        set { self[keyPath: ability.key] = newValue }
    }
}

extension AcornStore {
    public func installBot(_ offer: BotImport, _ yes: BotInstall) async throws -> Bot {
        let bot = try await api.installBot(offer.id, yes)
        apply(.botUpdated(bot))
        if !yes.skills.isEmpty { await refreshSkills() }
        return bot
    }
}

extension APIClient {
    public func botShare(_ id: String) async throws -> BotShare { try await request(.get, "/api/bots/\(Self.esc(id))/share") }
    /// The bytes of the file.
    public func shareBot(_ id: String, _ choice: BotShareChoice) async throws -> Data {
        try await raw(makeRequest(.post, "/api/bots/\(Self.esc(id))/share", body: AcornJSON.encoder.encode(choice)))
    }
    public func openBotFile(_ data: Data) async throws -> BotImport {
        var request = try makeRequest(.post, "/api/bot-imports", body: data, contentType: "application/vnd.acorn.bot+zip")
        // 60 MB over a phone's connection.
        request.timeoutInterval = 150
        let answer = try await raw(request)
        do { return try AcornJSON.decoder.decode(BotImport.self, from: answer) } catch { throw AcornError.from(error) }
    }
    public func botFilePage(_ id: String, name: String) async throws -> String {
        struct Text: Decodable { var text: String }
        return try await request(.get, "/api/bot-imports/\(Self.esc(id))/page", query: [.init(name: "name", value: name)], as: Text.self).text
    }
    public func installBot(_ id: String, _ yes: BotInstall) async throws -> Bot {
        try await request(.post, "/api/bot-imports/\(Self.esc(id))/install", body: yes)
    }
    public func closeBotFile(_ id: String) async throws { try await send(.delete, "/api/bot-imports/\(Self.esc(id))") }
}
