import Foundation

// Copies of the automatic backups in another place (SFTP or S3).

/// Where the copies go and how that works. Passwords only go in, never out.
public struct OffsiteStatus: Codable, Hashable, Sendable {
    public enum Kind: String, OpenEnum, CaseIterable {
        case sftp, s3
        public static var unknownValue: Self { .sftp }
    }
    public enum SignIn: String, OpenEnum, CaseIterable {
        /// `key`: the server makes one; the user allows it at the other place.
        case password, key
        public static var unknownValue: Self { .password }
    }
    public enum State: String, OpenEnum {
        /// `waiting`: on, and nothing was copied yet. `late`: no copy for days.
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
    /// The password that locks the copies is set.
    @Lenient public var hasPassword: Bool
    @Lenient public var hasLogin: Bool
    /// The line for `~/.ssh/authorized_keys` of the other server.
    public var publicKey: String?
    /// The fingerprint of the other server, once it is known.
    public var hostKey: String?
    public var state: State
    public var message: String?
    public var hint: String?
    public var code: String?
    public var lastOkAt: Date?
    public var lastTryAt: Date?
    public var fetched: BackupOutcome?

    public var isSetUp: Bool { hasPassword && !place.isEmpty }
    public var needsAttention: Bool { state == .failed || state == .late }

    /// The place in a few words, empty when there is none.
    public var place: String {
        switch kind {
        case .sftp: host.isEmpty ? "" : (user.isEmpty ? host : "\(user)@\(host)") + (port == 22 ? "" : ":\(port)")
        case .s3: bucket.isEmpty ? "" : String(localized: "\(bucket) at \(URL(string: endpoint)?.host() ?? endpoint)")
        }
    }
}

/// What changes; the rest stays.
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
    /// Locks the copies.
    public var password: String?
    /// The password of the SFTP user, or the secret key for S3.
    public var login: String?
    /// Trust the key that the SFTP server shows next.
    public var forgetHostKey: Bool?

    public init(on: Bool? = nil, keep: Int? = nil, forgetHostKey: Bool? = nil) {
        self.on = on
        self.keep = keep
        self.forgetHostKey = forgetHostKey
    }
}

/// One file in the other place.
public struct OffsiteCopy: Codable, Hashable, Identifiable, Sendable {
    public var name: String
    public var size: Int64
    public var createdAt: Date
    /// This server made it. Only those are ever removed.
    @Lenient public var own: Bool
    public var id: String { name }
}

extension APIClient {
    public func saveOffsite(_ p: OffsitePatch) async throws -> BackupOverview { try await request(.patch, "/api/backups/offsite", body: p) }

    /// Signs in, writes a small file, reads it back and removes it.
    public func testOffsite() async throws -> BackupOverview { try await slow("/api/backups/offsite/test") }
    public func copyOffsite() async throws -> BackupOverview { try await request(.post, "/api/backups/offsite/copy", body: Empty()) }
    public func offsiteCopies() async throws -> [OffsiteCopy] { try await request(.get, "/api/backups/offsite/files") }

    /// Brings a copy to the list of backups on the server. It is not put back yet.
    public func fetchOffsite(_ name: String) async throws -> BackupOverview {
        try await request(.post, "/api/backups/offsite/files/\(Self.esc(name))/fetch", body: Empty())
    }

    /// The other place may take its time to answer.
    private func slow(_ path: String) async throws -> BackupOverview {
        var req = try makeRequest(.post, path, body: Data("{}".utf8))
        req.timeoutInterval = 90
        do { return try AcornJSON.decoder.decode(BackupOverview.self, from: await raw(req)) } catch { throw AcornError.from(error) }
    }
}
