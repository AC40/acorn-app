import Foundation
import Testing
@testable import AcornKit

@Suite("Links")
struct LinkTests {
    @Test func pairLink() {
        let url = DeepLink.pair(server: URL(string: "http://home-server:7777")!, code: "123456").url
        guard case .pair(let server, let code) = DeepLink(url: url) else { Issue.record("not a pair link"); return }
        #expect(server.host() == "home-server")
        #expect(code == "123456")
    }

    @Test func addressNormalize() {
        #expect(ServerAddress.normalize("home-server")?.absoluteString == "http://home-server:7777")
        #expect(ServerAddress.normalize("https://acorn.example.com")?.absoluteString == "https://acorn.example.com")
        #expect(ServerAddress.normalize("  ") == nil)
    }

    @Test func backoffGrowsAndCaps() {
        let backoff = Backoff()
        #expect(backoff.delay(attempt: 0, random: 0.5) == 0.5)
        #expect(backoff.delay(attempt: 3, random: 0.5) == 4)
        #expect(backoff.delay(attempt: 30, random: 1) == 30)
        #expect(backoff.delay(attempt: 0, random: 0) == 0.4)
    }
}
