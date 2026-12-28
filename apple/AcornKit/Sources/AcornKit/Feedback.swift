import Foundation

public struct FeedbackReport: Encodable, Equatable, Sendable {
    public enum Kind: String, Codable, CaseIterable, Sendable { case problem, idea, praise }

    public struct About: Encodable, Equatable, Sendable {
        public var version: String
        public var system: String
        public var device: String
        public var server: String?

        public init(version: String, system: String, device: String, server: String? = nil) {
            self.version = version
            self.system = system
            self.device = device
            self.server = server
        }

        public var line: String { (["Acorn \(version)", system, device] + (server.map { ["server \($0)"] } ?? [])).joined(separator: ", ") }
    }

    public static let maxText = 5000
    public static let maxPicture = 1_800_000

    public var kind: Kind
    public var text: String
    public var contact: String?
    public var app: About
    public var picture: Data?
    public var diagnostics: String?

    public init(kind: Kind, text: String, contact: String? = nil, app: About, picture: Data? = nil, diagnostics: String? = nil) {
        self.kind = kind
        self.text = text
        self.contact = contact
        self.app = app
        self.picture = picture
        self.diagnostics = diagnostics
    }
}

public struct FeedbackSender: Sendable {
    public static let current: FeedbackSender = {
        let named = Bundle.main.object(forInfoDictionaryKey: "AcornFeedbackURL") as? String
        return FeedbackSender(url: named.flatMap { $0.isEmpty ? nil : URL(string: $0) } ?? standard)
    }()
    public static let standard = URL(string: "https://acorn-feedback.aaron-c-richter.workers.dev")!

    public var url: URL
    let transport: any HTTPTransport

    public init(url: URL = Self.standard, transport: any HTTPTransport = URLSessionTransport(session: .private)) {
        self.url = url
        self.transport = transport
    }

    public func send(_ report: FeedbackReport) async throws {
        var r = URLRequest(url: url, cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: 40)
        r.httpMethod = "POST"
        r.setValue("application/json", forHTTPHeaderField: "Content-Type")
        r.httpBody = try JSONEncoder().encode(report)
        let data: Data, answer: HTTPURLResponse
        do { (data, answer) = try await transport.send(r) } catch let e as URLError {
            let offline = [.notConnectedToInternet, .networkConnectionLost, .dataNotAllowed].contains(e.code)
            throw AcornError(code: "feedback", message: offline ? String(localized: "You're offline.") : String(localized: "The feedback could not be sent."), hint: String(localized: "Your text stays here. Try again later."))
        }
        guard answer.statusCode != 201 else { return }
        struct Refusal: Decodable { struct Why: Decodable { var message: String }; var error: Why }
        let why = try? JSONDecoder().decode(Refusal.self, from: data).error.message
        throw AcornError(code: "feedback", message: why ?? String(localized: "The feedback could not be sent."), hint: String(localized: "Your text stays here."), status: answer.statusCode)
    }
}

extension URLSession {
    public static let `private`: URLSession = {
        let c = URLSessionConfiguration.ephemeral
        c.httpCookieStorage = nil
        c.httpShouldSetCookies = false
        c.urlCache = nil
        c.httpAdditionalHeaders = ["User-Agent": "Acorn", "Accept-Language": "en"]
        return URLSession(configuration: c)
    }()
}
