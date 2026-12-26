import Foundation

public struct ModelOption: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    @Lenient public var values: [String]
    public var `default`: String?

    public init(id: String, name: String, values: [String] = [], default: String? = nil) {
        self.id = id
        self.name = name
        self.values = values
        self.default = `default`
    }
}

public struct ModelInfo: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    public var description: String?
    public var contextWindow: Int?
    @Lenient public var options: [ModelOption]
}

public struct AuthMethod: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    public var description: String?
}

public enum AgentAuth: String, OpenEnum {
    case ok, required, unknown
    public static var unknownValue: Self { .unknown }
}

public struct AgentInfo: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    @Lenient public var description: String
    public var icon: String?
    @Lenient public var version: String
    @Lenient public var installed: Bool
    @Lenient public var installing: Bool
    @Lenient public var auth: AgentAuth
    @Lenient public var authMethods: [AuthMethod]
    @Lenient public var ready: Bool
    @Lenient public var featured: Bool
    @Lenient public var models: [ModelInfo]
    public var lastError: String?
    /// What bots run on; `version` is the newest one. Nil on an older server.
    public var installedVersion: String?
    @Lenient public var updateAvailable: Bool
    @Lenient public var updating: Bool
    /// Why the last update did not work. The agent goes on with the version it has.
    public var updateError: String?
}

/// `GET/PUT /api/agent-settings`.
public struct AgentSettings: Codable, Hashable, Sendable {
    /// Installs a new version a day after it came out.
    @Lenient public var autoUpdate: Bool
    public init(autoUpdate: Bool = false) { self.autoUpdate = autoUpdate }
}

/// A model the user marked, of an agent or a provider.
public struct FavoriteModel: Codable, Hashable, Sendable {
    public var kind: BrainKind
    public var agentId: String?
    public var provider: String?
    public var model: String

    /// Nil for a brain without a model.
    public init?(_ brain: Brain) {
        guard let model = brain.model, brain.kind != .unknown else { return nil }
        kind = brain.kind
        agentId = brain.kind == .acp ? brain.agentId : nil
        provider = brain.kind == .api ? brain.provider : nil
        self.model = model
    }
}

public enum ProviderKind: String, OpenEnum {
    case anthropic, openai, openrouter, google
    case openaiCompatible = "openai_compatible"
    /// Voice provider (speech in and out for voice mode), not a brain.
    case elevenlabs
    /// The user's own speech server, for voice only.
    case voiceServer = "voice_server"
    public static var unknownValue: Self { .openaiCompatible }
}

public struct ProviderInfo: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    public var kind: ProviderKind
    /// "brain" or "voice". Old servers send nothing: brain.
    public var purpose: String?
    @Lenient public var configured: Bool
    public var baseUrl: String?
    public var keyHint: String?
    @Lenient public var models: [ModelInfo]
    public var lastError: String?
}

public extension ProviderInfo {
    /// A voice provider (ElevenLabs, the user's speech server) is not a brain: never offer it in the picker.
    var isVoice: Bool { purpose == "voice" || kind == .elevenlabs || kind == .voiceServer }
}

/// `PUT /api/providers/{id}` body.
public struct ProviderInput: Codable, Hashable, Sendable {
    public var apiKey: String?
    public var baseUrl: String?
    public var name: String?
    public var enabled: Bool?
    public init(apiKey: String? = nil, baseUrl: String? = nil, name: String? = nil, enabled: Bool? = nil) {
        self.apiKey = apiKey
        self.baseUrl = baseUrl
        self.name = name
        self.enabled = enabled
    }
}

/// `GET /api/brains`: ready agents and providers for the picker.
public struct BrainCatalog: Codable, Hashable, Sendable {
    @Lenient public var agents: [AgentInfo]
    @Lenient public var providers: [ProviderInfo]
    /// Nil on a server older than favorites.
    public var favorites: [FavoriteModel]?
    public init(agents: [AgentInfo] = [], providers: [ProviderInfo] = [], favorites: [FavoriteModel]? = nil) {
        self.agents = agents
        self.providers = providers
        self.favorites = favorites
    }
}

struct FavoritesAnswer: Codable, Sendable { var favorites: [FavoriteModel] }

public enum LoginState: String, OpenEnum {
    case starting
    case waitingUser = "waiting_user"
    case verifying, succeeded, failed, cancelled
    public static var unknownValue: Self { .starting }

    public var isFinished: Bool { self == .succeeded || self == .failed || self == .cancelled }
}

/// A sign-in running on the server in a terminal.
public struct LoginFlow: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var agentId: String
    public var state: LoginState
    public var url: String?
    public var userCode: String?
    @Lenient public var needsInput: Bool
    public var inputPrompt: String?
    @Lenient public var output: String
    public var message: String?
    public var startedAt: Date?
}
