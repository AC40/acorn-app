import Foundation

/// `acorn://` links.
///
/// - `acorn://pair?url=<server url>&code=<code>` pairs this device. The code has
///   6 digits, or 20 and more letters and digits when it comes from a link that
///   works for days. The server's own page for it, `https://<server>/connect#<code>`,
///   is taken too.
/// - `acorn://bot/<id or handle>` opens a bot's thread; `?item=<item id>`
///   scrolls to that item (local notifications use it).
/// - `acorn://group/<id>` opens a group's thread; `?item=` as for a bot.
/// - `acorn://approval/<id>` opens the approval: in its bot's thread when the
///   app knows it, else in the inbox.
/// - `acorn://inbox` opens the inbox.
/// - `acorn://oauth-done?connection=<id>` returns from a connection sign-in.
/// - `acorn://page/<id>` opens a page.
/// - `acorn://task/<id>` opens a background task.
/// - `acorn://meeting/<id>` opens a meeting; `?at=<ms>` at a moment of its
///   sound. `acorn://meetings` opens the list.
/// - `acorn://routine/<id>` opens a routine; `acorn://routines` the list.
public enum DeepLink: Hashable, Sendable {
    case pair(server: URL, code: String?)
    case bot(String, item: String? = nil)
    case group(String, item: String? = nil)
    case approval(String)
    case inbox
    case oauthDone(connectionId: String?)
    case page(String)
    case task(String)
    case meeting(String, atMs: Int? = nil)
    case meetings
    case routine(String)
    case routines

    public init?(url: URL) {
        guard url.scheme?.lowercased() == "acorn" else {
            guard let (server, code) = Self.connectPage(url) else { return nil }
            self = .pair(server: server, code: code)
            return
        }
        let comps = URLComponents(url: url, resolvingAgainstBaseURL: false)
        let query = Dictionary((comps?.queryItems ?? []).map { ($0.name, $0.value ?? "") }, uniquingKeysWith: { a, _ in a })
        let host = url.host?.lowercased() ?? ""
        let pathParts = url.path.split(separator: "/").map(String.init)
        switch host {
        case "pair":
            guard let raw = query["url"], let server = ServerAddress.normalize(raw) else { return nil }
            let code = query["code"].flatMap(Self.pairingCode)
            self = .pair(server: server, code: code)
        case "bot":
            guard let id = pathParts.first else { return nil }
            let item = query["item"].flatMap { $0.isEmpty ? nil : $0 }
            self = .bot(id, item: item)
        case "group":
            guard let id = pathParts.first else { return nil }
            self = .group(id, item: query["item"].flatMap { $0.isEmpty ? nil : $0 })
        case "approval":
            guard let id = pathParts.first else { return nil }
            self = .approval(id)
        case "inbox":
            self = .inbox
        case "oauth-done":
            self = .oauthDone(connectionId: query["connection"])
        case "page":
            guard let id = pathParts.first else { return nil }
            self = .page(id)
        case "task":
            guard let id = pathParts.first else { return nil }
            self = .task(id)
        case "meeting":
            guard let id = pathParts.first else { return nil }
            self = .meeting(id, atMs: query["at"].flatMap { Int($0) }.map { max(0, $0) })
        case "meetings":
            self = .meetings
        case "routine":
            guard let id = pathParts.first else { return nil }
            self = .routine(id)
        case "routines":
            self = .routines
        default:
            return nil
        }
    }

    /// A code as the server takes it, or nil: 6 digits ("123 456" too), or the
    /// long one of a link.
    public static func pairingCode(_ text: String) -> String? {
        let digits = text.filter(\.isNumber)
        if digits.count == 6, text.allSatisfy({ $0.isNumber || $0.isWhitespace || $0 == "-" || $0 == "–" }) { return digits }
        let long = text.trimmingCharacters(in: .whitespacesAndNewlines)
        return (20...80).contains(long.count) && long.allSatisfy { $0.isASCII && ($0.isLetter || $0.isNumber) } ? long : nil
    }

