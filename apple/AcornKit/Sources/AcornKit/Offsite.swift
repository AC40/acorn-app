import Foundation

public struct OffsiteStatus: Codable, Hashable, Sendable {
    public enum Kind: String, OpenEnum, CaseIterable {
        case sftp, s3
        public static var unknownValue: Self { .sftp }
    }
    public enum SignIn: String, OpenEnum, CaseIterable {
        case password, key
        public static var unknownValue: Self { .password }
    }
    public enum State: String, OpenEnum {
        case off, waiting, ok, failed, late
        public static var unknownValue: Self { .waiting }
    }
    @Lenient public var on: Bool
    public var kind: Kind
    @Lenient public var folder: String
    @Lenient public var keep: Int
    @Lenient public var host: String
    @Lenient public var port: Int
    @Lenient public var user: String
    public var signIn: SignIn
    @Lenient public var endpoint: String
    @Lenient public var region: String
    @Lenient public var bucket: String
    @Lenient public var accessKey: String
    @Lenient public var hasPassword: Bool
    @Lenient public var hasLogin: Bool
    public var publicKey: String?
    public var hostKey: String?
    public var state: State
    public var message: String?
    public var hint: String?
    public var code: String?
    public var lastOkAt: Date?
    public var fetched: BackupOutcome?

    public var isSetUp: Bool { hasPassword && !place.isEmpty }
    public var needsAttention: Bool { state == .failed || state == .late }

    public var place: String {
        switch kind {
        case .sftp: host.isEmpty ? "" : (user.isEmpty ? host : "\(user)@\(host)") + (port == 22 ? "" : ":\(port)")
        case .s3: bucket.isEmpty ? "" : String(localized: "\(bucket) at \(URL(string: endpoint)?.host() ?? endpoint)")
        }
    }
}

public struct OffsitePatch: Codable, Sendable, Equatable {
    public var on: Bool?
    public var kind: OffsiteStatus.Kind?
    public var folder: String?
    public var keep: Int?
    public var host: String?
    public var port: Int?
    public var user: String?
    public var signIn: OffsiteStatus.SignIn?
    public var endpoint: String?
    public var region: String?
    public var bucket: String?
    public var accessKey: String?
    public var password: String?
    public var login: String?
    public var forgetHostKey: Bool?

    public init(on: Bool? = nil, keep: Int? = nil, forgetHostKey: Bool? = nil) {
        self.on = on
        self.keep = keep
        self.forgetHostKey = forgetHostKey
    }
}

public struct OffsiteCopy: Codable, Hashable, Identifiable, Sendable {
    public var name: String
    public var size: Int64
    public var createdAt: Date
    @Lenient public var own: Bool
    public var id: String { name }
}

extension APIClient {
    private static let placeTimeout = ServerLimit.offsitePlace + 30

    public func saveOffsite(_ p: OffsitePatch) async throws -> BackupOverview { try await request(.patch, "/api/backups/offsite", body: p) }

    public func testOffsite() async throws -> BackupOverview { try await request(.post, "/api/backups/offsite/test", body: Empty(), timeout: Self.placeTimeout) }
    public func copyOffsite() async throws -> BackupOverview { try await request(.post, "/api/backups/offsite/copy", body: Empty()) }
    public func offsiteCopies() async throws -> [OffsiteCopy] { try await request(.get, "/api/backups/offsite/files", timeout: Self.placeTimeout) }

    public func fetchOffsite(_ name: String) async throws -> BackupOverview {
        try await request(.post, "/api/backups/offsite/files/\(Self.esc(name))/fetch", body: Empty())
    }
}
