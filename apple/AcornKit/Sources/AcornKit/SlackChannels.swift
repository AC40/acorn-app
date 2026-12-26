import Foundation

// A Slack channel: a Slack app of the user's workspace, reached through Socket
// Mode. See "Channels" in docs/PROTOCOL.md.

public struct SlackInfo: Codable, Hashable, Sendable {
    /// The workspace.
    @Lenient public var team: String
    @Lenient public var botName: String
    @Lenient public var botTokenSecret: String
    @Lenient public var appTokenSecret: String
    /// The one Slack user the bot listens to.
    public var user: LinkedChat?
    /// Opens the chat with the app in Slack. Known after the first connection.
    public var openUrl: String?
    public var linkCode: String?
    public var linkExpiresAt: Date?
    @Lenient public var mirrorAll: Bool
    @Lenient public var sendApprovals: Bool
    @Lenient public var sendNotifications: Bool
    @Lenient public var notifyAllBots: Bool
}

public struct SlackInput: Encodable, Sendable {
    /// Pasted tokens. They go into the vault and are never shown again.
    public var botToken: String?
    public var appToken: String?
    /// Or the names of vault secrets that hold them.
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

/// What makes the Slack app for a bot: the text to paste into Slack, and a
/// link that opens Slack with it filled in.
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
            // Server 0.3.0 takes the last part for the id of a channel.
            throw AcornError.olderServer
        }
    }
}

extension Channel {
    /// The user writes to the bot in a messenger (not by mail).
    public var isChat: Bool { kind == .telegram || kind == .slack }
    /// Somebody can write to the bot through it, and gets its answers.
    public var hasChat: Bool { telegram?.chats.isEmpty == false || slack?.user != nil }
}
