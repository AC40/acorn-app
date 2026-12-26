import AcornFixtures
@testable import AcornKit
import Foundation
import Testing

@MainActor @Suite struct FixtureTransportTests {
    /// Remembers what the fixtures refused.
    private final class Watched: HTTPTransport, @unchecked Sendable {
        private let lock = NSLock()
        private var paths: [String] = []
        var refused: [String] { lock.withLock { paths } }

        func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
            let answer = try await FixtureTransport().send(request)
            if answer.1.statusCode >= 400 { lock.withLock { paths.append(request.url!.path) } }
            return answer
        }
    }

    @Test func everythingTheAppLoadsHasAFixture() async {
        let watched = Watched()
        let store = AcornStore(account: Fixtures.account, transport: watched)
        await Fixtures.load(store)
        #expect(watched.refused.isEmpty && !store.bots.isEmpty)
    }

    /// The store and the screens drop an answer they cannot read, so a wrong
    /// fixture would look like an empty server.
    @Test func theAnswersOfAnUnusedServerCanBeRead() async throws {
        let api = APIClient(baseURL: Fixtures.serverURL, transport: FixtureTransport())
        _ = try await (api.apple(), api.approvalSettings(), api.backups(), api.chatList(), api.eventCatalog(), api.features())
        _ = try await (api.groups(), api.linkPreviewsEnabled(), api.mail(), api.pages(), api.tasks(), api.turnSettings(), api.voiceInfo(), api.voiceTerms())
        _ = try await (api.learned(bot: "bot_pip"), api.memoryReach(bot: "bot_pip"), api.chief("bot_pip"), api.work("bot_pip"), api.told("bot_pip"))
        _ = try await (api.knownAddresses(), api.calendars(), api.deviceSettings(), api.checkServer(), api.detailedLog(), api.ruleSuggestions(), api.voiceServerModels())
        _ = try await (api.serverUpdate(), AcornStore(account: Fixtures.account, transport: FixtureTransport()).priceSettings())
        let _: Spending = try await api.request(.get, "/api/usage/spending")
    }

    @Test func aWrongPathIsRefused() async throws {
        let (body, answer) = try await FixtureTransport().send(URLRequest(url: Fixtures.serverURL.appending(path: "/api/botz")))
        #expect(answer.statusCode == 404 && String(decoding: body, as: UTF8.self).contains("/api/botz"))
    }
}
