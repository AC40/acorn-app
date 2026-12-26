import AcornFixtures
import AcornKit
import Foundation
import Testing
@testable import AcornUI

@Suite("Voices of a provider")
struct ProviderVoicesTests {
    private func load(_ provider: String, _ answer: ScriptedTransport.Answer) async throws -> ProviderVoices {
        try await ProviderVoices.load(of: provider, from: APIClient(baseURL: Fixtures.serverURL, transport: ScriptedTransport(answers: ["GET /api/voice/voices": answer])))
    }

    private func refusal(_ code: String) -> ScriptedTransport.Answer { .json(502, #"{"error":{"code":"\#(code)","message":"No.","hint":"Type the name of the voice."}}"#) }

    @Test func anOwnServerWithoutAListAsksForTheName() async throws {
        let voices = try await load(VoiceProvider.ownServer, refusal("speech_error"))
        #expect(voices.needsName && voices.list.isEmpty)
    }

    @Test func aListIsForItsProvider() async throws {
        let own = try await load(VoiceProvider.ownServer, .json(200, #"[{"id":"af_heart","name":"Heart"}]"#))
        #expect(own.provider == VoiceProvider.ownServer && own.list.map(\.id) == ["af_heart"] && !own.needsName)
        #expect(!(try await load(VoiceProvider.openAI, .json(200, "[]"))).needsName)
    }

    @Test func aRealFaultIsSaid() async {
        await #expect(throws: AcornError.self) { try await load(VoiceProvider.ownServer, refusal("speech_unreachable")) }
        await #expect(throws: AcornError.self) { try await load(VoiceProvider.openAI, refusal("speech_error")) }
    }

    @Test func aBotKeepsWhoseVoiceItIs() {
        let device = BotVoice(system: "anna", systemName: "Anna")
        let typed = device.choosing("af_heart", named: nil, of: VoiceProvider.ownServer)
        #expect(typed == BotVoice(id: "af_heart", name: "af_heart", provider: VoiceProvider.ownServer, system: "anna", systemName: "Anna"))
        // Older apps know a voice without a provider as one of ElevenLabs.
        #expect(device.choosing("x", named: "Lily", of: VoiceProvider.elevenLabs).provider == nil)
        #expect(typed.choosing("", named: nil, of: VoiceProvider.ownServer) == device)
    }

    @Test func aSampleSpeaksALanguageItHasWordsFor() {
        #expect(SpeechCenter.greeting("Marin", "de-DE") == "Hallo, ich bin Marin. So klinge ich.")
        #expect(SpeechCenter.greeting("Marin", "ja") == nil)
    }
}
