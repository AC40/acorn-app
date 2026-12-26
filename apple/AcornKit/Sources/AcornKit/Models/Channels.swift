import Foundation

// Channels bring messages from outside (Telegram, Slack, email) into one bot's
// thread. See "Channels" in docs/PROTOCOL.md.

public enum ChannelKind: String, OpenEnum {
    case telegram, email, slack, unknown
    public static var unknownValue: Self { .unknown }
}

public enum ChannelState: String, OpenEnum {
    case connected, connecting
    case needsLink = "needs_link"
    case needsSignIn = "needs_signin"
    case error, off, unknown
    public static var unknownValue: Self { .unknown }
}

public struct ChannelStatus: Codable, Hashable, Sendable {
    public var state: ChannelState
    public var message: String?
    public var lastMessageAt: Date?
    public var checkedAt: Date?

    public init(state: ChannelState, message: String? = nil, lastMessageAt: Date? = nil, checkedAt: Date? = nil) {
        self.state = state
        self.message = message
        self.lastMessageAt = lastMessageAt
        self.checkedAt = checkedAt
    }
}

public struct LinkedChat: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    @Lenient public var name: String
    public var linkedAt: Date?
}

public struct TelegramInfo: Codable, Hashable, Sendable {
    @Lenient public var botUsername: String
    @Lenient public var botName: String
    @Lenient public var tokenSecret: String
    @Lenient public var chats: [LinkedChat]
    public var linkUrl: String?
    public var linkCode: String?
    public var linkExpiresAt: Date?
    @Lenient public var mirrorAll: Bool
    @Lenient public var sendApprovals: Bool
    @Lenient public var sendNotifications: Bool
    @Lenient public var notifyAllBots: Bool
}

public struct EmailInfo: Codable, Hashable, Sendable {
    @Lenient public var provider: String
    /// The mail account of the user behind it (`provider` "account").
    public var mailAccountId: String?
    @Lenient public var dataCenter: String
    @Lenient public var accountAddress: String
    @Lenient public var botAddresses: [String]
    @Lenient public var matchAll: Bool
    @Lenient public var watchFolder: String
    @Lenient public var folder: String
    @Lenient public var move: Bool
    @Lenient public var pollSeconds: Int
    @Lenient public var allowedSenders: [String]
    @Lenient public var clientId: String
    @Lenient public var clientSecretSecret: String
    public var fromAddress: String?
    public var fromNote: String?
    public var movedAtStart: Int?
    @Lenient public var delivered: Int
    @Lenient public var skipped: Int
    public var lastSkippedFrom: String?

    /// On a mail account from Settings › Connections, not on the API of Zoho.
    public var onAccount: Bool { provider == EmailInput.account }
}

public struct Channel: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var kind: ChannelKind
    @Lenient public var name: String
    @Lenient public var botId: String
    @Lenient public var enabled: Bool
    public var status: ChannelStatus
    public var telegram: TelegramInfo?
    public var email: EmailInfo?
    public var slack: SlackInfo?
    public var createdAt: Date
    public var updatedAt: Date
}

/// Body of `POST /api/channels` and `PATCH /api/channels/{id}`. Fields left
/// nil are not sent and stay as they are.
public struct ChannelInput: Encodable, Sendable {
    public var kind: ChannelKind?
    public var botId: String?
    public var name: String?
    public var enabled: Bool?
    public var telegram: TelegramInput?
    public var email: EmailInput?
    public var slack: SlackInput?

    public init(kind: ChannelKind? = nil, botId: String? = nil, name: String? = nil, enabled: Bool? = nil,
                telegram: TelegramInput? = nil, email: EmailInput? = nil, slack: SlackInput? = nil) {
        self.kind = kind
        self.botId = botId
        self.name = name
        self.enabled = enabled
        self.telegram = telegram
        self.email = email
        self.slack = slack
    }
}

public struct TelegramInput: Encodable, Sendable {
    /// A pasted @BotFather token. It goes into the vault and is never shown again.
    public var token: String?
    /// Or the name of a vault secret that holds the token.
    public var tokenSecret: String?
    public var mirrorAll: Bool?
    public var sendApprovals: Bool?
    public var sendNotifications: Bool?
    public var notifyAllBots: Bool?

