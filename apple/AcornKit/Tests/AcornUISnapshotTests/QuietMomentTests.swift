import AcornFixtures
import AcornKit
import Foundation
import Testing
@testable import AcornUI

/// When the notes of a version come up by themselves.
@Suite("The moment for What's New")
struct QuietMomentTests {
    private func offer(to app: AppModel, _ defaults: UserDefaults) async {
        await app.offerWhatsNew(WhatsNewTests.notes, version: "0.4.0", defaults: defaults, pause: .milliseconds(1), windowIsFree: { true })
    }

    private func updated() async -> (AppModel, UserDefaults) {
        let app = await Stage.app()
        app.wasUsedBefore = true
        return (app, UserDefaults(suiteName: "whats-new-\(UUID().uuidString)")!)
    }

    @Test func theyComeOnceAfterAnUpdate() async {
        let (app, defaults) = await updated()
        await offer(to: app, defaults)
        #expect(app.showsWhatsNew && defaults.string(forKey: WhatsNew.key) == "0.4.0")
        app.showsWhatsNew = false
        await offer(to: app, defaults)
        #expect(!app.showsWhatsNew)
    }

    @Test func theyWaitForAMessageThatIsBeingWritten() async {
        let (app, defaults) = await updated()
        var asked = 0
        app.composerHasDraft = { asked += 1; return asked < 5 }
        await offer(to: app, defaults)
        #expect(app.showsWhatsNew && asked == 5)
    }
}
