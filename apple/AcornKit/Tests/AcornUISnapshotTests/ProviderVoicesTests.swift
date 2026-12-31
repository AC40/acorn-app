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

    @Test(arguments: ["speech_no_voices", "speech_error"]) func anOwnServerWithoutAListAsksForTheName(_ code: String) async throws {
        let voices = try await load(VoiceProvider.ownServer, refusal(code))
        #expect(voices.needsName && voices.list.isEmpty)
    }

    @Test func aListIsForItsProvider() async throws {
        let own = try await load(VoiceProvider.ownServer, .json(200, #"[{"id":"af_heart","name":"Heart"}]"#))
        #expect(own.provider == VoiceProvider.ownServer && own.list.map(\.id) == ["af_heart"] && !own.needsName)
        #expect(!(try await load(VoiceProvider.openAI, .json(200, "[]"))).needsName)
    }

    @Test func aPastedVoiceIsAddedAndCanBeRemoved() async throws {
        let api = APIClient(baseURL: Fixtures.serverURL, transport: ScriptedTransport(answers: [
            "POST /api/voice/custom-voices": .json(200, #"{"id":"eokb0hhuVX3JuAiUKucB","name":"Schorsch","category":"library","labels":{"gender":"male"}}"#),
            "DELETE /api/voice/custom-voices/eokb0hhuVX3JuAiUKucB": .json(204, ""),
            "GET /api/voice/voices": .json(200, #"[{"id":"g","name":"George","category":"premade"},{"id":"m","name":"Mine","category":"professional"}]"#),
        ]))
        let added = try await api.addCustomVoice("https://elevenlabs.io/app/voice-library?voiceId=eokb0hhuVX3JuAiUKucB")
        #expect(added.id == "eokb0hhuVX3JuAiUKucB" && added.isCustom && added.words == "Male")
        try await api.removeCustomVoice(added.id)
        #expect(try await api.voices(of: VoiceProvider.elevenLabs).filter(\.isCustom).isEmpty)
        #expect(CustomVoiceEntry.offered(by: VoiceProvider.elevenLabs) && !CustomVoiceEntry.offered(by: VoiceProvider.openAI) && !CustomVoiceEntry.offered(by: VoiceProvider.ownServer))
    }

    @Test func anOlderServerSaysThatItCannotAddAVoice() async {
        let api = APIClient(baseURL: Fixtures.serverURL, transport: ScriptedTransport(answers: [
            "POST /api/voice/custom-voices": .json(404, #"{"error":{"code":"not_found","message":"There is no such API endpoint.","hint":"Update the app or the server so both speak the same protocol."}}"#),
        ]))
        let refused = await #expect(throws: AcornError.self) { try await api.addCustomVoice("eokb0hhuVX3JuAiUKucB") }
        #expect(refused?.isVersionMismatch == true)
    }

    @Test func aRealFaultIsSaid() async {
        await #expect(throws: AcornError.self) { try await load(VoiceProvider.ownServer, refusal("speech_unreachable")) }
        await #expect(throws: AcornError.self) { try await load(VoiceProvider.openAI, refusal("speech_error")) }
    }

    @Test func aBotKeepsWhoseVoiceItIs() {
        let device = BotVoice(system: "anna", systemName: "Anna")
        let typed = device.choosing("af_heart", named: nil, of: VoiceProvider.ownServer)
        #expect(typed == BotVoice(id: "af_heart", name: "af_heart", provider: VoiceProvider.ownServer, system: "anna", systemName: "Anna"))
        #expect(device.choosing("x", named: "Lily", of: VoiceProvider.elevenLabs).provider == nil)
        #expect(typed.choosing("", named: nil, of: VoiceProvider.ownServer) == device)
    }

    @Test func aSampleSpeaksALanguageItHasWordsFor() {
        #expect(SpeechCenter.greeting("Marin", "de-DE") == "Hallo, ich bin Marin. So klinge ich.")
        #expect(SpeechCenter.greeting("Marin", "ja") == nil)
    }
}
