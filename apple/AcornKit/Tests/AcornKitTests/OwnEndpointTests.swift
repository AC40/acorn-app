import AcornFixtures
import Foundation
import Testing
@testable import AcornKit

@Suite("Endpoints of the user")
@MainActor
struct OwnEndpointTests {
    private func store(_ t: any HTTPTransport) -> AcornStore {
        let id = UUID().uuidString
        return AcornStore(account: ServerAccount(serverURL: URL(string: "http://\(id).test")!, token: "t", deviceId: "d", serverName: "s"), transport: t)
    }

    private func endpoint(_ kind: String, _ more: String = "") -> String {
        #"{"id":"gw","name":"Gateway","kind":"\#(kind)","purpose":"brain","configured":true,"baseUrl":"https://gw.example","keyHint":null,"models":[],"lastError":null\#(more)}"#
    }

    private func sent(_ server: ScriptedServer) throws -> [String: JSONValue] {
        try AcornJSON.decoder.decode([String: JSONValue].self, from: try #require(server.bodies.first))
    }

    @Test func theFormatIsOneOfTwo() throws {
        func read(_ json: String) throws -> ProviderInfo { try AcornJSON.decoder.decode(ProviderInfo.self, from: Data(json.utf8)) }
        let new = try read(endpoint("anthropic_compatible", #","typedModels":["claude-a","claude-b"],"noModelList":true"#))
        #expect(new.kind == .anthropicCompatible && new.typedModels == ["claude-a", "claude-b"] && new.noModelList)
        let fromAnOlderServer = try read(endpoint("openai_compatible"))
        #expect(fromAnOlderServer.kind == .openaiCompatible && fromAnOlderServer.typedModels.isEmpty && !fromAnOlderServer.noModelList)
        let withNoList = try read(endpoint("openai_compatible", #","typedModels":null,"noModelList":false"#))
        #expect(withNoList.typedModels.isEmpty)
        #expect(ProviderKind.ownEndpointFormats == [.openaiCompatible, .anthropicCompatible])
        #expect(!ProviderKind.anthropic.isOwnEndpoint && !ProviderKind.voiceServer.isOwnEndpoint && ProviderKind.anthropicCompatible.isOwnEndpoint)
    }

    @Test func savingSendsTheFormatAndTheTypedModels() async throws {
        let server = ScriptedServer()
        server.on("PUT /api/providers/gw", 200, endpoint("anthropic_compatible", #","typedModels":["claude-a"],"noModelList":true"#))
        let s = store(server)
        let saved = try await s.saveProvider("gw", ProviderInput(baseUrl: "https://gw.example", enabled: true, kind: .anthropicCompatible, models: ["claude-a"]))
        #expect(saved.kind == .anthropicCompatible && saved.noModelList && s.providers.map(\.id) == ["gw"])
        let body = try sent(server)
        #expect(body["kind"] == .string("anthropic_compatible") && body["models"] == .array([.string("claude-a")]))
    }

    @Test func aKeyOfAProviderSendsNoFormat() async throws {
        let server = ScriptedServer()
        server.on("PUT /api/providers/openai", 200, #"{"id":"openai","name":"OpenAI","kind":"openai","configured":true}"#)
        try await store(server).saveProvider("openai", ProviderInput(apiKey: "sk-1", enabled: true))
        let body = try sent(server)
        #expect(body["kind"] == nil && body["models"] == nil)
    }

    @Test func anOlderServerMakesNoEndpointInTheOtherFormat() async throws {
        let server = ScriptedServer()
        server.on("PUT /api/providers/gw", 200, endpoint("openai_compatible"))
        server.on("DELETE /api/providers/gw", 204, "")
        let s = store(server)
        let refused = await #expect(throws: AcornError.self) {
            try await s.saveProvider("gw", ProviderInput(baseUrl: "https://gw.example", enabled: true, kind: .anthropicCompatible))
        }
        #expect(refused?.isVersionMismatch == true && s.providers.isEmpty && server.calls.contains("DELETE /api/providers/gw"))
    }

    @Test func anOlderServerKeepsTheEndpointThatWasThere() async throws {
        let server = ScriptedServer()
        server.on("PUT /api/providers/gw", 200, endpoint("openai_compatible"))
        let s = store(server)
        try await s.saveProvider("gw", ProviderInput(baseUrl: "https://gw.example", enabled: true, kind: .openaiCompatible))
        let refused = await #expect(throws: AcornError.self) {
            try await s.saveProvider("gw", ProviderInput(enabled: true, kind: .anthropicCompatible))
        }
        #expect(refused?.isVersionMismatch == true && s.providers.map(\.kind) == [.openaiCompatible] && !server.calls.contains("DELETE /api/providers/gw"))
    }
}
