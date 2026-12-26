import Foundation

/// What a paired device may do. The server decides; the app only leaves out
/// what would be refused.
public enum DeviceRights: String, OpenEnum, CaseIterable, Identifiable {
    /// Everything, as every device could before there were rights.
    case all
    /// Chat, and allow or deny one request at a time.
    case approve
    /// Chat, and answer the questions of bots.
    case chat
    public var id: String { rawValue }
    /// A right this app does not know: the smallest one it does.
    public static let unknownValue = DeviceRights.chat

    /// Allow and deny what bots ask for.
    var mayApprove: Bool { self != .chat }

    public var title: String {
        switch self {
        case .all: String(localized: "Everything")
        case .approve: String(localized: "Chat and approve")
        case .chat: String(localized: "Chat only")
        }
    }

    public var summary: String {
        switch self {
        case .all: String(localized: "Chats, approves, changes bots and settings, sees files and keys, and adds devices.")
        case .approve: String(localized: "Talks to your bots, and allows or denies what they ask. No rules, settings, keys or bot files.")
        case .chat: String(localized: "Talks to your bots and answers their questions. It can’t allow anything or change settings.")
        }
    }
}

/// `GET` and `PUT /api/device-settings`.
public struct DeviceSettings: Codable, Hashable, Sendable {
    /// 0 = never.
    @Lenient public var signOutAfterDays: Int
    public init(signOutAfterDays: Int = 0) { self.signOutAfterDays = signOutAfterDays }
    public static let choices = [0, 30, 90]
}

extension Device {
    /// Whether the server would sign it out now under this setting.
    public func isIdle(days: Int, now: Date = Date()) -> Bool {
        days > 0 && !online && (lastSeenAt ?? createdAt) < now.addingTimeInterval(-Double(days) * 86_400)
    }
}

extension APIClient {
    public func createPairingCode(rights: DeviceRights) async throws -> PairingCode {
        let code: PairingCode = try await request(.post, "/api/devices/pairing-code", body: ["rights": rights.rawValue])
        // A server that says nothing about rights makes a code for everything:
        // never hand out more than was asked for.
        guard (code.rights ?? .all) == rights else { throw AcornError.olderServer }
        return code
    }
    public func setRights(_ rights: DeviceRights, device id: String) async throws -> Device {
        try await request(.patch, "/api/devices/\(Self.esc(id))", body: ["rights": rights.rawValue])
    }
    public func deviceSettings() async throws -> DeviceSettings { try await request(.get, "/api/device-settings") }
    public func setDeviceSettings(_ s: DeviceSettings) async throws -> DeviceSettings { try await request(.put, "/api/device-settings", body: s) }
}

extension AcornStore {
    /// This device may change bots and settings.
    public var maySetUp: Bool { deviceRights ?? .all == .all }
    /// This device may allow and deny what bots ask for.
    public var mayApprove: Bool { (deviceRights ?? .all).mayApprove }

    /// Whether this device may answer the request.
    public func mayAnswer(_ request: ApprovalRequest) -> Bool {
        request.isQuestion || (request.isSecretRequest || request.lasts ? maySetUp : mayApprove)
    }

    /// The parts of Acorn a limited device can use.
    func mayUse(_ f: Feature) -> Bool {
        switch f {
        case .tasks, .pages, .voice: true
        case .routines, .meetings, .skills, .channels: maySetUp
        }
    }

    /// The server says it with every connection. Kept on the device, so that
    /// nothing flashes up at the start that this device may not use.
    public func take(rights: DeviceRights?) {
        guard rights != deviceRights else { return }
        deviceRights = rights
        UserDefaults.standard.set(rights?.rawValue, forKey: Self.rightsKey(account.id))
        if !maySetUp { forgetSetup() }
    }

    static func rightsKey(_ account: String) -> String { "device.rights." + account }

    static func keptRights(_ account: String) -> DeviceRights? {
        UserDefaults.standard.string(forKey: rightsKey(account)).map { DeviceRights(rawValue: $0) ?? .unknownValue }
    }

    public func setRights(_ rights: DeviceRights, of device: Device) async throws {
        take(try await api.setRights(rights, device: device.id))
    }
}
