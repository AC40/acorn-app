#if os(macOS)
import AcornBlob
import Foundation
import SwiftUI
import Testing
@testable import AcornKit
@testable import AcornUI
import AcornFixtures

/// Settings › Devices › Acorn for iPhone, About and the way in with a link, with made-up states.
@MainActor
private enum Made {
    static let team = AppleTeam(id: "ABCDE12345", name: "Sam Miller (Personal Team)", isFree: true)
    static func phone(developerMode: Bool = true, reachable: Bool = true, paired: Bool = true) -> ApplePhone {
        ApplePhone(id: "p", udid: "u", name: "Sam’s iPhone", model: "iPhone 17", system: "26.2", developerMode: developerMode, paired: paired, reachable: reachable)
    }
    static func install(opened: Bool) -> PhoneInstall {
        PhoneInstall(phone: phone(), team: team, bundleId: "app.acorn.abcde12345", version: "0.2.0", installedAt: .now, expires: .now + 7 * 86_400, opened: opened)
    }
}

@MainActor
@Suite("iPhone settings", .serialized)
struct PhoneSettingsTests {
    @Test func theButtonWaitsForEverything() {
        #expect(!PhoneSetup(xcode: .missing).isReady)
        #expect(!PhoneSetup(xcode: .ready(version: "26.6"), teams: [Made.team]).isReady)
        #expect(!PhoneSetup(xcode: .ready(version: "26.6"), phones: [Made.phone()]).isReady)
        #expect(!PhoneSetup(xcode: .ready(version: "26.6"), teams: [Made.team], phones: [Made.phone(developerMode: false)]).isReady)
        #expect(!PhoneSetup(xcode: .ready(version: "26.6"), teams: [Made.team], phones: [Made.phone(reachable: false)]).isReady)
        #expect(PhoneSetup(xcode: .ready(version: "26.6"), teams: [Made.team], phones: [Made.phone()]).isReady)
    }

    @Test func theInstallIsRemembered() throws {
        let file = FileManager.default.temporaryDirectory.appendingPathComponent("acorn-iphone-\(UUID().uuidString)/iphone.json")
        defer { try? FileManager.default.removeItem(at: file.deletingLastPathComponent()) }
        try FileManager.default.createDirectory(at: file.deletingLastPathComponent(), withIntermediateDirectories: true)
        try AcornJSON.encoder.encode(Made.install(opened: true)).write(to: file)
        let setup = PhoneSetup(file: file)
        #expect(setup.installed?.keepsFresh == true)
        setup.setKeepsFresh(false)
        #expect(PhoneSetup(file: file).installed?.keepsFresh == false)
        #expect(PhoneSetup(file: file).installed?.opened == true)
    }

    /// Without the record nobody signs the iPhone's app again in time.
    @Test func aRecordThatCannotBeSavedIsSaid() throws {
        let folder = FileManager.default.temporaryDirectory.appendingPathComponent("acorn-iphone-\(UUID().uuidString)"), file = folder.appendingPathComponent("iphone.json")
        defer { try? FileManager.default.removeItem(at: folder) }
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        try AcornJSON.encoder.encode(Made.install(opened: true)).write(to: file)
        let setup = PhoneSetup(file: file)
        try FileManager.default.removeItem(at: folder)
        try Data().write(to: folder) // a file where the folder should be
        setup.setKeepsFresh(false)
        #expect(setup.error != nil)
    }

    @Test func newerVersionsAreShown() {
        #expect(AppUpdate(latest: "0.3.0").newer(than: "0.2.0") == "0.3.0")
        #expect(AppUpdate(latest: "0.2.0").newer(than: "0.2.0") == nil)
        #expect(AppUpdate(latest: "0.2.0").newer(than: "0.2.0-dev") == nil)
        #expect(AppUpdate().newer(than: "0.2.0") == nil)
        let now = Date.now
        #expect(AppUpdate.isDue(looked: nil, now: now) && AppUpdate.isDue(looked: now - AppUpdate.every, now: now))
        #expect(!AppUpdate.isDue(looked: now - 60, now: now))
    }

