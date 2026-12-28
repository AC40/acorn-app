import Foundation

public struct NtfySettings: Codable, Hashable, Sendable {
    public static let publicServer = "https://ntfy.sh"

    @Lenient public var enabled: Bool
    @Lenient public var server: String
    @Lenient public var topic: String
    @Lenient public var fullText: Bool
    @Lenient public var approvals: Bool
    @Lenient public var answers: Bool
    @Lenient public var notes: Bool
    @Lenient public var errors: Bool
    @Lenient public var hasToken: Bool
    @Lenient public var subscribeUrl: String
    public var problem: String?

    public var isPublicServer: Bool { server == Self.publicServer }
    public var host: String { URLComponents(string: server)?.host ?? server }
}

public struct NtfyInput: Encodable, Hashable, Sendable {
    public var enabled: Bool?
    public var server: String?
    public var topic: String?
    public var token: String?
    public var fullText: Bool?
    public var approvals: Bool?
    public var answers: Bool?
    public var notes: Bool?
    public var errors: Bool?

    public init(enabled: Bool? = nil, server: String? = nil, topic: String? = nil, token: String? = nil, fullText: Bool? = nil,
                approvals: Bool? = nil, answers: Bool? = nil, notes: Bool? = nil, errors: Bool? = nil) {
        self.enabled = enabled
        self.server = server
        self.topic = topic
        self.token = token
        self.fullText = fullText
        self.approvals = approvals
        self.answers = answers
        self.notes = notes
        self.errors = errors
    }
}

extension APIClient {
    public func ntfy() async throws -> NtfySettings { try await request(.get, "/api/ntfy") }
    public func setNtfy(_ input: NtfyInput) async throws -> NtfySettings { try await request(.patch, "/api/ntfy", body: input) }
    public func testNtfy() async throws -> NtfySettings { try await request(.post, "/api/ntfy/test", body: Empty()) }
}
