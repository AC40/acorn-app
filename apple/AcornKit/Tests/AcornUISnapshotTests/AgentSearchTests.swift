import AcornKit
import Foundation
import Testing
@testable import AcornUI

@MainActor @Suite("Search in the agents of Brains")
struct AgentSearchTests {
    private let agents = try! AcornJSON.decoder.decode([AgentInfo].self, from: Data(#"""
    [{"id":"goose","name":"Goose","description":"A local agent"},
     {"id":"qwen","name":"Qwen Code","description":"Alibaba's coding assistant","featured":true},
     {"id":"claude","name":"Claude Agent","description":"Anthropic's agent","installed":true,"ready":true}]
    """#.utf8))

    private func ids(_ typed: String, showAll: Bool = false) -> [String] {
        AgentsAndKeysView.listed(agents, matching: typed, showAll: showAll).map(\.id)
    }

    @Test func withoutWordsOnlyFeaturedAndInstalledAgentsShow() {
        #expect(ids("") == ["claude", "qwen"])
        #expect(ids("", showAll: true) == ["claude", "qwen", "goose"])
    }

    @Test func wordsFindAgentsBehindShowAll() {
        #expect(ids("goo") == ["goose"])
    }

    @Test func wordsFindNamesAndDescriptions() {
        #expect(ids("ALIBABA") == ["qwen"])
        #expect(ids("agent") == ["claude", "goose"])
        #expect(ids("nothing").isEmpty)
    }
}
