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
    public var installedVersion: String?
    @Lenient public var updateAvailable: Bool
    @Lenient public var updating: Bool
    public var updateError: String?
}

public struct AgentSettings: Codable, Hashable, Sendable {
    @Lenient public var autoUpdate: Bool
    public init(autoUpdate: Bool = false) { self.autoUpdate = autoUpdate }
}

public struct FavoriteModel: Codable, Hashable, Sendable {
    public var kind: BrainKind
    public var agentId: String?
    public var provider: String?
    public var model: String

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
    case anthropicCompatible = "anthropic_compatible"
    case elevenlabs
    case voiceServer = "voice_server"
    public static var unknownValue: Self { .openaiCompatible }
    public static let ownEndpointFormats: [Self] = [.openaiCompatible, .anthropicCompatible]
    public var isOwnEndpoint: Bool { Self.ownEndpointFormats.contains(self) }
}

public struct ProviderInfo: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    public var kind: ProviderKind
    public var purpose: String?
    @Lenient public var configured: Bool
    public var baseUrl: String?
    public var keyHint: String?
    @Lenient public var models: [ModelInfo]
    public var lastError: String?
    @Lenient public var typedModels: [String]
    @Lenient public var noModelList: Bool
}

public extension ProviderInfo {
    var isVoice: Bool { purpose == "voice" || kind == .elevenlabs || kind == .voiceServer }
}

public struct ProviderInput: Codable, Hashable, Sendable {
    public var apiKey: String?
    public var baseUrl: String?
    public var name: String?
    public var enabled: Bool?
    public var kind: ProviderKind?
    public var models: [String]?
    public init(apiKey: String? = nil, baseUrl: String? = nil, name: String? = nil, enabled: Bool? = nil,
                kind: ProviderKind? = nil, models: [String]? = nil) {
        self.apiKey = apiKey
        self.baseUrl = baseUrl
        self.name = name
        self.enabled = enabled
        self.kind = kind
        self.models = models
    }
}

public struct BrainCatalog: Codable, Hashable, Sendable {
    @Lenient public var agents: [AgentInfo]
    @Lenient public var providers: [ProviderInfo]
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
