import CryptoKit
import Foundation
import Testing
@testable import AcornKit

@Suite("Releases")
struct ReleaseTests {
    @Test func versionsCompareByNumber() {
        #expect(AcornRelease.isNewer("0.10.0", than: "0.9.9"))
        #expect(AcornRelease.isNewer("1.0.0", than: "0.99.0"))
        #expect(!AcornRelease.isNewer("0.2.0", than: "0.2.0"))
        #expect(!AcornRelease.isNewer("0.1.9", than: "0.2.0"))
        #expect(!AcornRelease.isNewer("<html>", than: "0.2.0"))
        #expect(!AcornRelease.isNewer("0.3.0", than: "unknown"))
    }

    @Test func nightlyVersionsComeBeforeTheirRelease() {
        for (a, b) in [("0.4.5-nightly.10", "0.4.5-nightly.9"), ("0.4.5-nightly.9", "0.4.4"), ("0.4.5", "0.4.5-nightly.9"), ("0.5.0-nightly.1", "0.4.5-nightly.9")] {
            #expect(AcornRelease.isNewer(a, than: b) && !AcornRelease.isNewer(b, than: a), "\(a) \(b)")
        }
        #expect(!AcornRelease.isNewer("0.4.5-nightly.9", than: "0.4.5-nightly.9"))
        #expect(AcornRelease.takes("0.4.5-nightly.9", over: "0.4.4"))
        #expect(!AcornRelease.takes("0.4.5-nightly.9", over: "0.4.5"))
        #expect(!AcornRelease.takes("0.9.0", over: "0.4.5"), "a release in the place of the nightly versions")
        #expect(AcornRelease.files(ofNightly: "0.4.5-nightly.9").absoluteString == "https://github.com/AC40/acorn-app/releases/download/v0.4.5-nightly.9")
    }

    @Test func checksumsAreFoundByTheWholeName() {
        let a = String(repeating: "a", count: 64), b = String(repeating: "B", count: 64)
        let sums = "\(a)  Acorn-mac.zip.old\n\(b)  Acorn-mac.zip\nshort  VERSION\n"
        #expect(AcornRelease.checksum(of: "Acorn-mac.zip", in: sums) == b.lowercased())
        #expect(AcornRelease.checksum(of: "VERSION", in: sums) == nil)
        #expect(AcornRelease.checksum(of: "Acorn-iOS.ipa", in: sums) == nil)
    }

    @Test func onlyASignedVersionIsTaken() throws {
        let key = Curve25519.Signing.PrivateKey(), other = Curve25519.Signing.PrivateKey()
        let own = key.publicKey.rawRepresentation.base64EncodedString()
        let version = Data("0.4.0\n".utf8)
        let sums = Data("\(SHA256.hash(data: version).map { String(format: "%02x", $0) }.joined())  VERSION\n".utf8)
        let signature = try key.signature(for: sums)
        func code(_ version: Data, _ sums: Data, _ signature: Data, _ keys: [String]) -> String {
            do { return try AcornRelease.check(version: version, sums: sums, signature: signature, keys: keys) } catch { return AcornError.from(error).code }
        }
        #expect(code(version, sums, signature, [own]) == "0.4.0")
        #expect(code(version, sums, signature, AcornRelease.keys + [own]) == "0.4.0", "a second key")
        #expect(code(version, sums, signature, AcornRelease.keys) == "release_signature")
        #expect(code(version, sums, try other.signature(for: sums), [own]) == "release_signature")
        #expect(code(version, sums + Data("x".utf8), signature, [own]) == "release_signature")
        #expect(code(version, sums, Data(), [own]) == "release_signature")
        #expect(code(Data("0.9.0\n".utf8), sums, signature, [own]) == "bad_release", "an old release under a new number")
    }

    @Test func theKeysAreKeys() {
        for key in AcornRelease.keys { #expect(Data(base64Encoded: key)?.count == 32) }
    }
}

@Suite("Pairing links")
struct PairingLinkTests {
    let code = "tj2quutiqqy7b5jezwgzg5odt3cs7gjo"

    @Test func aLinkOfDaysHasALongCode() throws {
        let url = try #require(URL(string: "acorn://pair?url=https%3A%2F%2Fa.example&code=\(code)"))
        #expect(DeepLink(url: url) == .pair(server: URL(string: "https://a.example")!, code: code))
        #expect(DeepLink(url: DeepLink.pair(server: URL(string: "https://a.example")!, code: code).url) == .pair(server: URL(string: "https://a.example")!, code: code))
    }

    @Test func theServersOwnPageIsTaken() throws {
        #expect(DeepLink(url: URL(string: "https://a.example/connect#\(code)")!) == .pair(server: URL(string: "https://a.example")!, code: code))
        #expect(DeepLink(url: URL(string: "http://box:7899/connect#\(code)")!) == .pair(server: URL(string: "http://box:7899")!, code: code))
        #expect(DeepLink(url: URL(string: "https://a.example/connect")!) == nil)
        #expect(DeepLink(url: URL(string: "https://a.example/other#\(code)")!) == nil)
    }

