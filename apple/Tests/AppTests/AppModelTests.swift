import Testing
import Foundation
import AcornUI
import AcornKit

@MainActor
struct AppModelTests {
    @Test func pairLinkFillsOnboarding() {
        let app = AppModel(credentials: InMemoryCredentialStore([]))
        #expect(app.isOnboarding)
        app.handle(url: URL(string: "acorn://pair?url=http%3A%2F%2Fhome-server%3A7777&code=123456")!)
        #expect(app.onboarding.code == "123456")
        #expect(app.onboarding.serverText.contains("home-server"))
        #expect(app.onboarding.step == .connect)
    }

    @Test func savedAccountSkipsOnboarding() {
        let account = ServerAccount(serverURL: URL(string: "http://127.0.0.1:1")!, token: "t", deviceId: "d", serverName: "Test")
        let app = AppModel(credentials: InMemoryCredentialStore([account]))
        #expect(!app.isOnboarding)
        #expect(app.store?.account == account)
        app.store?.stop()
    }
}
