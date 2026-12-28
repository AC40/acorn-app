import Foundation

public struct ServerDisk: Codable, Hashable, Sendable {
    public enum Level: String, OpenEnum {
        case ok, low, critical
        public static var unknownValue: Self { .ok }
    }
    public var total: Int64
    public var free: Int64
    public var level: Level
    public var warnBelow: Int64

    public init(total: Int64, free: Int64, level: Level, warnBelow: Int64) {
        self.total = total
        self.free = free
        self.level = level
        self.warnBelow = warnBelow
    }
}

public struct BackupManifest: Codable, Hashable, Sendable {
    public struct Totals: Codable, Hashable, Sendable {
        @Lenient public var bots: Int
        @Lenient public var groups: Int
        @Lenient public var messages: Int
        @Lenient public var routines: Int
        @Lenient public var memories: Int
        @Lenient public var pages: Int
        @Lenient public var secrets: Int
    }
    public var createdAt: Date
    @Lenient public var serverName: String
    @Lenient public var hostname: String
    @Lenient public var version: String
    public var totals: Totals
    @Lenient public var files: Int
    @Lenient public var hasKey: Bool
}

public struct Backup: Codable, Hashable, Identifiable, Sendable {
    public enum Kind: String, OpenEnum {
        case manual, auto, safety, uploaded
        public static var unknownValue: Self { .manual }
    }
    public var id: String
    public var kind: Kind
    public var createdAt: Date
    public var size: Int64
    @Lenient public var locked: Bool
    public var manifest: BackupManifest?
    public var problem: String?
}

public struct BackupSettings: Codable, Hashable, Sendable {
    public enum Every: String, OpenEnum, CaseIterable {
        case off, daily, weekly
        public static var unknownValue: Self { .off }
    }
    public var every: Every
    public var time: String
    public var weekday: Int
    public var keep: Int
    public var maxBytes: Int64

    public init(every: Every = .off, time: String = "03:30", weekday: Int = 0, keep: Int = 7, maxBytes: Int64 = 10 << 30) {
        self.every = every
        self.time = time
        self.weekday = weekday
        self.keep = keep
        self.maxBytes = maxBytes
    }
}

public struct BackupJob: Codable, Hashable, Sendable {
    public enum Kind: String, OpenEnum {
        case backup, restore, upload, copy, fetch
        case auto
        public static var unknownValue: Self { .backup }
    }
    public var kind: Kind
    @Lenient public var step: String
    public var progress: Double
    public var startedAt: Date?
    @Lenient public var canCancel: Bool
}

public struct BackupOutcome: Codable, Hashable, Sendable {
    public var kind: BackupJob.Kind
    public var at: Date
    @Lenient public var ok: Bool
    @Lenient public var message: String
    public var skipped: [String]?
}

public struct BackupOverview: Codable, Hashable, Sendable {
    public var backups: [Backup]
    public var settings: BackupSettings
    public var nextAt: Date?
    public var disk: ServerDisk?
    public var used: Int64
    public var job: BackupJob?
    public var last: BackupOutcome?
    public var lastRestore: BackupOutcome?
    public var offsite: OffsiteStatus?
}

public struct ServerStorage: Codable, Hashable, Sendable {
    public struct Part: Codable, Hashable, Identifiable, Sendable {
        public var kind: String
        public var bytes: Int64
        public var id: String { kind }

        public var title: String {
            switch kind {
            case "database": String(localized: "Chats, memory, and settings")
            case "bots": String(localized: "Bot files")
            case "shared": String(localized: "Shared files")
            case "uploads": String(localized: "Uploaded files")
            case "agents": String(localized: "Agents")
            case "archive": String(localized: "Deleted bots")
            case "voice": String(localized: "Voice mode")
            case "backups": String(localized: "Backups")
            default: String(localized: "Other")
            }
        }
    }
    public var disk: ServerDisk
    public var parts: [Part]
    public var used: Int64 { parts.reduce(0) { $0 + $1.bytes } }
}
