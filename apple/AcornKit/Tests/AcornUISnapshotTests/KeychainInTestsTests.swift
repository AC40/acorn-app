import Foundation
import Security
import Testing
@testable import AcornKit

@Suite("The keychain of the user in a test")
struct KeychainInTestsTests {
    private let nobodysItem: [String: Any] = [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: "acorn-test-\(UUID().uuidString)"]

    @Test func aTestNeverReachesIt() throws {
        try #require(Keychain.isClosed, "This program is not known as a test, and could open the sign-in of the user")
        #expect(Keychain.find(nobodysItem).0 == Keychain.closed)
        #expect(Keychain.update(nobodysItem, [kSecAttrComment as String: "x"]) == Keychain.closed)
        #expect(Keychain.add([:]) == Keychain.closed)
        #expect(Keychain.delete(nobodysItem) == Keychain.closed)
    }

    @Test func aStoreInATestIsEmptyAndRefusesToSave() throws {
        try #require(Keychain.isClosed)
        let store = KeychainCredentialStore(service: "acorn-test-\(UUID().uuidString)")
        #expect(try store.readAccounts().isEmpty)
        #expect(throws: AcornError.self) { try store.saveAccounts([]) }
    }

    @Test(.readsTheSource) func onlyOnePlaceCallsTheKeychain() throws {
        for folder in ["AcornKit/Sources", "AcornKit/Tools", "AcornModules/Sources", "Apps"] {
            for (name, text) in try SourceFiles.swift(in: folder) {
                let calls = text.matches(of: /\bSec(Item(CopyMatching|Update|Add|Delete)|Keychain[A-Z]\w*)\(/).count
                #expect(calls == (name == "AcornKit/Credentials.swift" ? 4 : 0), "\(folder)/\(name): use Keychain, which is closed in a test")
            }
        }
    }
}
