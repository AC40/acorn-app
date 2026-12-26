import Foundation

/// What the programs of a bot may take together. nil = as the setting below
/// it says (all bots, then Acorn's own value), 0 = no limit.
public struct BotLimits: Codable, Hashable, Sendable {
    /// Bytes.
    public var memory: Int64?
    /// Programs at the same time.
    public var processes: Int64?
    /// Percent of all processors.
    public var cpu: Int64?
    /// Bytes in the bot's folder. Over it there is a warning.
    public var disk: Int64?
    /// Ends the bot's programs when they write more over `disk`.
    public var diskStop: Bool?

    public init(memory: Int64? = nil, processes: Int64? = nil, cpu: Int64? = nil, disk: Int64? = nil, diskStop: Bool? = nil) {
        self.memory = memory
        self.processes = processes
        self.cpu = cpu
        self.disk = disk
        self.diskStop = diskStop
    }

    public var isEmpty: Bool { self == BotLimits() }

    /// With the gaps filled from below.
    public func over(_ below: BotLimits) -> BotLimits {
        BotLimits(memory: memory ?? below.memory, processes: processes ?? below.processes, cpu: cpu ?? below.cpu,
                  disk: disk ?? below.disk, diskStop: diskStop ?? below.diskStop)
    }
}

/// `GET/PUT /api/bot-limits`.
public struct BotLimitsState: Codable, Hashable, Sendable {
    /// How the server holds the limits.
    public enum Kind: String, OpenEnum {
        public static let unknownValue = Kind.unknown
        /// The system of the server, at once.
        case systemd
        /// The server looks every two seconds.
        case watch
        case unknown
    }

    public enum Limit: String, OpenEnum {
        public static let unknownValue = Limit.unknown
        case memory, processes, cpu, disk, unknown
    }

    public struct Machine: Codable, Hashable, Sendable {
        public var memory: Int64
        public var processors: Int
        public var disk: Int64
    }

    public struct Usage: Codable, Hashable, Sendable {
        public var memory: Int64
        public var processes: Int64
        /// -1 until it was measured.
        public var disk: Int64
    }

    public var kind: Kind
    /// The limits that work on this server.
    @Lenient public var can: [Limit]
    public var machine: Machine
    public var defaults: BotLimits
    public var all: BotLimits
    /// What the programs of the bots take now, by bot.
    public var usage: [String: Usage]

    /// What holds for a bot without its own limits.
    public var forAll: BotLimits { all.over(defaults) }
}

extension APIClient {
    public func botLimits() async throws -> BotLimitsState { try await request(.get, "/api/bot-limits") }
    public func saveBotLimits(_ l: BotLimits) async throws -> BotLimitsState { try await request(.put, "/api/bot-limits", body: l) }
}

extension AcornStore {
    public func loadBotLimits() async throws { botLimits = try await api.botLimits() }

    public func saveBotLimits(_ l: BotLimits) async throws {
        let before = botLimits
        botLimits?.all = l
        do { botLimits = try await api.saveBotLimits(l) } catch {
            botLimits = before
            throw AcornError.from(error)
        }
    }
}
