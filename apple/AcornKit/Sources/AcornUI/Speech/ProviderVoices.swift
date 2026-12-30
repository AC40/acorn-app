import AcornKit

struct ProviderVoices: Equatable {
    var provider: String
    var list: [VoiceOption]

    var needsName: Bool { provider == VoiceProvider.ownServer && list.isEmpty }

    private static let noVoiceList: Set = ["speech_no_voices", "speech_error"]

    static func load(of provider: String, from api: APIClient) async throws -> ProviderVoices {
        do {
            return ProviderVoices(provider: provider, list: try await api.voices(of: provider))
        } catch let e as AcornError where provider == VoiceProvider.ownServer && noVoiceList.contains(e.code) {
            return ProviderVoices(provider: provider, list: [])
        }
    }
}

extension BotVoice {
    func choosing(_ id: String, named name: String?, of provider: String) -> BotVoice {
        var v = self
        v.id = id.isEmpty ? nil : id
        v.name = id.isEmpty ? nil : name ?? id
        v.provider = id.isEmpty || provider == VoiceProvider.elevenLabs ? nil : provider
        return v
    }
}