    /// Each Mac has its own choice, and asks once when the server has another one.
    @Test func thisMacAsksBeforeItFollowsTheServer() async throws {
        let name = "nightlies-\(UUID().uuidString)", defaults = try #require(UserDefaults(suiteName: name))
        defer { defaults.removePersistentDomain(forName: name) }
        // Nothing answers there, so a look finds nothing.
        let nowhere = AcornRelease(folder: URL(string: "http://127.0.0.1:9/")!)
        func update() -> AppUpdate { AppUpdate(release: nowhere, latest: "0.4.4", defaults: defaults) }
        let first = update()
        first.serverChose(nightlies: false, server: "a")
        #expect(first.question == nil && !first.nightlies)
        first.serverChose(nightlies: true, server: "a")
        #expect(first.question == true && !first.nightlies && first.latest == "0.4.4")
        await first.answer(follow: false)
        #expect(first.question == nil && !first.nightlies)
        // Not again, but another server is another question.
        let second = update()
        second.serverChose(nightlies: true, server: "a")
        #expect(second.question == nil)
        second.serverChose(nightlies: true, server: "b")
        #expect(second.question == true)
        await second.answer(follow: true)
        #expect(second.nightlies && second.latest == nil && update().nightlies)
        // The server goes back, and the Mac asks again.
        second.serverChose(nightlies: false, server: "b")
        #expect(second.question == false && second.nightlies)
        // The switch of this Mac is an answer, too.
        await second.setNightlies(false)
        #expect(second.question == nil && !update().nightlies)
    }

    @Test func aPastedLinkFillsBothFields() async throws {
        let app = await Stage.app()
        app.handle(url: URL(string: "acorn://pair?url=https%3A%2F%2Fa.example&code=tj2quutiqqy7b5jezwgzg5odt3cs7gjo")!)
        #expect(app.onboarding.hasLinkCode)
        #expect(app.onboarding.serverText == "https://a.example")
        app.onboarding.code = "123456"
        #expect(!app.onboarding.hasLinkCode)
    }
}

@Suite("iPhone settings pictures", .serialized, .pictures)
struct PhoneSettingsPictures {
    @Test func pictures() async throws {
        let team = Made.team
        let app = await Stage.app()
        let store = try #require(app.store)
        let ready = PhoneInstaller.Xcode.ready(version: "26.6")
        let states: [(String, PhoneSetup, CGFloat)] = [
            ("new", PhoneSetup(xcode: .missing), 620),
            ("almost", PhoneSetup(xcode: ready, teams: [team], phones: [Made.phone(developerMode: false)]), 640),
            ("working", PhoneSetup(xcode: ready, teams: [team], phones: [Made.phone()], step: .profile(2, of: 3)), 620),
            ("trust", PhoneSetup(xcode: ready, teams: [team], phones: [Made.phone()], installed: Made.install(opened: false)), 860),
            ("error", PhoneSetup(xcode: ready, teams: [team], phones: [Made.phone()], installed: Made.install(opened: true), error: PhoneInstaller.explain("has not been explicitly trusted by the user", phone: Made.phone())), 900),
        ]
        for (name, theme, scale) in [("acorn", AcornTheme.acorn, 1.0), ("glass", .glass, 1.0), ("quiet", .quiet, 1.0), ("large", .acorn, 1.5)] as [(String, AcornTheme, CGFloat)] {
            let look = Look(theme: theme, scale: scale)
            for (state, setup, height) in states where scale == 1 || state == "trust" {
                await Snapshot.record("macos-phone-\(state)-\(name)", size: CGSize(width: 620, height: height * (scale > 1 ? 1.5 : 1)), schemes: theme == .acorn && scale == 1 ? .both : .light, look: look) {
                    PhoneSettings(setup).padding(24).frame(maxHeight: .infinity, alignment: .top).environment(app).environment(store).font(TextScale.font(size: 13, weight: nil, design: nil))
                }
            }
            await Snapshot.record("macos-about-\(name)", size: CGSize(width: 620, height: 480 * scale), schemes: .light, look: look) {
                VStack { AboutView(); AppUpdateGroup(update: AppUpdate(latest: "9.0.0")) }.padding(24).environment(app).environment(store).font(TextScale.font(size: 13, weight: nil, design: nil))
            }
        }
        for (name, step, code) in [("welcome", OnboardingModel.Step.welcome, ""), ("link", .connect, "tj2quutiqqy7b5jezwgzg5odt3cs7gjo"), ("done", .done, "")] {
            let fresh = await Stage.app()
            fresh.onboarding.step = step
            fresh.onboarding.serverText = "https://203-0-113-7.sslip.io"
            fresh.onboarding.code = code
            await Snapshot.record("macos-start-\(name)", size: CGSize(width: 900, height: 680), schemes: .light, settle: 1.2) { OnboardingView().environment(fresh) }
        }
    }
}
#endif
