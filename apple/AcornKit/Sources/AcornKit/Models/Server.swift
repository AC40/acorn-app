import Foundation

/// `GET /api/info`.
public struct ServerInfo: Codable, Hashable, Sendable {
    public var name: String
    @Lenient public var version: String
    @Lenient public var setupComplete: Bool
    @Lenient public var hostname: String
    @Lenient public var os: String
    @Lenient public var arch: String
    @Lenient public var dataDir: String
    @Lenient public var uptimeSeconds: Double
}

public enum DevicePlatform: String, OpenEnum {
    case macos, ios, cli, unknown
    public static var unknownValue: Self { .unknown }

    public static var current: DevicePlatform {
        #if os(macOS)
        return .macos
        #else
        return .ios
        #endif
    }
}

/// What a device offers to bots (the client computer).
public struct ComputerCapabilities: Codable, Hashable, Sendable {
    @Lenient public var enabled: Bool
    @Lenient public var screen: Bool
    @Lenient public var accessibility: Bool
    @Lenient public var shell: Bool
    @Lenient public var appleScript: Bool
    @Lenient public var displayName: String

    public init(enabled: Bool, screen: Bool = false, accessibility: Bool = false, shell: Bool = false, appleScript: Bool = false, displayName: String) {
        self.enabled = enabled
        self.screen = screen
        self.accessibility = accessibility
        self.shell = shell
        self.appleScript = appleScript
        self.displayName = displayName
    }
}

public struct Device: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    public var platform: DevicePlatform
    public var createdAt: Date
    public var lastSeenAt: Date?
    @Lenient public var online: Bool
    public var computer: ComputerCapabilities?
}

/// `POST /api/pair` body.
public struct PairRequest: Codable, Hashable, Sendable {
    public var code: String
    public var deviceName: String
    public var platform: DevicePlatform
    public init(code: String, deviceName: String, platform: DevicePlatform) {
        self.code = code
        self.deviceName = deviceName
        self.platform = platform
    }
}

/// `POST /api/pair` response.
public struct PairResponse: Codable, Hashable, Sendable {
    public var token: String
    public var device: Device
    public var server: ServerInfo
}

/// `POST /api/devices/pairing-code` response.
public struct PairingCode: Codable, Hashable, Sendable {
    public var code: String
    public var expiresAt: Date
}

/// `PATCH /api/devices/me` body.
public struct DevicePatch: Encodable, Sendable {
    public var name: String?
    public var computer: ComputerCapabilities?
    public var pushToken: String?
    /// The IANA zone of this device ("Europe/Berlin"). The server takes it
    /// as the user's time zone: bots read and write clock times in it.
    public var timezone: String?
    public init(name: String? = nil, computer: ComputerCapabilities? = nil, pushToken: String? = nil, timezone: String? = nil) {
        self.name = name
        self.computer = computer
        self.pushToken = pushToken
        self.timezone = timezone
    }
}
