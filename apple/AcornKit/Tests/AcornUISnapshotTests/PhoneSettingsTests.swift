#if os(macOS)
import AcornBlob
import Foundation
import SwiftUI
import Testing
@testable import AcornKit
@testable import AcornUI
import AcornFixtures

/// Settings › iPhone, About and the way in with a link, with made-up states.
@MainActor
@Suite("iPhone settings", .serialized)
struct PhoneSettingsTests {
    let team = AppleTeam(id: "ABCDE12345", name: "Sam Miller (Personal Team)", isFree: true)
    func phone(developerMode: Bool = true, reachable: Bool = true, paired: Bool = true) -> ApplePhone {
        ApplePhone(id: "p", udid: "u", name: "Sam’s iPhone", model: "iPhone 17", system: "26.2", developerMode: developerMode, paired: paired, reachable: reachable)
    }
    func install(opened: Bool) -> PhoneInstall {
        PhoneInstall(phone: phone(), team: team, bundleId: "app.acorn.abcde12345", version: "0.2.0", installedAt: .now, expires: .now + 7 * 86_400, opened: opened)
    }

    @Test func theButtonWaitsForEverything() {
        #expect(!PhoneSetup(xcode: .missing).isReady)
        #expect(!PhoneSetup(xcode: .ready(version: "26.6"), teams: [team]).isReady)
        #expect(!PhoneSetup(xcode: .ready(version: "26.6"), phones: [phone()]).isReady)
        #expect(!PhoneSetup(xcode: .ready(version: "26.6"), teams: [team], phones: [phone(developerMode: false)]).isReady)
        #expect(!PhoneSetup(xcode: .ready(version: "26.6"), teams: [team], phones: [phone(reachable: false)]).isReady)
        #expect(PhoneSetup(xcode: .ready(version: "26.6"), teams: [team], phones: [phone()]).isReady)
    }

    @Test func theInstallIsRemembered() throws {
        let file = FileManager.default.temporaryDirectory.appendingPathComponent("acorn-iphone-\(UUID().uuidString)/iphone.json")
        defer { try? FileManager.default.removeItem(at: file.deletingLastPathComponent()) }
        try FileManager.default.createDirectory(at: file.deletingLastPathComponent(), withIntermediateDirectories: true)
        try AcornJSON.encoder.encode(install(opened: true)).write(to: file)
        let setup = PhoneSetup(file: file)
        #expect(setup.installed?.keepsFresh == true)
        setup.setKeepsFresh(false)
        #expect(PhoneSetup(file: file).installed?.keepsFresh == false)
        #expect(PhoneSetup(file: file).installed?.opened == true)
    }

    @Test func newerVersionsAreShown() {
        #expect(AppUpdate(latest: "0.3.0").newer(than: "0.2.0") == "0.3.0")
        #expect(AppUpdate(latest: "0.2.0").newer(than: "0.2.0") == nil)
        #expect(AppUpdate(latest: "0.2.0").newer(than: "0.2.0-dev") == nil)
        #expect(AppUpdate().newer(than: "0.2.0") == nil)
    }

    @Test func aPastedLinkFillsBothFields() async throws {
        let app = await Stage.app()
        app.handle(url: URL(string: "acorn://pair?url=https%3A%2F%2Fa.example&code=tj2quutiqqy7b5jezwgzg5odt3cs7gjo")!)
        #expect(app.onboarding.hasLinkCode)
        #expect(app.onboarding.serverText == "https://a.example")
        app.onboarding.code = "123456"
        #expect(!app.onboarding.hasLinkCode)
    }

    @Test func pictures() async throws {
        let app = await Stage.app()
        let store = try #require(app.store)
        let theme = AcornTheme.current
        defer { AcornTheme.current = theme; TextScale.current = 1 }
        let ready = PhoneInstaller.Xcode.ready(version: "26.6")
        let states: [(String, PhoneSetup, CGFloat)] = [
            ("new", PhoneSetup(xcode: .missing), 620),
            ("almost", PhoneSetup(xcode: ready, teams: [team], phones: [phone(developerMode: false)]), 640),
            ("working", PhoneSetup(xcode: ready, teams: [team], phones: [phone()], step: .profile(2, of: 3)), 620),
            ("trust", PhoneSetup(xcode: ready, teams: [team], phones: [phone()], installed: install(opened: false)), 860),
            ("error", PhoneSetup(xcode: ready, teams: [team], phones: [phone()], installed: install(opened: true), error: PhoneInstaller.explain("has not been explicitly trusted by the user", phone: phone())), 900),
        ]
        for (name, look, scale) in [("acorn", AcornTheme.acorn, 1.0), ("glass", .glass, 1.0), ("quiet", .quiet, 1.0), ("large", .acorn, 1.5)] as [(String, AcornTheme, CGFloat)] {
            AcornTheme.current = look
            TextScale.current = scale
            for (state, setup, height) in states where scale == 1 || state == "trust" {
                await Snapshot.record("macos-phone-\(state)-\(name)", size: CGSize(width: 620, height: height * (scale > 1 ? 1.5 : 1)), schemes: look == .acorn && scale == 1 ? .both : .light) {
                    PhoneSettings(setup).padding(24).frame(maxHeight: .infinity, alignment: .top).environment(app).environment(store).font(TextScale.font(size: 13, weight: nil, design: nil))
                }
            }
            await Snapshot.record("macos-about-\(name)", size: CGSize(width: 620, height: 480 * scale), schemes: .light) {
                VStack { AboutView(); AppUpdateGroup(update: AppUpdate(latest: "9.0.0")) }.padding(24).environment(app).environment(store).font(TextScale.font(size: 13, weight: nil, design: nil))
            }
        }
        TextScale.current = 1
        AcornTheme.current = .acorn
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