    /// `https://<server>/connect#<code>`, what `acorn pair --link` prints.
    private static func connectPage(_ url: URL) -> (URL, String)? {
        guard let scheme = url.scheme?.lowercased(), ["http", "https"].contains(scheme), url.path.hasSuffix("/connect"),
              let code = url.fragment.flatMap(pairingCode), var comps = URLComponents(url: url, resolvingAgainstBaseURL: false) else { return nil }
        comps.fragment = nil
        comps.query = nil
        comps.path = String(comps.path.dropLast("/connect".count))
        guard let server = comps.string.flatMap(ServerAddress.normalize) else { return nil }
        return (server, code)
    }

    public var url: URL {
        var comps = URLComponents()
        comps.scheme = "acorn"
        switch self {
        case .pair(let server, let code):
            comps.host = "pair"
            comps.queryItems = [URLQueryItem(name: "url", value: server.absoluteString)] + (code.map { [URLQueryItem(name: "code", value: $0)] } ?? [])
        case .bot(let id, let item):
            comps.host = "bot"
            comps.path = "/" + id
            comps.queryItems = item.map { [URLQueryItem(name: "item", value: $0)] }
        case .group(let id, let item):
            comps.host = "group"
            comps.path = "/" + id
            comps.queryItems = item.map { [URLQueryItem(name: "item", value: $0)] }
        case .approval(let id):
            comps.host = "approval"
            comps.path = "/" + id
        case .inbox:
            comps.host = "inbox"
        case .oauthDone(let id):
            comps.host = "oauth-done"
            comps.queryItems = id.map { [URLQueryItem(name: "connection", value: $0)] }
        case .page(let id):
            comps.host = "page"
            comps.path = "/" + id
        case .task(let id):
            comps.host = "task"
            comps.path = "/" + id
        case .meeting(let id, let at):
            comps.host = "meeting"
            comps.path = "/" + id
            comps.queryItems = at.map { [URLQueryItem(name: "at", value: String($0))] }
        case .meetings:
            comps.host = "meetings"
        case .routine(let id):
            comps.host = "routine"
            comps.path = "/" + id
        case .routines:
            comps.host = "routines"
        }
        return comps.url!
    }
}

/// Turns what people type into a server URL.
public enum ServerAddress {
    public static let defaultPort = 7777

    /// "my-box" → http://my-box:7777, "https://acorn.example.com" stays.
    public static func normalize(_ input: String) -> URL? {
        var s = input.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !s.isEmpty, !s.contains(" ") else { return nil }
        if !s.contains("://") { s = "http://" + s }
        guard var comps = URLComponents(string: s), let scheme = comps.scheme?.lowercased(), ["http", "https"].contains(scheme),
              let host = comps.host, !host.isEmpty else { return nil }
        comps.scheme = scheme
        if comps.port == nil, scheme == "http" { comps.port = defaultPort }
        if comps.path == "/" { comps.path = "" }
        comps.query = nil
        comps.fragment = nil
        return comps.url
    }

    /// Display form without scheme for http, e.g. "home-server:7777".
    public static func display(_ url: URL) -> String {
        var s = url.absoluteString
        if s.hasPrefix("http://") { s.removeFirst(7) }
        if s.hasSuffix("/") { s.removeLast() }
        return s
    }

    /// A path on the server ("/hooks/…") with its address in front.
    public static func full(_ path: String, server: URL?) -> String {
        guard path.hasPrefix("/"), let server else { return path }
        var base = server.absoluteString
        while base.hasSuffix("/") { base.removeLast() }
        return base + path
    }

    /// Whether services on the internet cannot call this address for sure:
    /// this machine, a home network, a tailnet.
    public static func isPrivate(_ address: String) -> Bool {
        guard let host = URLComponents(string: address)?.host?.lowercased() else { return false }
        if host == "localhost" || host.hasSuffix(".local") || host.hasSuffix(".ts.net") || !host.contains(".") { return true }
        let n = host.split(separator: ".").compactMap { Int($0) }
        guard n.count == 4, host.split(separator: ".").count == 4 else { return host.contains(":") }
        return n[0] == 10 || n[0] == 127 || (n[0] == 192 && n[1] == 168) || (n[0] == 172 && (16...31).contains(n[1]))
            || (n[0] == 100 && (64...127).contains(n[1])) || (n[0] == 169 && n[1] == 254)
    }
}
