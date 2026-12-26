import Foundation
import Testing
@testable import AcornKit

struct VoiceProviderTests {
    private func info(_ settings: String, providers: String = "") throws -> VoiceInfo {
        try AcornJSON.decoder.decode(VoiceInfo.self, from: Data("""
        {"status":{"state":"needs_key"},"models":[],"settings":{"voiceId":"lily","voiceName":"Lily","model":"m","speed":1,"interruptions":true\(settings)}\(providers)}
        """.utf8))
    }

    @Test func anOlderServerKnowsOnlyElevenLabs() throws {
        let i = try info("")
        #expect(i.providers.isEmpty && i.missingProvider == nil && !i.canSpeak)
        #expect(i.settings.hears == "elevenlabs" && i.settings.speaks == "elevenlabs")
        #expect(i.settings.voiceNow == "lily" && i.settings.voiceNameNow == "Lily")
    }

    @Test func theVoiceBelongsToTheProviderThatSpeaks() throws {
        let providers = #","providers":[{"id":"elevenlabs","name":"ElevenLabs","ready":true,"exact":true},{"id":"openai","name":"OpenAI","ready":false},{"id":"voice-server","name":"Own server","ready":true,"exact":true}]"#
        var i = try info(#","listenWith":"openai","speakWith":"voice-server","openaiVoice":"marin","serverVoice":"af_heart""#, providers: providers)
        #expect(i.settings.voiceNow == "af_heart" && i.missingProvider == "openai")
        #expect(i.canSpeak) // reading aloud works while calls lack a key
        i.settings.speakWith = "openai"
        #expect(i.settings.voiceNameNow == "Marin" && !i.canSpeak)

        let own = BotVoice(id: "af_heart", provider: "voice-server")
        #expect(own.id(for: "voice-server") == "af_heart" && own.id(for: "elevenlabs") == nil)
        #expect(BotVoice(id: "lily").id(for: "elevenlabs") == "lily" && BotVoice(id: "lily").id(for: "openai") == nil)
    }

    @Test func aChoiceSavesOnlyItsOwnField() throws {
        func voice(_ id: String, _ name: String) -> VoiceOption { VoiceOption(id: id, name: name, labels: [:]) }
        func json(_ p: VoiceSettingsPatch) throws -> NSDictionary { try JSONSerialization.jsonObject(with: AcornJSON.encoder.encode(p)) as! NSDictionary }
        #expect(try json(.init(voice: voice("marin", "Marin"), of: "openai")) == ["openaiVoice": "marin"])
        #expect(try json(.init(voice: voice("x", "X"), of: "voice-server")) == ["serverVoice": "x"])
        #expect(try json(.init(voice: voice("x", "X"), of: "elevenlabs")) == ["voiceId": "x", "voiceName": "X"])
        #expect(VoiceSettingsPatch(speakWith: "openai").changesProvider && !VoiceSettingsPatch(speed: 1).changesProvider)
    }

    @Test func theSpeechServerIsNoBrain() throws {
        let p = try AcornJSON.decoder.decode(ProviderInfo.self, from: Data(#"{"id":"voice-server","name":"Own server","kind":"voice_server","configured":true,"baseUrl":"http://box:8000"}"#.utf8))
        #expect(p.kind == .voiceServer && p.isVoice)
    }

    @Test func aTestCarriesItsSound() throws {
        let t = try AcornJSON.decoder.decode(VoiceTrial.self, from: Data(#"{"speaking":{"provider":"openai","ok":true,"seconds":0.8},"listening":{"provider":"openai","ok":false,"seconds":0,"message":"No."},"heard":"","audio":"UklGRg=="}"#.utf8))
        #expect(t.audio == Data("RIFF".utf8) && !t.listening.ok)
    }

    @Test func onlyANewServerKnowsVoices() throws {
        #expect(try info("").voicePrint == nil)
        #expect(try info("", providers: #","voicePrint":{"taught":false,"at":null}"#).voicePrint == VoicePrint(taught: false))
        #expect(try info("", providers: #","voicePrint":{"taught":true,"at":"2026-12-25T02:00:00Z"}"#).voicePrint?.at != nil)
    }
}
