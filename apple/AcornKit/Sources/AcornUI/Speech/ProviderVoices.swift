import AcornKit

/// The voices of the provider that speaks. Those of another one do not fit,
/// so the list knows whose voices it holds.
struct ProviderVoices: Equatable {
    var provider: String
    var list: [VoiceOption]

    /// The user's own server may have no list. Its name of a voice is typed then.
    var needsName: Bool { provider == VoiceProvider.ownServer && list.isEmpty }

    static func load(of provider: String, from api: APIClient) async throws -> ProviderVoices {
        do {
            return ProviderVoices(provider: provider, list: try await api.voices(of: provider))
        } catch let e as AcornError where provider == VoiceProvider.ownServer && e.code == "speech_error" {
            // It answered, but not with voices. A server that does not answer has another code.
            return ProviderVoices(provider: provider, list: [])
        }
    }
}

extension BotVoice {
    /// The same with this voice of the provider; "" = the one from Settings.
    func choosing(_ id: String, named name: String?, of provider: String) -> BotVoice {
        var v = self
        v.id = id.isEmpty ? nil : id
        v.name = id.isEmpty ? nil : name ?? id
        // Without a provider it is a voice of ElevenLabs, as older apps save it.
        v.provider = id.isEmpty || provider == VoiceProvider.elevenLabs ? nil : provider
        return v
    }
}
