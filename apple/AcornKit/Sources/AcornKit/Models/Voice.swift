import Foundation

/// `GET /api/voice`: whether voice mode works and the user's voice choices.
public struct VoiceInfo: Codable, Hashable, Sendable {
    public var status: VoiceStatus
    public var settings: VoiceSettings
    @Lenient public var models: [VoiceModel]
    /// Fast models that can do the talking.
    @Lenient public var talkers: [VoiceTalker]
    /// A bot that listens quietly can tell whom a line is for, so one call by
    /// name starts a conversation. If not (no OpenRouter key), each line needs
    /// its name. Missing on older servers.
    public var followsTalk: Bool?
    /// Who can hear and speak. Empty on older servers: only ElevenLabs.
    @Lenient public var providers: [VoiceProvider]
    /// Whether the user has taught their voice. Missing on older servers.
    public var voicePrint: VoicePrint?
    public init(status: VoiceStatus, settings: VoiceSettings, models: [VoiceModel] = [], talkers: [VoiceTalker] = [], followsTalk: Bool? = nil,
                providers: [VoiceProvider] = [], voicePrint: VoicePrint? = nil) {
        self.status = status
        self.settings = settings
        self.models = models
        self.talkers = talkers
        self.followsTalk = followsTalk
        self.providers = providers
        self.voicePrint = voicePrint
    }
}

public struct VoiceStatus: Codable, Hashable, Sendable {
    public enum State: String, OpenEnum {
        case ready
        case needsKey = "needs_key"
        case settingUp = "setting_up"
        case error, unavailable
        public static var unknownValue: Self { .unavailable }
    }
    public var state: State
    public var message: String?
    public var hint: String?
    public var detail: String?
    public init(state: State, message: String? = nil, hint: String? = nil, detail: String? = nil) {
        self.state = state
        self.message = message
        self.hint = hint
        self.detail = detail
    }
}

public struct VoiceSettings: Codable, Hashable, Sendable {
    public var voiceId: String
    public var voiceName: String?
    public var model: String
    /// Language code ("" = detect).
    public var language: String?
    /// Spoken as well ("" = none). Missing on older servers.
    public var secondLanguage: String?
    public var speed: Double
    public var interruptions: Bool
    /// Who talks: a `VoiceTalker` id, "" (the best one with a key) or
    /// `VoiceTalker.off` (the bot's own brain; slower).
    public var talker: String?
    /// When the bot answers: `answerAll` or `answerName`. Missing on older servers.
    public var answer: String?
    /// What the bot answers to besides its name.
    public var callWords: [String]?
    /// `VoiceProvider` ids. Missing on older servers.
    public var listenWith: String?
    public var speakWith: String?
    public var openaiVoice: String?
    /// The user's own server; "" = the first one it has.
    public var serverVoice: String?
    public var serverSpeakModel: String?
    public var serverListenModel: String?

    public static let answerAll = "all"
    public static let answerName = "name"
}

/// `PATCH /api/voice/settings` body: only the fields set change.
public struct VoiceSettingsPatch: Encodable, Sendable {
    public var voiceId: String?
    public var voiceName: String?
    public var model: String?
    public var language: String?
    public var secondLanguage: String?
    public var speed: Double?
    public var interruptions: Bool?
    public var talker: String?
    public var answer: String?
    public var callWords: [String]?
    public var listenWith: String?
    public var speakWith: String?
    public var openaiVoice: String?
    public var serverVoice: String?
    public var serverSpeakModel: String?
    public var serverListenModel: String?
    public init(voiceId: String? = nil, voiceName: String? = nil, model: String? = nil, language: String? = nil,
                secondLanguage: String? = nil, speed: Double? = nil, interruptions: Bool? = nil, talker: String? = nil,
                answer: String? = nil, callWords: [String]? = nil, listenWith: String? = nil, speakWith: String? = nil,
                serverVoice: String? = nil, serverSpeakModel: String? = nil, serverListenModel: String? = nil) {
        self.voiceId = voiceId
        self.voiceName = voiceName
        self.model = model
        self.language = language
        self.secondLanguage = secondLanguage
        self.speed = speed
        self.interruptions = interruptions
        self.talker = talker
        self.answer = answer
        self.callWords = callWords
        self.listenWith = listenWith
        self.speakWith = speakWith
        self.serverVoice = serverVoice
        self.serverSpeakModel = serverSpeakModel
        self.serverListenModel = serverListenModel
    }
}

/// A fast model that talks in a call and hands real work to the bot's brain.
public struct VoiceTalker: Codable, Hashable, Identifiable, Sendable {
    /// The setting that lets the bot's own brain answer each turn.
    public static let off = "off"
    public var id: String
    public var name: String
    public var description: String?
    /// There is a key for its provider.
    public var available: Bool
}

public struct VoiceModel: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    public var description: String?
}

/// A voice of the provider that speaks (`GET /api/voice/voices`).
public struct VoiceOption: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    public var category: String?
    public var description: String?
    public var previewUrl: String?
    @Lenient public var labels: [String: String]
}

/// `POST /api/threads/{id}/voice`: how to join the voice session's LiveKit room.
public struct VoiceJoin: Codable, Hashable, Sendable {
    public var url: String
    public var token: String
    public var room: String
}
