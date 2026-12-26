import Foundation

/// Who can hear and speak in voice mode (`GET /api/voice`, `providers`).
public struct VoiceProvider: Codable, Hashable, Identifiable, Sendable {
    public static let elevenLabs = "elevenlabs"
    public static let openAI = "openai"
    /// A server of the user with OpenAI's audio API.
    public static let ownServer = "voice-server"

    public var id: String
    public var name: String
    /// It has its key or its address.
    @Lenient public var ready: Bool
    /// It speaks word for word. One that may not cannot read out a request
    /// that a spoken yes decides.
    @Lenient public var exact: Bool

    public init(id: String, name: String, ready: Bool = false, exact: Bool = false) {
        self.id = id
        self.name = name
        self.ready = ready
        self.exact = exact
    }

    /// The name inside a sentence.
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

    /// The chosen voice of the provider that speaks ("" = the first it has).
    var voiceNow: String {
        switch speaks {
        case VoiceProvider.openAI: openaiVoice ?? ""
        case VoiceProvider.ownServer: serverVoice ?? ""
        default: voiceId
        }
    }

    /// Its name for people.
    var voiceNameNow: String? {
        switch speaks {
        case VoiceProvider.openAI: openaiVoice?.capitalized
        case VoiceProvider.ownServer: (serverVoice ?? "").isEmpty ? nil : serverVoice
        default: voiceName
        }
    }
}

public extension VoiceSettingsPatch {
    /// Chooses a voice of the provider that speaks.
    init(voice: VoiceOption, of provider: String) {
        self.init()
        switch provider {
        case VoiceProvider.openAI: openaiVoice = voice.id
        case VoiceProvider.ownServer: serverVoice = voice.id
        default: (voiceId, voiceName) = (voice.id, voice.name)
        }
    }

    /// The status of voice mode depends on these.
    var changesProvider: Bool { listenWith != nil || speakWith != nil }
}

public extension VoiceInfo {
    /// The provider that speaks has what it needs: enough to read aloud, also
    /// while calls lack something else.
    var canSpeak: Bool { providers.first { $0.id == settings.speaks }?.ready ?? (status.state != .needsKey) }

    /// A chosen provider that still needs its key or address.
    var missingProvider: String? {
        [settings.hears, settings.speaks].first { id in providers.contains { $0.id == id && !$0.ready } }
    }
}

public extension BotVoice {
    /// Whose voice `id` is.
    var owner: String { (provider ?? "").isEmpty ? VoiceProvider.elevenLabs : provider ?? "" }

    /// The bot's voice while `provider` speaks: one of another is left aside.
    func id(for provider: String) -> String? { owner == provider && !(id ?? "").isEmpty ? id : nil }
}

extension ProviderKind: Identifiable {
    public var id: String { rawValue }
}

/// `GET /api/voice/server`: the models of the user's speech server.
public struct VoiceServerModels: Codable, Hashable, Sendable {
    @Lenient public var listening: [String]
    @Lenient public var speaking: [String]

    public init(listening: [String] = [], speaking: [String] = []) {
        self.listening = listening
        self.speaking = speaking
    }
}

/// `POST /api/voice/test`: the providers said a sentence and wrote it down.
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
    /// The voices of a provider.
    func voices(of provider: String) async throws -> [VoiceOption] {
        try await request(.get, "/api/voice/voices", query: [URLQueryItem(name: "provider", value: provider)])
    }

    func voiceServerModels() async throws -> VoiceServerModels { try await request(.get, "/api/voice/server") }

    /// Says a sentence and writes it down with the chosen providers. This
    /// can cost a fraction of a cent.
    func testVoice() async throws -> VoiceTrial {
        var req = try makeRequest(.post, "/api/voice/test", body: Data("{}".utf8))
        req.timeoutInterval = 150 // a model at home may load first
        let out = try await raw(req)
        do { return try AcornJSON.decoder.decode(VoiceTrial.self, from: out) } catch { throw AcornError.from(error) }
    }
}
