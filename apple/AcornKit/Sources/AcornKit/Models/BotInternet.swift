import Foundation

public enum InternetAccess: String, OpenEnum, CaseIterable {
    public static let unknownValue = InternetAccess.before
    case all, sites, off
    case before = ""
}

extension BotPermissions {
    mutating func useInternet(_ on: Bool) {
        network = on
        if internet != nil { internet = !on ? .off : sites?.isEmpty == false ? .sites : .all }
    }

    public func with(internet choice: InternetAccess, sites list: [String]? = nil) -> BotPermissions {
        var p = self
        p.internet = choice
        p.network = choice != .off
        if let list { p.sites = list }
        return p
    }
}

public struct BotInternetState: Codable, Hashable, Sendable {
    @Lenient public var commands: Bool
    public var why: String?
    @Lenient public var brain: [String]
    @Lenient public var brainKnown: Bool
}

extension APIClient {
    public func botInternet(_ id: String) async throws -> BotInternetState { try await request(.get, "/api/bots/\(id)/internet") }
}

extension ApprovalRequest {
    public var site: String? { kind == .site ? preview : nil }
}

extension AcornStore {
    public func setInternet(_ choice: InternetAccess? = nil, adding: [String] = [], removing: String? = nil, bot id: String) async throws {
        try await serializingAccessChanges { [self] in
            guard let now = bot(id)?.permissions, let mode = choice ?? now.internet else { return }
            if now.internet == nil, mode == .sites || mode == .off && !now.network { throw await api.versionMismatch() }
            let list = ((now.sites ?? []) + adding).filter { $0 != removing }
            _ = try await updateBot(id, BotPatch(permissions: now.with(internet: mode, sites: list)))
        }
    }
}