    public init(token: String? = nil, tokenSecret: String? = nil, mirrorAll: Bool? = nil, sendApprovals: Bool? = nil,
                sendNotifications: Bool? = nil, notifyAllBots: Bool? = nil) {
        self.token = token
        self.tokenSecret = tokenSecret
        self.mirrorAll = mirrorAll
        self.sendApprovals = sendApprovals
        self.sendNotifications = sendNotifications
        self.notifyAllBots = notifyAllBots
    }
}

public struct EmailInput: Encodable, Sendable {
    /// The provider of a channel on a mail account of the user.
    public static let account = "account"

    public var provider: String?
    public var mailAccountId: String?
    public var dataCenter: String?
    public var accountAddress: String?
    public var botAddresses: [String]?
    public var matchAll: Bool?
    public var watchFolder: String?
    public var folder: String?
    public var move: Bool?
    public var pollSeconds: Int?
    public var allowedSenders: [String]?
    public var clientId: String?
    public var clientSecret: String?
    public var clientSecretSecret: String?
    public var grantCode: String?

    public init(provider: String? = nil, dataCenter: String? = nil, accountAddress: String? = nil, botAddresses: [String]? = nil,
                matchAll: Bool? = nil, watchFolder: String? = nil, folder: String? = nil, move: Bool? = nil, pollSeconds: Int? = nil,
                allowedSenders: [String]? = nil, clientId: String? = nil, clientSecret: String? = nil, clientSecretSecret: String? = nil,
                grantCode: String? = nil) {
        self.provider = provider
        self.dataCenter = dataCenter
        self.accountAddress = accountAddress
        self.botAddresses = botAddresses
        self.matchAll = matchAll
        self.watchFolder = watchFolder
        self.folder = folder
        self.move = move
        self.pollSeconds = pollSeconds
        self.allowedSenders = allowedSenders
        self.clientId = clientId
        self.clientSecret = clientSecret
        self.clientSecretSecret = clientSecretSecret
        self.grantCode = grantCode
    }
}

/// Zoho Mail data centers: where the account lives decides the API hosts.
public enum ZohoDataCenter: String, CaseIterable, Identifiable, Sendable {
    case eu, com, `in`, comAu = "com.au", jp, ca, uk, sa
    public var id: String { rawValue }
    public var title: String {
        switch self {
        case .eu: return String(localized: "Europe (zoho.eu)")
        case .com: return String(localized: "United States (zoho.com)")
        case .in: return String(localized: "India (zoho.in)")
        case .comAu: return String(localized: "Australia (zoho.com.au)")
        case .jp: return String(localized: "Japan (zoho.jp)")
        case .ca: return String(localized: "Canada (zohocloud.ca)")
        case .uk: return String(localized: "United Kingdom (zoho.uk)")
        case .sa: return String(localized: "Saudi Arabia (zoho.sa)")
        }
    }
    /// The API Console, where the user makes a Self Client.
    public var consoleURL: URL {
        URL(string: self == .ca ? "https://api-console.zohocloud.ca" : "https://api-console.zoho.\(rawValue)")!
    }
    public static let scopes = "ZohoMail.accounts.READ,ZohoMail.folders.ALL,ZohoMail.messages.ALL"
}

/// Answer of `POST /api/channels/{id}/test` ("Send test" / "Check now").
public struct ChannelTestResult: Decodable, Sendable {
    public var ok: Bool
    @Lenient public var message: String
    public var channel: Channel
}

/// Where a user message came from when it did not come from an app.
public struct MessageSource: Codable, Hashable, Sendable {
    public var kind: ChannelKind
    public var ref: String?
    public var from: String?
    public var fromAddress: String?
    public var to: String?
    public var cc: String?
    public var subject: String?
    public var date: Date?
    @Lenient public var fromUser: Bool

    public init(kind: ChannelKind, from: String? = nil, fromAddress: String? = nil, to: String? = nil,
                cc: String? = nil, subject: String? = nil, date: Date? = nil, fromUser: Bool = false) {
        self.kind = kind
        self.from = from
        self.fromAddress = fromAddress
        self.to = to
        self.cc = cc
        self.subject = subject
        self.date = date
        self.fromUser = fromUser
    }
}
