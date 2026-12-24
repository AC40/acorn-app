import Foundation
import Security

/// The sign-in for the extensions: a second keychain item next to the app's
/// own (`KeychainCredentialStore`), which stays as it is. So an update never
/// touches the user's sign-in, and an older app still finds it.
///
/// - iPhone and iPad: the item is in a keychain access group that only the
///   app and its extensions have.
/// - Mac: a keychain group needs a provisioning profile there, which ends
///   after a year. The item is in the login keychain instead, and its access
///   list names the app and its extensions, by their signature. Any other
///   app is refused.
public struct SharedCredentialStore: CredentialStore {
    public let service: String
    let group: String?
    #if os(macOS)
    let readers: [URL]
    #endif

    #if os(macOS)
    /// - readers: the programs that may read the item, next to this one.
    public init(service: String = "app.acorn.shared", readers: [URL] = []) {
        self.service = service
        group = nil
        self.readers = readers
    }
    #else
    public init(service: String = "app.acorn.shared", group: String?) {
        self.service = service
        self.group = group
    }
    #endif

    /// The store of this process. Nil in a build without app extensions.
    public static let current: SharedCredentialStore? = {
        guard SharedSpace.current.isShared else { return nil }
        #if os(macOS)
        return SharedCredentialStore(readers: extensionPrograms(of: .main))
        #else
        guard let group = Bundle.main.object(forInfoDictionaryKey: SharedSpace.keychainGroupKey) as? String, !group.isEmpty else { return nil }
        return SharedCredentialStore(group: group)
        #endif
    }()

    #if os(macOS)
    /// The programs of the extensions inside the app.
    static func extensionPrograms(of app: Bundle) -> [URL] {
        guard let folder = app.builtInPlugInsURL,
              let list = try? FileManager.default.contentsOfDirectory(at: folder, includingPropertiesForKeys: nil) else { return [] }
        return list.filter { $0.pathExtension == "appex" }.compactMap { Bundle(url: $0)?.executableURL }
    }
    #endif

    private var query: [String: Any] {
        var q: [String: Any] = [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: service, kSecAttrAccount as String: "accounts"]
        if let group { q[kSecAttrAccessGroup as String] = group }
        return q
    }

    public func loadAccounts() -> [ServerAccount] { (try? readAccounts()) ?? [] }

    /// Like `loadAccounts`, but tells "no sign-in" from "the keychain said no".
    public func readAccounts() throws -> [ServerAccount] {
        var q = query
        q[kSecReturnData as String] = true
        q[kSecMatchLimit as String] = kSecMatchLimitOne
        var result: AnyObject?
        let status = SecItemCopyMatching(q as CFDictionary, &result)
        if status == errSecItemNotFound { return [] }
        guard status == errSecSuccess, let data = result as? Data else { throw Self.failure(status, "Couldn't read the sign-in from the keychain.") }
        return try AcornJSON.decoder.decode([ServerAccount].self, from: data)
    }

    /// Writes the copy. An empty list removes it.
    ///
    /// The item is made new each time: so its access list always names the
    /// extensions of the app that runs now.
    public func saveAccounts(_ accounts: [ServerAccount]) throws {
        let gone = SecItemDelete(query as CFDictionary)
        guard gone == errSecSuccess || gone == errSecItemNotFound else { throw Self.failure(gone, "Couldn't update the sign-in in the keychain.") }
        guard !accounts.isEmpty else { return }
        var add = query
        add[kSecValueData as String] = try AcornJSON.encoder.encode(accounts)
        add[kSecAttrLabel as String] = "Acorn servers (widgets and share sheet)"
        #if os(macOS)
        add[kSecAttrAccess as String] = try access()
        #else
        add[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlock
        #endif
        let status = SecItemAdd(add as CFDictionary, nil)
        guard status == errSecSuccess else { throw Self.failure(status, "Couldn't save the sign-in to the keychain.") }
    }

    #if os(macOS)
    /// The list of programs that read the item without a question. The calls
    /// are old, but nothing newer does this without a provisioning profile.
    private func access() throws -> SecAccess {
        var trusted: [SecTrustedApplication] = []
        for path in [nil] + readers.map({ Optional($0.path) }) {
            var app: SecTrustedApplication?
            let status = SecTrustedApplicationCreateFromPath(path, &app)
            guard status == errSecSuccess, let app else { throw Self.failure(status, "Couldn't share the sign-in with the widgets.") }
            trusted.append(app)
        }
        var out: SecAccess?
        let status = SecAccessCreate("Acorn servers" as CFString, trusted as CFArray, &out)
        guard status == errSecSuccess, let out else { throw Self.failure(status, "Couldn't share the sign-in with the widgets.") }
        return out
    }
    #endif

    private static func failure(_ status: OSStatus, _ message: String) -> AcornError {
        AcornError(code: "keychain_\(status)", message: message, hint: SecCopyErrorMessageString(status, nil) as String?)
    }
}

/// The server an extension or an intent talks to: the one the app shows.
public enum SharedAccount {
    public static func active(in space: SharedSpace, credentials: (any CredentialStore)?) -> ServerAccount? {
        guard let accounts = credentials?.loadAccounts(), !accounts.isEmpty else { return nil }
        let id = space.settings.activeAccount
        return accounts.first { $0.id == id } ?? accounts.first
    }
}
