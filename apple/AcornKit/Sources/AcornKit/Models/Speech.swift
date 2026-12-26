import Foundation

/// A bot's own voice. Each part can be missing: then the one from Settings
/// speaks.
public struct BotVoice: Codable, Hashable, Sendable {
    /// For calls and for reading aloud.
    public var id: String?
    public var name: String?
    /// Whose voice `id` is: a `VoiceProvider` id (nil = ElevenLabs).
    public var provider: String?
    /// A voice of the device, for when nobody else can speak.
    public var system: String?
    public var systemName: String?

    public init(id: String? = nil, name: String? = nil, provider: String? = nil, system: String? = nil, systemName: String? = nil) {
        self.id = id
        self.name = name
        self.provider = provider
        self.system = system
        self.systemName = systemName
    }

    /// nil when nothing is chosen, as the server stores it.
    public var orNil: BotVoice? { (id ?? "").isEmpty && (system ?? "").isEmpty ? nil : self }
}

/// A name or term that speech should know (`/api/voice/terms`).
public struct VoiceTerm: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    /// How it is written.
    public var term: String
    /// How it is said, spelled as it sounds ("" = as written).
    @Lenient public var say: String
    /// What speech recognition writes instead.
    @Lenient public var heard: [String]

    public init(id: String, term: String, say: String = "", heard: [String] = []) {
        self.id = id
        self.term = term
        self.say = say
        self.heard = heard
    }
}

public struct VoiceTermInput: Codable, Hashable, Sendable {
    public var term: String
    public var say: String
    public var heard: [String]

    public init(term: String, say: String = "", heard: [String] = []) {
        self.term = term.trimmingCharacters(in: .whitespacesAndNewlines)
        self.say = say.trimmingCharacters(in: .whitespacesAndNewlines)
        self.heard = heard
    }

    /// "kase, case jansen" as a list.
    public static func list(_ text: String) -> [String] {
        text.split(whereSeparator: { $0 == "," || $0 == ";" || $0.isNewline }).map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
    }
}
