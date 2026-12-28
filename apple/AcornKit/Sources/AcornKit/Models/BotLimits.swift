import Foundation

public struct BotLimits: Codable, Hashable, Sendable {
    public var memory: Int64?
    public var processes: Int64?
    public var cpu: Int64?
    public var disk: Int64?
    public var diskStop: Bool?

    public init(memory: Int64? = nil, processes: Int64? = nil, cpu: Int64? = nil, disk: Int64? = nil, diskStop: Bool? = nil) {
        self.memory = memory
        self.processes = processes
        self.cpu = cpu
        self.disk = disk
        self.diskStop = diskStop
    }

    public var isEmpty: Bool { self == BotLimits() }

    public func over(_ below: BotLimits) -> BotLimits {
        BotLimits(memory: memory ?? below.memory, processes: processes ?? below.processes, cpu: cpu ?? below.cpu,
                  disk: disk ?? below.disk, diskStop: diskStop ?? below.diskStop)
    }
}

public struct BotLimitsState: Codable, Hashable, Sendable {
    public enum Kind: String, OpenEnum {
        public static let unknownValue = Kind.unknown
        case systemd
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
        public var disk: Int64
    }

    public var kind: Kind
    @Lenient public var can: [Limit]
    public var machine: Machine
    public var defaults: BotLimits
    public var all: BotLimits
    public var usage: [String: Usage]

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
            throw error
        }
    }
}
