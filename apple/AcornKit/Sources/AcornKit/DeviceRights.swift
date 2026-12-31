import Foundation

public enum DeviceRights: String, OpenEnum, CaseIterable, Identifiable {
    case all
    case approve
    case chat
    public var id: String { rawValue }
    public static let unknownValue = DeviceRights.chat

    var mayApprove: Bool { self != .chat }

    public var title: String {
        switch self {
        case .all: String(localized: "Full access")
        case .approve: String(localized: "Chat and approve")
        case .chat: String(localized: "Chat only")
        }
    }

    public var summary: String {
        switch self {
        case .all: String(localized: "Chat, approve requests, manage bots and settings, view files and keys, and pair devices.")
        case .approve: String(localized: "Chat and approve or deny requests. No access to rules, settings, keys, or bot files.")
        case .chat: String(localized: "Chat and answer bot questions. Can’t approve actions or change settings.")
        }
    }
}

public struct DeviceSettings: Codable, Hashable, Sendable {
    @Lenient public var signOutAfterDays: Int
    public init(signOutAfterDays: Int = 0) { self.signOutAfterDays = signOutAfterDays }
    public static let choices = [0, 30, 90]
}

extension Device {
    public func isIdle(days: Int, now: Date = Date()) -> Bool {
        days > 0 && !online && (lastSeenAt ?? createdAt) < now.addingTimeInterval(-Double(days) * 86_400)
    }
}

extension APIClient {
    public func createPairingCode(rights: DeviceRights) async throws -> PairingCode {
        let code: PairingCode = try await request(.post, "/api/devices/pairing-code", body: ["rights": rights.rawValue])
        guard (code.rights ?? .all) == rights else { throw await versionMismatch() }
        return code
    }
    public func setRights(_ rights: DeviceRights, device id: String) async throws -> Device {
        try await request(.patch, "/api/devices/\(Self.esc(id))", body: ["rights": rights.rawValue])
    }
    public func deviceSettings() async throws -> DeviceSettings { try await request(.get, "/api/device-settings") }
    public func setDeviceSettings(_ s: DeviceSettings) async throws -> DeviceSettings { try await request(.put, "/api/device-settings", body: s) }
}

extension AcornStore {
    public var maySetUp: Bool { deviceRights ?? .all == .all }
    public var mayApprove: Bool { (deviceRights ?? .all).mayApprove }

    public func mayAnswer(_ request: ApprovalRequest) -> Bool {
        request.isQuestion || (request.isSecretRequest || request.lasts ? maySetUp : mayApprove)
    }

    func mayUse(_ f: Feature) -> Bool {
        switch f {
        case .tasks, .pages, .voice: true
        case .routines, .meetings, .skills, .channels: maySetUp
        }
    }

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
