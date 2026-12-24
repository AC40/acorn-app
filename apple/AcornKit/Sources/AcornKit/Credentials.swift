import Foundation
import Security

/// A server this device is paired with.
public struct ServerAccount: Codable, Hashable, Identifiable, Sendable {
    public var serverURL: URL
    public var token: String
    public var deviceId: String
    public var serverName: String
    public var addedAt: Date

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
    func loadAccounts() -> [ServerAccount]
    func saveAccounts(_ accounts: [ServerAccount]) throws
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

    public func loadAccounts() -> [ServerAccount] {
        var query = baseQuery
        query[kSecReturnData as String] = true
        query[kSecMatchLimit as String] = kSecMatchLimitOne
        var result: AnyObject?
        guard SecItemCopyMatching(query as CFDictionary, &result) == errSecSuccess, let data = result as? Data else { return [] }
        return (try? AcornJSON.decoder.decode([ServerAccount].self, from: data)) ?? []
    }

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
        guard status == errSecSuccess else {
            throw AcornError(code: "keychain_\(status)", message: "Couldn't save the server sign-in to the keychain.",
                             hint: SecCopyErrorMessageString(status, nil) as String?)
        }
    }
}

/// In-memory storage for tests and previews.
public final class InMemoryCredentialStore: CredentialStore, @unchecked Sendable {
    private let lock = NSLock()
    private var accounts: [ServerAccount]
    public init(_ accounts: [ServerAccount] = []) { self.accounts = accounts }
    public func loadAccounts() -> [ServerAccount] { lock.withLock { accounts } }
    public func saveAccounts(_ accounts: [ServerAccount]) throws { lock.withLock { self.accounts = accounts } }
}
