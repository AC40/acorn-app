import Foundation

public struct SlackInfo: Codable, Hashable, Sendable {
    @Lenient public var team: String
    @Lenient public var botName: String
    public var user: LinkedChat?
    public var openUrl: String?
    public var linkCode: String?
    public var linkExpiresAt: Date?
    @Lenient public var mirrorAll: Bool
    @Lenient public var sendApprovals: Bool
    @Lenient public var sendNotifications: Bool
    @Lenient public var notifyAllBots: Bool
}

public struct SlackInput: Encodable, Sendable {
    public var botToken: String?
    public var appToken: String?
    public var botTokenSecret: String?
    public var appTokenSecret: String?
    public var mirrorAll: Bool?
    public var sendApprovals: Bool?
    public var sendNotifications: Bool?
    public var notifyAllBots: Bool?

    public init(botToken: String? = nil, appToken: String? = nil, botTokenSecret: String? = nil, appTokenSecret: String? = nil,
                mirrorAll: Bool? = nil, sendApprovals: Bool? = nil, sendNotifications: Bool? = nil, notifyAllBots: Bool? = nil) {
        self.botToken = botToken
        self.appToken = appToken
        self.botTokenSecret = botTokenSecret
        self.appTokenSecret = appTokenSecret
        self.mirrorAll = mirrorAll
        self.sendApprovals = sendApprovals
        self.sendNotifications = sendNotifications
        self.notifyAllBots = notifyAllBots
    }
}

public struct SlackManifest: Decodable, Hashable, Sendable {
    public var manifest: String
    public var createUrl: String

    public init(manifest: String, createUrl: String) {
        self.manifest = manifest
        self.createUrl = createUrl
    }
}

extension APIClient {
    public func slackManifest(botId: String) async throws -> SlackManifest {
        do {
            return try await request(.get, "/api/channels/slack-manifest", query: [URLQueryItem(name: "botId", value: botId)])
        } catch let e as AcornError where e.status == 404 {
            throw await versionMismatch()
        }
    }
}

extension Channel {
    public var isChat: Bool { kind == .telegram || kind == .slack }
    public var hasChat: Bool { telegram?.chats.isEmpty == false || slack?.user != nil }
}
