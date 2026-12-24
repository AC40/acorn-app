import Testing
import Foundation
@testable import AcornKit
import AcornFixtures

/// Favorites and updates; everything else is the fixtures.
nonisolated struct UpdatesTransport: HTTPTransport {
    var fails = false

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        let url = request.url!
        func answer(_ json: String, _ status: Int = 200) -> (Data, HTTPURLResponse) {
            (Data(json.utf8), HTTPURLResponse(url: url, statusCode: status, httpVersion: "HTTP/1.1", headerFields: ["Content-Type": "application/json"])!)
        }
        let method = request.httpMethod ?? "GET"
        guard method != "GET", !url.path.hasSuffix("/read") else { return try await FixtureTransport().send(request) }
        if fails { return answer(#"{"error":{"code":"x","message":"No."}}"#, 409) }
        switch url.path {
        case "/api/favorite-models":
            let b = try JSONSerialization.jsonObject(with: request.httpBody ?? Data()) as? [String: Any]
            guard b?["kind"] as? String == "acp", b?["agentId"] as? String == "claude-acp", b?["provider"] == nil, b?["favorite"] as? Bool == true else { return answer("{}", 400) }
            return answer(#"{"favorites":[{"kind":"acp","agentId":"claude-acp","model":"claude-opus-5-5"},{"kind":"acp","agentId":"claude-acp","model":"claude-haiku-5-5"}]}"#)
        case let p where p.hasSuffix("/update"): return answer(#"{"started":true}"#, 202)
        default: return try await FixtureTransport().send(request)
        }
    }
}

@Suite("Favorite models and agent updates")
@MainActor
struct FavoritesAndUpdatesTests {
    private let opus = Brain.acp("claude-acp", model: "claude-opus-5-5"), haiku = Brain.acp("claude-acp", model: "claude-haiku-5-5")

    private func loaded(fails: Bool = false) async -> AcornStore {
        let store = AcornStore(account: Fixtures.account, transport: UpdatesTransport(fails: fails))
        await Fixtures.load(store, threadsFor: [])
        return store
    }
    private func event(_ type: String, _ data: String) throws -> ServerEvent {
        try AcornJSON.decoder.decode(EventEnvelope.self, from: Data(#"{"type":"\#(type)","seq":1,"data":\#(data)}"#.utf8)).event
    }

    @Test func aStarHoldsForTheModelAndNotForItsOptions() async throws {
        let store = await loaded()
        #expect(store.isFavorite(opus) && !store.isFavorite(haiku))
        var high = opus
        high.options = ["effort": "high"]
        #expect(store.isFavorite(high))
        #expect(!store.isFavorite(.api("anthropic", model: "claude-opus-5-5")))
        #expect(!store.isFavorite(.acp("claude-acp")))
        try await store.setFavorite(haiku, true)
        #expect(store.isFavorite(haiku) && store.isFavorite(opus))
    }

    @Test func aRefusedStarGoesBack() async {
        let store = await loaded(fails: true)
        await #expect(throws: AcornError.self) { try await store.setFavorite(haiku, true) }
        #expect(!store.isFavorite(haiku) && store.isFavorite(opus))
        await #expect(throws: AcornError.self) { try await store.setFavorite(opus, false) }
        #expect(store.isFavorite(opus))
    }

    @Test func anOlderServerHasNoFavorites() throws {
        let old = try AcornJSON.decoder.decode(BrainCatalog.self, from: Data(#"{"agents":[],"providers":[]}"#.utf8))
        #expect(old.favorites == nil)
        let agent = try AcornJSON.decoder.decode(AgentInfo.self, from: Data(#"{"id":"a","name":"A","version":"1","installed":true}"#.utf8))
        #expect(!agent.updateAvailable && !agent.updating && agent.installedVersion == nil)
    }

    @Test func starsOfAnotherDeviceArrive() throws {
        guard case .favoriteModelsUpdated(let list) = try event("favorite_models.updated", #"{"favorites":[{"kind":"api","provider":"openrouter","model":"m"}]}"#)
        else { throw CancellationError() }
        #expect(list == [FavoriteModel(.api("openrouter", model: "m"))!])
    }

    @Test func updatesAreCountedAndStarted() async throws {
        let store = await loaded()
        #expect(store.agentUpdates.map(\.id) == ["codex-acp"])
        try await store.updateAllAgents()
        #expect(store.agent("codex-acp")?.updating == true && store.agentUpdates.count == 1)
        let refused = await loaded(fails: true)
        await #expect(throws: AcornError.self) { try await refused.updateAgent("codex-acp") }
        #expect(refused.agent("codex-acp")?.updating == false)
    }
}
