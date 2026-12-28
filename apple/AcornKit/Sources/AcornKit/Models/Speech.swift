import Foundation

public struct BotVoice: Codable, Hashable, Sendable {
    public var id: String?
    public var name: String?
    public var provider: String?
    public var system: String?
    public var systemName: String?

    public init(id: String? = nil, name: String? = nil, provider: String? = nil, system: String? = nil, systemName: String? = nil) {
        self.id = id
        self.name = name
        self.provider = provider
        self.system = system
        self.systemName = systemName
    }

    public var orNil: BotVoice? { (id ?? "").isEmpty && (system ?? "").isEmpty ? nil : self }
}

public struct VoiceTerm: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var term: String
    @Lenient public var say: String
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

    public static func list(_ text: String) -> [String] {
        text.split(whereSeparator: { $0 == "," || $0 == ";" || $0.isNewline }).map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
    }
}
