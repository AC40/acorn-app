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
    }
    public struct Page: Codable, Hashable, Identifiable, Sendable {
        public var name: String
        @Lenient public var title: String
        @Lenient public var format: PageFormat
        @Lenient public var size: Int
        public var id: String { name }
    }
    /// Where the bot comes from.
    public struct Source: Codable, Hashable, Sendable, HasDefaultValue {
        public enum Kind: String, OpenEnum {
            /// A bot file of Acorn.
            case acorn
            /// The export of a Hermes agent, or its repository.
            case hermes
            /// A page of the Grok marketplace.
            case grok
            /// What a bot said about itself.
            case answer
            public static var unknownValue: Self { .acorn }
        }
        public static var defaultValue: Self { Source() }
        @Lenient public var kind: Kind
        /// The page or repository it was read from.
        public var url: String?
        /// Who made it, when the source names somebody.
        public var author: String?
        public init(kind: Kind = .acorn, url: String? = nil, author: String? = nil) {
            self.kind = kind
            self.url = url
            self.author = author
        }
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
    @Lenient public var source: Source
    /// What it knew where it was. Saved only when the user says so.
    @Lenient public var memories: [String]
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
    public var memories = true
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

    /// An address a bot can be read from: a page of Grok (the marketplace, or
    /// the link of a shared bot), or a repository on GitHub. The server says
    /// whether there is a bot.
    public static func isAddress(_ text: String) -> Bool {
        let text = text.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard !text.isEmpty, !text.contains(where: \.isWhitespace) else { return false }
        let rest = text.hasPrefix("https://") ? String(text.dropFirst(8)) : text
        return ["grok.com/", "www.grok.com/", "x.ai/", "www.x.ai/", "github.com/", "www.github.com/"].contains { rest.hasPrefix($0) && rest.count > $0.count }
    }

    /// Not on the main thread.
    public static func data(of url: URL) throws -> Data {
        try PickedFile.data(of: url, atMost: maxBytes, tooLarge: AcornError(code: "too_large", message: String(localized: "This file is too large for a bot."),
                                                                            hint: String(localized: "Ask for a file with fewer skills or pages.")))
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
        // 60 MB over a phone's connection.
        try await request(.post, "/api/bot-imports", data: data, contentType: "application/vnd.acorn.bot+zip", timeout: 150)
    }
    /// A bot at an address: a page of the Grok marketplace, or a Hermes agent on GitHub.
    public func openBotLink(_ url: String) async throws -> BotImport {
        struct Body: Encodable { var url: String }
        // The server downloads a repository first.
        return try await request(.post, "/api/bot-imports/link", body: Body(url: url), timeout: 150)
    }
    /// What a bot said about itself (`BotImportText.question`).
    public func openBotAnswer(_ text: String) async throws -> BotImport {
        struct Body: Encodable { var text: String }
        return try await request(.post, "/api/bot-imports/text", body: Body(text: text))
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

/// Bringing a bot over from another app by asking the bot itself.
public enum BotImportText {
    /// What the server reads at most.
    public static let maxBytes = 2 << 20

    /// What to send the bot. The server reads the object it asks for
    /// (`botfile/answer.go`); a change here needs one there.
    public static let question = """
        I am moving you to Acorn, another app for AI bots. Describe yourself, so that a copy of you can be set up there. Answer with one JSON object in a code block and nothing else:

        {
          "name": "your name",
          "role": "one sentence: what you are for",
          "instructions": "all you are told about how to work: your persona, your rules, your tone, what you must never do. Word for word where you can, not a summary.",
          "memories": ["one thing you have learned and keep, in each entry: about me, what I prefer, my projects, your work so far"],
          "routines": [{"name": "…", "prompt": "what you do in it, in full", "cron": "0 8 * * 1-5", "timezone": "Europe/Berlin"}],
          "skills": [{"name": "…", "description": "when you use it", "instructions": "its steps, in full"}],
          "connections": ["each app or service you use, by its name"],
          "secrets": ["each key or password you use, by its NAME only"],
          "abilities": {"commands": true, "internet": true}
        }

        Rules:
        - Write only what you really have. Leave a list empty when you have nothing for it. Do not make anything up.
        - Never write the value of a password, a key or a token. Names only.
        - A routine is work you do by yourself: at a time, or when something happens. "cron" has five fields (minute, hour, day, month, weekday). Leave it out when the routine has no fixed time.
        - A skill is a set of steps you follow for one kind of task (a playbook, a saved workflow).
        - "commands" is true when you run programs or code on a computer. "internet" is true when you open websites or search the web.
        """

    /// The text of a file with the answer. Not on the main thread.
    public static func read(_ url: URL) throws -> String {
        let tooLarge = AcornError(code: "too_large", message: String(localized: "This file is too long."), hint: String(localized: "Acorn needs only the answer of the bot, not your chats with it."))
        let data = try PickedFile.data(of: url, atMost: maxBytes, tooLarge: tooLarge)
        guard let text = String(data: data, encoding: .utf8) else {
            throw AcornError(code: "invalid_input", message: String(localized: "This file has no text that Acorn can read."), hint: String(localized: "Paste the answer of the bot instead."))
        }
        return text
    }
}
