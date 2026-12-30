import Foundation
import Security

public struct ServerAccount: Codable, Hashable, Identifiable, Sendable {
    public var serverURL: URL
    public var token: String
    public var deviceId: String
    public var serverName: String
    public var addedAt: Date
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

public protocol CredentialStore: Sendable {
    func readAccounts() throws -> [ServerAccount]
    func saveAccounts(_ accounts: [ServerAccount]) throws
}

extension CredentialStore {
    public func loadAccounts() -> [ServerAccount] { (try? readAccounts()) ?? [] }
}

enum TestProgram {
    static let isRunning = ["swiftpm-testing-helper", "xctest"].contains(ProcessInfo.processInfo.processName)
        || ProcessInfo.processInfo.environment["XCTestConfigurationFilePath"] != nil
        || NSClassFromString("XCTestCase") != nil
}

enum Keychain {
    static let isClosed = TestProgram.isRunning
    static let closed = errSecNotAvailable

    static func find(_ query: [String: Any]) -> (OSStatus, AnyObject?) {
        guard !isClosed else { return (closed, nil) }
        var result: AnyObject?
        return (SecItemCopyMatching(query as CFDictionary, &result), result)
    }

    static func update(_ query: [String: Any], _ change: [String: Any]) -> OSStatus {
        isClosed ? closed : SecItemUpdate(query as CFDictionary, change as CFDictionary)
    }

    static func add(_ item: [String: Any]) -> OSStatus {
        isClosed ? closed : SecItemAdd(item as CFDictionary, nil)
    }

    static func delete(_ query: [String: Any]) -> OSStatus {
        isClosed ? closed : SecItemDelete(query as CFDictionary)
    }

    static func accounts(_ item: [String: Any]) throws -> [ServerAccount] {
        var query = item
        query[kSecReturnData as String] = true
        query[kSecMatchLimit as String] = kSecMatchLimitOne
        let (status, result) = find(query)
        if status == errSecItemNotFound || isClosed { return [] }
        guard status == errSecSuccess, let data = result as? Data else { throw failure(status, String(localized: "Couldn't read the sign-in from the keychain.")) }
        return try AcornJSON.decoder.decode([ServerAccount].self, from: data)
    }

    static func failure(_ status: OSStatus, _ message: String) -> AcornError {
        AcornError(code: "keychain_\(status)", message: message, hint: SecCopyErrorMessageString(status, nil) as String?)
    }
}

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
        var status = Keychain.update(baseQuery, update)
        if status == errSecItemNotFound {
            var add = baseQuery
            add[kSecValueData as String] = data
            add[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlock
            add[kSecAttrLabel as String] = "Acorn servers"
            status = Keychain.add(add)
        }
        guard status == errSecSuccess else { throw Keychain.failure(status, String(localized: "Couldn't save the server sign-in to the keychain.")) }
    }
}

public final class InMemoryCredentialStore: CredentialStore, @unchecked Sendable {
    private let lock = NSLock()
    private var accounts: [ServerAccount]
    public init(_ accounts: [ServerAccount] = []) { self.accounts = accounts }
    public func readAccounts() -> [ServerAccount] { lock.withLock { accounts } }
    public func saveAccounts(_ accounts: [ServerAccount]) throws { lock.withLock { self.accounts = accounts } }
}
