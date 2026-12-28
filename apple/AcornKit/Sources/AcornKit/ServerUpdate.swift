import Foundation

/// How the server can be updated, and how far an update is (`GET /api/update`).
public struct ServerUpdate: Codable, Hashable, Sendable {
    public enum State: String, OpenEnum {
        /// `waiting`: for the bots to be done.
        case idle, waiting, running, done, failed
        public static var unknownValue: Self { .idle }
    }
    public var version: String
    /// The newest version, when the server has looked.
    public var latest: String?
    @Lenient public var newer: Bool
    public var checkedAt: Date?
    /// The server can do it. If not: why, and the command to run there.
    @Lenient public var can: Bool
    public var reason: String?
    public var hint: String?
    public var command: String?
    /// It can also update itself at night, without being asked. When only that is
    /// missing: how to get it.
    @Lenient public var canAuto: Bool
    public var autoHint: String?
    public var autoCommand: String?
    /// New versions are installed at night.
    @Lenient public var auto: Bool
    /// The user may choose nightly versions for the server. Each Mac has its own choice.
    @Lenient public var canNightlies: Bool
    @Lenient public var nightlies: Bool
    /// What an update would interrupt.
    @Lenient public var busy: [String]
    public var state: State
    public var from: String?
    public var to: String?
    public var step: String?
    public var message: String?
    public var at: Date?

    /// The version to install: the one the server or this device found. A server
    /// that takes only releases does not hear of the nightly version of a device.
    public func offered(deviceFound: String?) -> String? {
        let found = deviceFound.flatMap { nightlies || !AcornRelease.isNightly($0) ? $0 : nil }
        let known = [newer ? latest : nil, found].compactMap(\.self).filter { AcornRelease.isNewer($0, than: version) }
        return known.max { AcornRelease.isNewer($1, than: $0) }
    }
}

extension APIClient {
    public func serverUpdate() async throws -> ServerUpdate { try await request(.get, "/api/update") }
    /// The server asks the download page for the newest version.
    public func lookForServerUpdate() async throws -> ServerUpdate { try await request(.post, "/api/update/check", body: Empty()) }
    /// Starts the update, or lets it wait until no bot works.
    public func updateServer(whenIdle: Bool) async throws -> ServerUpdate {
        struct Body: Codable, Sendable { var whenIdle: Bool }
        return try await request(.post, "/api/update", body: Body(whenIdle: whenIdle))
    }
    /// Installs new versions at night without being asked, or no longer.
    public func setServerAutoUpdate(_ on: Bool) async throws -> ServerUpdate {
        struct Body: Codable, Sendable { var auto: Bool }
        return try await request(.put, "/api/update", body: Body(auto: on))
    }
    /// Nightly versions, for this server and its apps, or only releases.
    public func setServerNightlies(_ on: Bool) async throws -> ServerUpdate {
        struct Body: Codable, Sendable { var nightlies: Bool }
        return try await request(.put, "/api/update", body: Body(nightlies: on))
    }
    /// Takes back an update that waits, or forgets how the last one ended.
    public func forgetServerUpdate() async throws -> ServerUpdate { try await request(.delete, "/api/update") }
}
