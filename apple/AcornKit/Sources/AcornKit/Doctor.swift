import Foundation

public struct ServerCheck: Codable, Hashable, Identifiable, Sendable {
    public enum State: String, OpenEnum {
        case ok, warn, fail
        public static var unknownValue: Self { .warn }
    }
    public enum Page: String, OpenEnum {
        case backups, copies, storage, agents, unknown
        public static var unknownValue: Self { .unknown }
    }
    public var id: String
    public var name: String
    public var state: State
    @Lenient public var message: String
    public var hint: String?
    @Lenient public var canFix: Bool
    public var page: Page?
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

    public func fixServer(_ id: String) async throws -> [ServerCheck] {
        let c: Checks = try await request(.post, "/api/doctor/\(Self.esc(id))/fix", body: Empty())
        return try c.read
    }
}
