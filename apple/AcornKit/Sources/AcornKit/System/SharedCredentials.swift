import Foundation
import Security

public struct SharedCredentialStore: CredentialStore {
    public let service: String
    let group: String?
    #if os(macOS)
    let readers: [URL]
    #endif

    #if os(macOS)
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

    public func readAccounts() throws -> [ServerAccount] { try Keychain.accounts(query) }

    public func saveAccounts(_ accounts: [ServerAccount]) throws {
        let gone = SecItemDelete(query as CFDictionary)
        guard gone == errSecSuccess || gone == errSecItemNotFound else { throw Keychain.failure(gone, String(localized: "Couldn't update the sign-in in the keychain.")) }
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
        guard status == errSecSuccess else { throw Keychain.failure(status, String(localized: "Couldn't save the sign-in to the keychain.")) }
    }

    #if os(macOS)
    /// The list of programs that read the item without a question. The calls
    /// are old, but nothing newer does this without a provisioning profile.
    private func access() throws -> SecAccess {
        var trusted: [SecTrustedApplication] = []
        for path in [nil] + readers.map({ Optional($0.path) }) {
            var app: SecTrustedApplication?
            let status = SecTrustedApplicationCreateFromPath(path, &app)
            guard status == errSecSuccess, let app else { throw Keychain.failure(status, String(localized: "Couldn't share the sign-in with the widgets.")) }
            trusted.append(app)
        }
        var out: SecAccess?
        let status = SecAccessCreate("Acorn servers" as CFString, trusted as CFArray, &out)
        guard status == errSecSuccess, let out else { throw Keychain.failure(status, String(localized: "Couldn't share the sign-in with the widgets.")) }
        return out
    }
    #endif
}

public enum SharedAccount {
    public static func active(in space: SharedSpace, credentials: (any CredentialStore)?) throws -> ServerAccount? {
        let accounts = try credentials?.readAccounts() ?? []
        let id = space.settings.activeAccount
        return accounts.first { $0.id == id } ?? accounts.first
    }
}