    @Test func codes() {
        #expect(DeepLink.pairingCode("123 456") == "123456")
        #expect(DeepLink.pairingCode("123456") == "123456")
        #expect(DeepLink.pairingCode("12345") == nil)
        #expect(DeepLink.pairingCode("a1b2c3d4e5f6") == nil)
        #expect(DeepLink.pairingCode(" \(code)\n") == code)
        #expect(DeepLink.pairingCode(code + "/../x") == nil)
    }
}

#if os(macOS)
@Suite("iPhone installer")
struct PhoneInstallerTests {
    let phone = ApplePhone(id: "1", udid: "2", name: "Sam’s iPhone", model: "iPhone 17", system: "26.2", developerMode: true, paired: true, reachable: true)

    @Test func devicesFromDevicectl() throws {
        let json = #"""
        {"result":{"devices":[
         {"identifier":"W","hardwareProperties":{"udid":"w","platform":"watchOS"},"deviceProperties":{},"connectionProperties":{}},
         {"identifier":"FAR","hardwareProperties":{"udid":"f","platform":"iOS","marketingName":"iPhone 15"},"deviceProperties":{"name":"A","osVersionNumber":"26.1","developerModeStatus":"disabled"},"connectionProperties":{"pairingState":"paired","tunnelState":"unavailable"}},
         {"identifier":"NEAR","hardwareProperties":{"udid":"n","platform":"iOS","marketingName":"iPhone 17","reality":"physical"},"deviceProperties":{"name":"B","osVersionNumber":"26.2","developerModeStatus":"enabled"},"connectionProperties":{"pairingState":"paired","tunnelState":"disconnected"}},
         {"identifier":"SIM","hardwareProperties":{"udid":"s","platform":"iOS","reality":"simulated"},"deviceProperties":{},"connectionProperties":{}}]}}
        """#
        let found = try PhoneInstaller.phones(from: Data(json.utf8))
        #expect(found.map(\.id) == ["NEAR", "FAR"])
        #expect(found[0].reachable && found[0].developerMode)
        #expect(!found[1].reachable && !found[1].developerMode)
    }

    @Test func paidTeamsComeFirst() {
        let value: [String: Any] = ["a": [["teamID": "FREE1", "teamName": "Sam (Personal Team)", "isFreeProvisioningTeam": 1]],
                                    "b": [["teamID": "PAID1", "teamName": "Firm", "isFreeProvisioningTeam": 0], ["teamID": "FREE1", "teamName": "again", "isFreeProvisioningTeam": 1]]]
        let teams = PhoneInstaller.teams(from: value)
        #expect(teams.map(\.id) == ["PAID1", "FREE1"])
        #expect(teams[1].isFree)
        #expect(PhoneInstaller.teams(from: nil).isEmpty)
    }

    @Test func anAccountWithoutALoadedTeamIsStillAnAccount() {
        let accounts = PhoneInstaller.accounts(from: ["list": [["identifier": "ACCOUNT"]]])
        #expect(accounts == ["ACCOUNT"])
        #expect(PhoneInstaller.teams(xcode: nil, xcodebuild: nil, accounts: accounts).isEmpty)
        #expect(PhoneInstaller.teams(xcode: [String: Any](), xcodebuild: nil, accounts: accounts).isEmpty)
    }

    private func saved(_ teams: [String: String]) -> [String: Any] {
        teams.mapValues { [["teamID": $0, "teamName": "Sam", "isFreeProvisioningTeam": true] as [String: Any]] }
    }

    @Test func theTeamOfTheSignedInAccountCountsAndNotAnOldOne() {
        func teams(_ xcode: [String: String], _ xcodebuild: [String: String], accounts: Set<String> = ["NOW"]) -> [String] {
            PhoneInstaller.teams(xcode: saved(xcode), xcodebuild: saved(xcodebuild), accounts: accounts).map(\.id)
        }
        #expect(teams(["BEFORE": "OLD"], ["NOW": "TEAM"]) == ["TEAM"])
        #expect(teams(["BEFORE": "OLD"], ["BEFORE": "OLD"]).isEmpty)
        #expect(teams([:], ["NOW": "TEAM", "BEFORE": "OLD"]) == ["TEAM"])
        #expect(teams(["NOW": "XCODE"], ["NOW": "XCODEBUILD"]) == ["XCODE"])
        #expect(PhoneInstaller.teams(xcode: ["NOW": [[String: Any]]()], xcodebuild: saved(["NOW": "TEAM"]), accounts: ["NOW"]).map(\.id) == ["TEAM"])
        #expect(teams(["NOW": "ONE"], ["ALSO": "TWO"], accounts: ["NOW", "ALSO"]).sorted() == ["ONE", "TWO"])
    }

    @Test func withoutAnAccountInTheListXcodesTeamsStay() {
        #expect(PhoneInstaller.teams(xcode: saved(["ANY": "TEAM"]), xcodebuild: saved(["OTHER": "OLD"]), accounts: []).map(\.id) == ["TEAM"])
        #expect(PhoneInstaller.teams(xcode: nil, xcodebuild: saved(["OTHER": "OLD"]), accounts: []).isEmpty)
    }

    @Test func aRenewalFindsItsTeamAfterANewSignIn() {
        #expect(PhoneInstaller.savedTeam("TEAM", xcode: saved(["BEFORE": "TEAM"]), xcodebuild: nil)?.id == "TEAM")
        #expect(PhoneInstaller.savedTeam("TEAM", xcode: nil, xcodebuild: saved(["BEFORE": "TEAM"]))?.id == "TEAM")
        #expect(PhoneInstaller.savedTeam("TEAM", xcode: saved(["NOW": "OTHER"]), xcodebuild: nil) == nil)
    }

    @Test func oddXcodeSettingsGiveNoAccountAndNoTeam() {
        let odd: [Any?] = [nil, "text", 1, ["a"], ["a": "text"], ["a": [String]()], ["a": ["text", 1]], ["a": [["identifier": 1]]], ["a": [["teamID": 1]]]]
        for value in odd {
            #expect(PhoneInstaller.accounts(from: value).isEmpty)
            #expect(PhoneInstaller.teams(xcode: value, xcodebuild: value, accounts: ["a"]).isEmpty)
        }
        #expect(PhoneInstaller.accounts(from: ["a": ["text", ["identifier": "ACCOUNT"]]]) == ["ACCOUNT"])
    }

    @Test(arguments: [
        ("error: No Accounts: Add a new account in Accounts settings.", "phone_account"),
        ("error: iOS 26.5 is not installed. Please download and install the platform from Xcode > Settings > Components.", "phone_platform"),
        ("ERROR: … has not been explicitly trusted by the user", "phone_not_trusted"),
        ("The maximum number of installed apps using a free developer profile has been reached", "phone_app_limit"),
        ("error: Your maximum App ID limit has been reached. You may create up to 10 App IDs every 7 days.", "phone_id_limit"),
        ("Unable to launch because the device was not, or could not be, unlocked", "phone_locked"),
        ("ERROR: The operation timed out", "phone_unreachable"),
        ("error: something new", "phone_install"),
    ])
    func whatAppleSaysBecomesWhatToDo(output: String, code: String) {
        let e = PhoneInstaller.explain("noise\n" + output + "\nnoise", phone: phone)
        #expect(e.code == code)
        #expect(e.hint?.isEmpty == false)
    }

    @Test func renewsInTime() {
        let start = Date(timeIntervalSince1970: 1_800_000_000), day = 86_400.0
        var i = PhoneInstall(phone: phone, team: AppleTeam(id: "T", name: "T", isFree: true), bundleId: "x", version: "0.2.0", installedAt: start, expires: start + 7 * day)
        #expect(!i.isDue(version: "0.2.0", now: start + 4 * day))
        #expect(i.isDue(version: "0.2.0", now: start + 5.5 * day))
        #expect(i.isDue(version: "0.3.0", now: start + day))
        i.keepsFresh = false
        #expect(!i.isDue(version: "0.3.0", now: start + 6.9 * day))
    }

    @Test func theLogDoesNotHoldThePairingLink() {
        let link = DeepLink.pair(server: URL(string: "http://box:7777")!, code: "123456").url.absoluteString
        let shown = PhoneInstaller.hidingLinks(of: ["--payload-url", link, "app.acorn"], in: "$ xcrun --payload-url \(link) app.acorn\nopened \(link)\n")
        #expect(shown == "$ xcrun --payload-url … app.acorn\nopened …\n")
    }

    @Test func aBundleGetsTheIdsOfTheUser() throws {
        let folder = FileManager.default.temporaryDirectory.appendingPathComponent("acorn-patch-\(UUID().uuidString)", isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: folder) }
        func write(_ v: [String: Any], _ name: String) throws { try PropertyListSerialization.data(fromPropertyList: v, format: .xml, options: 0).write(to: folder.appendingPathComponent(name)) }
        try write(["CFBundleIdentifier": "app.acorn.ios.share", "Other": "stays"], "Info.plist")
        try write(["keychain-access-groups": ["ABC123.app.acorn.shared"]], "rights.plist")
        let ids = PhoneInstaller.Ids(team: "ABC123")
        try PhoneInstaller.patch(folder, id: ids.app + ".share", ids: ids, rights: folder.appendingPathComponent("rights.plist"))
        let info = try #require(PhoneInstaller.profile(folder.appendingPathComponent("Info.plist")))
        #expect(info["CFBundleIdentifier"] as? String == "app.acorn.abc123.share")
        #expect(info["AcornAppGroup"] as? String == "group.app.acorn.abc123")
        #expect(info["AcornKeychainGroup"] as? String == "ABC123.app.acorn.shared")
        #expect(info["Other"] as? String == "stays")
    }

    @Test func theStubProjectIsAPropertyList() throws {
        let plist = try PropertyListSerialization.propertyList(from: Data(PhoneInstaller.stubProject(id: "app.acorn.abc", team: "ABC").utf8), format: nil) as? [String: Any]
        #expect((plist?["objects"] as? [String: Any])?.count == 12)
    }
}
#endif
