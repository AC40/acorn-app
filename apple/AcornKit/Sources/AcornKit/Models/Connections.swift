import Foundation

public enum ConnectionTransport: String, OpenEnum {
    case http, stdio
    public static var unknownValue: Self { .http }
}

public enum ConnectionStatus: String, OpenEnum {
    case ok
    case needsAuth = "needs_auth"
    case error, unknown
    public static var unknownValue: Self { .unknown }
}

public enum ConnectionAuth: String, OpenEnum {
    case none, oauth, header, env
    public static var unknownValue: Self { .none }
}

/// A header or env entry: a literal value or a reference to a secret.
public struct NameValue: Codable, Hashable, Sendable {
    public var name: String
    public var value: String?
    public var secretRef: String?
    public init(name: String, value: String? = nil, secretRef: String? = nil) {
        self.name = name
        self.value = value
        self.secretRef = secretRef
    }

    /// The server writes an entry over the one that stood in its place and
    /// keeps what is left out, so the part that is not used is null.
    public func encode(to encoder: any Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(name, forKey: .name)
        try c.encode(value, forKey: .value)
        try c.encode(secretRef, forKey: .secretRef)
    }
}

public struct ConnectionTool: Codable, Hashable, Sendable {
    public var name: String
    @Lenient public var description: String
    public var readOnly: Bool?
    public var destructive: Bool?
}

public struct ConnectionInput: Codable, Hashable, Sendable {
    public var name: String
    public var transport: ConnectionTransport
    public var url: String?
    public var headers: [NameValue]?
    public var command: String?
    public var args: [String]?
    public var env: [NameValue]?
    public var botIds: [String]?

    public init(name: String, transport: ConnectionTransport, url: String? = nil, headers: [NameValue]? = nil, command: String? = nil, args: [String]? = nil,
                env: [NameValue]? = nil, botIds: [String]? = nil) {
        self.name = name
        self.transport = transport
        self.url = url
        self.headers = headers
        self.command = command
        self.args = args
        self.env = env
        self.botIds = botIds
    }

    /// Where it is: its web address, or its command line.
    public var address: String {
        transport == .http ? url ?? "" : ([command ?? ""] + (args ?? [])).joined(separator: " ")
    }

    /// A server keeps what is left out. "All bots" is null, so it is said.
    public func encode(to encoder: any Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(name, forKey: .name)
        try c.encode(transport, forKey: .transport)
        try c.encodeIfPresent(url, forKey: .url)
        try c.encodeIfPresent(headers, forKey: .headers)
        try c.encodeIfPresent(command, forKey: .command)
        try c.encodeIfPresent(args, forKey: .args)
        try c.encodeIfPresent(env, forKey: .env)
        try c.encode(botIds, forKey: .botIds)
    }
}

public struct Connection: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    public var transport: ConnectionTransport
    public var url: String?
    public var headers: [NameValue]?
    public var command: String?
    public var args: [String]?
    public var env: [NameValue]?
    public var botIds: [String]?
    @Lenient public var status: ConnectionStatus
    @Lenient public var auth: ConnectionAuth
    @Lenient public var tools: [ConnectionTool]
    public var lastError: String?
    public var updatedAt: Date?

    public var input: ConnectionInput {
        ConnectionInput(name: name, transport: transport, url: url, headers: headers, command: command, args: args, env: env, botIds: botIds)
    }
}

/// Something a template needs from the user.
public struct TemplateNeed: Codable, Hashable, Sendable {
    /// "signin", "secret" or "input".
    @Lenient public var kind: String
    public var id: String?
    @Lenient public var label: String
    @Lenient public var description: String
    public var url: String?
}

/// `GET /api/connection-catalog` entry: a well-known MCP server.
/// `input` prefills the connection; `secrets` names the vault secrets it needs
/// (referenced from `input` with `secretRef`). Values can hold `{{input:ID}}`
/// for a need of kind "input".
public struct ConnectionTemplate: Decodable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    @Lenient public var description: String
    public var icon: String?
    public var input: ConnectionInput
    @Lenient public var auth: ConnectionAuth
    @Lenient public var secrets: [String]
    @Lenient public var needs: [TemplateNeed]
    public var docsUrl: String?

    public var transport: ConnectionTransport { input.transport }

    /// Plain-text values the user types, e.g. a folder.
    public var inputNeeds: [TemplateNeed] { needs.filter { $0.kind == "input" } }

    /// `input` with `{{input:ID}}` placeholders replaced by the user's values.
    public func filledInput(_ values: [String: String]) -> ConnectionInput {
        var i = input
        func fill(_ s: String) -> String {
            values.reduce(s) { $0.replacingOccurrences(of: "{{input:\($1.key)}}", with: $1.value) }
        }
        i.args = i.args?.map(fill)
        i.url = i.url.map(fill)
        i.env = i.env?.map { NameValue(name: $0.name, value: $0.value.map(fill), secretRef: $0.secretRef) }
        return i
    }

    /// Whether an existing connection was made from this template.
    public func matches(_ c: Connection) -> Bool {
        if let u = input.url, let cu = c.url { return u == cu }
        if let cmd = input.command, c.command == cmd {
            let a = input.args ?? [], ca = c.args ?? []
            return a.count == ca.count && zip(a, ca).allSatisfy { $0.contains("{{input:") || $0 == $1 }
        }
        return c.name.caseInsensitiveCompare(input.name) == .orderedSame
    }
}

/// `POST /api/connections/{id}/oauth/start` response.
public struct OAuthStart: Codable, Hashable, Sendable {
    public var url: String
}
