import Foundation

public struct ServerUpdate: Codable, Hashable, Sendable {
    public enum State: String, OpenEnum {
        case idle, waiting, running, done, failed
        public static var unknownValue: Self { .idle }
    }
    public var version: String
    public var latest: String?
    @Lenient public var newer: Bool
    public var checkedAt: Date?
    @Lenient public var can: Bool
    public var reason: String?
    public var hint: String?
    public var command: String?
    @Lenient public var canAuto: Bool
    public var autoHint: String?
    public var autoCommand: String?
    @Lenient public var auto: Bool
    @Lenient public var canNightlies: Bool
    @Lenient public var nightlies: Bool
    @Lenient public var busy: [String]
    public var state: State
    public var from: String?
    public var to: String?
    public var step: String?
    public var message: String?
    public var at: Date?

    public func offered(deviceFound: String?) -> String? {
        let found = deviceFound.flatMap { nightlies || !AcornRelease.isNightly($0) ? $0 : nil }
        let known = [newer ? latest : nil, found].compactMap(\.self).filter { AcornRelease.isNewer($0, than: version) }
        return known.max { AcornRelease.isNewer($1, than: $0) }
    }
}

extension APIClient {
    public func serverUpdate() async throws -> ServerUpdate { try await request(.get, "/api/update") }
    public func lookForServerUpdate() async throws -> ServerUpdate { try await request(.post, "/api/update/check", body: Empty()) }
    public func updateServer(whenIdle: Bool) async throws -> ServerUpdate {
        struct Body: Codable, Sendable { var whenIdle: Bool }
        return try await request(.post, "/api/update", body: Body(whenIdle: whenIdle))
    }
    public func setServerAutoUpdate(_ on: Bool) async throws -> ServerUpdate {
        struct Body: Codable, Sendable { var auto: Bool }
        return try await request(.put, "/api/update", body: Body(auto: on))
    }
    public func setServerNightlies(_ on: Bool) async throws -> ServerUpdate {
        struct Body: Codable, Sendable { var nightlies: Bool }
        return try await request(.put, "/api/update", body: Body(nightlies: on))
    }
    public func forgetServerUpdate() async throws -> ServerUpdate { try await request(.delete, "/api/update") }
}
