import Foundation

public struct VoiceProvider: Codable, Hashable, Identifiable, Sendable {
    public static let elevenLabs = "elevenlabs"
    public static let openAI = "openai"
    public static let ownServer = "voice-server"

    public var id: String
    public var name: String
    @Lenient public var ready: Bool
    @Lenient public var exact: Bool

    public init(id: String, name: String, ready: Bool = false, exact: Bool = false) {
        self.id = id
        self.name = name
        self.ready = ready
        self.exact = exact
    }

    public static func inSentence(_ id: String) -> String {
        switch id {
        case openAI: "OpenAI"
        case ownServer: String(localized: "your server")
        default: "ElevenLabs"
        }
    }
}

public extension VoiceSettings {
    var hears: String { listenWith ?? VoiceProvider.elevenLabs }
    var speaks: String { speakWith ?? VoiceProvider.elevenLabs }

    var voiceNow: String {
        switch speaks {
        case VoiceProvider.openAI: openaiVoice ?? ""
        case VoiceProvider.ownServer: serverVoice ?? ""
        default: voiceId
        }
    }

    var voiceNameNow: String? {
        switch speaks {
        case VoiceProvider.openAI: openaiVoice?.capitalized
        case VoiceProvider.ownServer: (serverVoice ?? "").isEmpty ? nil : serverVoice
        default: voiceName
        }
    }
}

public extension VoiceSettingsPatch {
    init(voice: VoiceOption, of provider: String) {
        self.init()
        switch provider {
        case VoiceProvider.openAI: openaiVoice = voice.id
        case VoiceProvider.ownServer: serverVoice = voice.id
        default: (voiceId, voiceName) = (voice.id, voice.name)
        }
    }

    var changesProvider: Bool { listenWith != nil || speakWith != nil }
}

public extension VoiceInfo {
    var canSpeak: Bool { providers.first { $0.id == settings.speaks }?.ready ?? (status.state != .needsKey) }

    var missingProvider: String? {
        [settings.hears, settings.speaks].first { id in providers.contains { $0.id == id && !$0.ready } }
    }
}

public extension BotVoice {
    var owner: String { (provider ?? "").isEmpty ? VoiceProvider.elevenLabs : provider ?? "" }

    func id(for provider: String) -> String? { owner == provider && !(id ?? "").isEmpty ? id : nil }
}

extension ProviderKind: Identifiable {
    public var id: String { rawValue }
}

public struct VoiceServerModels: Codable, Hashable, Sendable {
    @Lenient public var listening: [String]
    @Lenient public var speaking: [String]

    public init(listening: [String] = [], speaking: [String] = []) {
        self.listening = listening
        self.speaking = speaking
    }
}

public struct VoiceTrial: Codable, Hashable, Sendable {
    public struct Half: Codable, Hashable, Sendable {
        public var provider: String
        public var ok: Bool
        public var seconds: Double
        public var message: String?
        public var hint: String?

        public init(provider: String, ok: Bool, seconds: Double = 0, message: String? = nil, hint: String? = nil) {
            self.provider = provider
            self.ok = ok
            self.seconds = seconds
            self.message = message
            self.hint = hint
        }
    }

    public var speaking: Half
    public var listening: Half
    public var heard: String?
    public var audio: Data?

    public init(speaking: Half, listening: Half, heard: String? = nil, audio: Data? = nil) {
        self.speaking = speaking
        self.listening = listening
        self.heard = heard
        self.audio = audio
    }
}

public extension APIClient {
    func voices(of provider: String) async throws -> [VoiceOption] {
        try await request(.get, "/api/voice/voices", query: [URLQueryItem(name: "provider", value: provider)])
    }

    func addCustomVoice(_ pasted: String) async throws -> VoiceOption {
        struct Body: Encodable { var voice: String }
        return try await request(.post, "/api/voice/custom-voices", body: Body(voice: pasted))
    }

    func removeCustomVoice(_ id: String) async throws {
        try await send(.delete, "/api/voice/custom-voices/\(Self.esc(id))")
    }

    func voiceServerModels() async throws -> VoiceServerModels { try await request(.get, "/api/voice/server") }

    func testVoice() async throws -> VoiceTrial {
        try await request(.post, "/api/voice/test", body: Empty(), timeout: 150)
    }
}
