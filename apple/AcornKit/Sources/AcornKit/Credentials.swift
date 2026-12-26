import Foundation
import Security

/// A server this device is paired with.
public struct ServerAccount: Codable, Hashable, Identifiable, Sendable {
    public var serverURL: URL
    public var token: String
    public var deviceId: String
    public var serverName: String
    public var addedAt: Date
    /// Its other addresses. Nil: only `serverURL`, which stays the name of the account.
    public var addresses: ServerAddresses?

    public var id: String { serverURL.absoluteString + "#" + deviceId }

    public init(serverURL: URL, token: String, deviceId: String, serverName: String, addedAt: Date = Date()) {
        self.serverURL = serverURL
        self.token = token
        self.deviceId = deviceId
        self.serverName = serverName
        self.addedAt = addedAt
    }
}

/// Where server URLs and device tokens are kept.
public protocol CredentialStore: Sendable {
    /// Empty when there is no sign-in; throws when it can't be read now.
    func readAccounts() throws -> [ServerAccount]
    func saveAccounts(_ accounts: [ServerAccount]) throws
}

extension CredentialStore {
    /// For readers to whom "not signed in" and "can't be read now" are the same.
    public func loadAccounts() -> [ServerAccount] { (try? readAccounts()) ?? [] }
}

/// What both keychain stores share.
enum Keychain {
    static func accounts(_ item: [String: Any]) throws -> [ServerAccount] {
        var query = item
        query[kSecReturnData as String] = true
        query[kSecMatchLimit as String] = kSecMatchLimitOne
        var result: AnyObject?
        let status = SecItemCopyMatching(query as CFDictionary, &result)
        if status == errSecItemNotFound { return [] }
        guard status == errSecSuccess, let data = result as? Data else { throw failure(status, String(localized: "Couldn't read the sign-in from the keychain.")) }
        return try AcornJSON.decoder.decode([ServerAccount].self, from: data)
    }

    static func failure(_ status: OSStatus, _ message: String) -> AcornError {
        AcornError(code: "keychain_\(status)", message: message, hint: SecCopyErrorMessageString(status, nil) as String?)
    }
}

/// Keychain storage (generic password item holding the account list as JSON).
public struct KeychainCredentialStore: CredentialStore {
    public let service: String
    public let account: String

    public init(service: String = "app.acorn.servers", account: String = "accounts") {
        self.service = service
        self.account = account
    }

    private var baseQuery: [String: Any] {
        [kSecClass as String: kSecClassGenericPassword,
         kSecAttrService as String: service,
         kSecAttrAccount as String: account]
    }

    public func readAccounts() throws -> [ServerAccount] { try Keychain.accounts(baseQuery) }

    public func saveAccounts(_ accounts: [ServerAccount]) throws {
        let data = try AcornJSON.encoder.encode(accounts)
        let update: [String: Any] = [kSecValueData as String: data]
        var status = SecItemUpdate(baseQuery as CFDictionary, update as CFDictionary)
        if status == errSecItemNotFound {
            var add = baseQuery
            add[kSecValueData as String] = data
            add[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlock
            add[kSecAttrLabel as String] = "Acorn servers"
            status = SecItemAdd(add as CFDictionary, nil)
        }
        guard status == errSecSuccess else { throw Keychain.failure(status, String(localized: "Couldn't save the server sign-in to the keychain.")) }
    }
}

/// In-memory storage for tests and previews.
public final class InMemoryCredentialStore: CredentialStore, @unchecked Sendable {
    private let lock = NSLock()
    private var accounts: [ServerAccount]
    public init(_ accounts: [ServerAccount] = []) { self.accounts = accounts }
    public func readAccounts() -> [ServerAccount] { lock.withLock { accounts } }
    public func saveAccounts(_ accounts: [ServerAccount]) throws { lock.withLock { self.accounts = accounts } }
}
