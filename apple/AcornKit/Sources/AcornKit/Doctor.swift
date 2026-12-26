import Foundation

/// What one check of the server found (`GET /api/doctor`).
public struct ServerCheck: Codable, Hashable, Identifiable, Sendable {
    public enum State: String, OpenEnum {
        case ok, warn, fail
        public static var unknownValue: Self { .warn }
    }
    /// The page of the app where the user mends it.
    public enum Page: String, OpenEnum {
        case backups, copies, storage, agents, unknown
        public static var unknownValue: Self { .unknown }
    }
    public var id: String
    public var name: String
    public var state: State
    @Lenient public var message: String
    public var hint: String?
    /// The server can mend it by itself.
    @Lenient public var canFix: Bool
    public var page: Page?
    /// What to run in a shell of the server.
    public var command: String?

    public init(id: String, name: String, state: State, message: String, hint: String? = nil, canFix: Bool = false, page: Page? = nil, command: String? = nil) {
        self.id = id
        self.name = name
        self.state = state
        self.message = message
        self.hint = hint
        self.canFix = canFix
        self.page = page
        self.command = command
    }
}

extension APIClient {
    private struct Checks: Codable, Sendable {
        @Lenient var checks: [ServerCheck]

        /// The server always checks something: an empty list must not read as "all is well".
        var read: [ServerCheck] {
            get throws {
                if checks.isEmpty { throw AcornError.from(DecodingError.dataCorrupted(.init(codingPath: [], debugDescription: "No checks"))) } // stays English
                return checks
            }
        }
    }

    public func checkServer() async throws -> [ServerCheck] {
        let c: Checks = try await request(.get, "/api/doctor")
        return try c.read
    }

    /// Mends one problem and checks again.
    public func fixServer(_ id: String) async throws -> [ServerCheck] {
        let c: Checks = try await request(.post, "/api/doctor/\(Self.esc(id))/fix", body: Empty())
        return try c.read
    }
}
