import Foundation

public struct VoiceInfo: Codable, Hashable, Sendable {
    public var status: VoiceStatus
    public var settings: VoiceSettings
    @Lenient public var models: [VoiceModel]
    @Lenient public var talkers: [VoiceTalker]
    public var followsTalk: Bool?
    @Lenient public var providers: [VoiceProvider]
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
    public var language: String?
    public var secondLanguage: String?
    public var speed: Double
    public var interruptions: Bool
    public var talker: String?
    public var answer: String?
    public var callWords: [String]?
    public var listenWith: String?
    public var speakWith: String?
    public var openaiVoice: String?
    public var serverVoice: String?
    public var serverSpeakModel: String?
    public var serverListenModel: String?

    public static let answerAll = "all"
    public static let answerName = "name"
}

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

public struct VoiceTalker: Codable, Hashable, Identifiable, Sendable {
    public static let off = "off"
    public var id: String
    public var name: String
    public var description: String?
    public var available: Bool
}

public struct VoiceModel: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    public var description: String?
}

public struct VoiceOption: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    public var category: String?
    public var description: String?
    public var previewUrl: String?
    @Lenient public var labels: [String: String]

    public static let libraryCategory = "library"
    public var isCustom: Bool { category == Self.libraryCategory }
}

public struct VoiceJoin: Codable, Hashable, Sendable {
    public var url: String
    public var token: String
    public var room: String
}
