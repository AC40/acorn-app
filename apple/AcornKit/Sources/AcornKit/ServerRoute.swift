import CryptoKit
import Foundation

/// The other addresses of a server. `ServerAccount.serverURL`, the one the
/// device was paired with, stays the name of the account, also when the user
/// removes it from the list.
public struct ServerAddresses: Codable, Hashable, Sendable {
    /// What the server has told about itself.
    public var told: [URL] = []
    /// What the user has added.
    public var added: [URL] = []
    public var removed: [URL] = []
    /// The server has proven itself once. From then on it always must, also
    /// at the address it was paired with.
    public var proves = false

    public init(told: [URL] = [], added: [URL] = [], removed: [URL] = [], proves: Bool = false) {
        self.told = told
        self.added = added
        self.removed = removed
        self.proves = proves
    }

    /// All that may be used, without doubles. Never empty.
    public func all(with first: URL) -> [URL] {
        var out: [URL] = []
        for u in [first] + added + told where !out.contains(u) && !removed.contains(u) { out.append(u) }
        return out.isEmpty ? [first] : out
    }
}

extension ServerAccount {
    public var allAddresses: [URL] { (addresses ?? ServerAddresses()).all(with: serverURL) }

    /// This new sign-in with the addresses the user has added and removed in
    /// an old one. A server with several addresses must prove itself, so one
    /// that cannot do that starts with the address it was paired at.
    public func keepingAddresses(of old: ServerAccount, transport: any HTTPTransport) async -> ServerAccount {
        guard let known = old.addresses, !(known.added.isEmpty && known.removed.isEmpty),
              (try? await ServerRoute(account: self, transport: transport).prove(serverURL)) != nil else { return self }
        var new = self
        new.addresses = ServerAddresses(added: known.added, removed: known.removed.filter { $0 != serverURL }, proves: true)
        return new
    }
}

/// Finds the address of a server that answers now.
///
/// The token of the device never goes to an address before the server has
/// proven itself there, on this network: 192.168.1.20 is another machine in
/// another home. The app sends a random number, and the server answers with a
/// code whose key is the hash of the token. Both have it; it is never sent.
/// Only between the pairing and the first proof is the address it was paired
/// with trusted without one.
public final class ServerRoute: @unchecked Sendable {
    /// How long the others wait for the last good address.
    var headStart: Duration = .seconds(1)
    /// The address in use has changed.
    public var onChange: (@Sendable (URL) -> Void)? {
        get { lock.withLock { change } }
        set { lock.withLock { change = newValue } }
    }

    private let serverURL: URL, token: String, deviceId: String
    private let transport: any HTTPTransport
    private let lastKey: String?

    private let lock = NSLock()
    private var addresses: ServerAddresses
    private var good: URL?
    private var last: URL?
    /// Goes up when what is known may be wrong: a search that began before is not believed.
    private var round = 0
    private var search: Task<URL, any Error>?
    private var change: (@Sendable (URL) -> Void)?

    /// - remembers: keeps the last good address for the next start of the app.
    public init(account: ServerAccount, transport: any HTTPTransport, remembers: Bool = false) {
        serverURL = account.serverURL
        token = account.token
        deviceId = account.deviceId
        addresses = account.addresses ?? ServerAddresses()
        self.transport = transport
        lastKey = remembers ? Self.lastKey(account) : nil
        last = lastKey.flatMap { UserDefaults.standard.string(forKey: $0) }.flatMap(URL.init(string:))
    }

    private static func lastKey(_ a: ServerAccount) -> String { "lastAddress." + a.id }
    public static func forgetLast(of a: ServerAccount) { UserDefaults.standard.removeObject(forKey: lastKey(a)) }

    /// The address that has proven itself on this network. Nil: ask `resolved()`.
    public var current: URL? { lock.withLock { needsNoProof ? serverURL : good } }

    /// Just paired: there is the one address the pairing used, and nothing to ask.
    private var needsNoProof: Bool { !addresses.proves && addresses.all(with: serverURL) == [serverURL] }

    /// - proven: where the server has just proven itself.
    public func update(_ a: ServerAddresses, proven: URL? = nil) {
        lock.withLock {
            let isOther = a.all(with: serverURL) != addresses.all(with: serverURL)
            addresses = a
            // A search in the old list may still find an address that was removed.
            if isOther, search != nil { forgetLocked() }
            if let proven { good = proven }
            if let good, !a.all(with: serverURL).contains(good) { forgetLocked() }
        }
    }

    /// Another network, or no answer from `url`: the next request looks again.
    public func forget(_ url: URL? = nil) {
        lock.withLock { if url == nil || url == good { forgetLocked() } }
    }

    private func forgetLocked() {
        good = nil
        search = nil
        round += 1
    }

    /// The address to use now. All who ask at the same time wait for one search.
    public func resolved() async throws -> URL {
        while true {
            let (task, mine) = lock.withLock { (searchLocked(), round) }
            let result = await task.result
            // The network changed meanwhile: what was found says nothing now.
            if lock.withLock({ round == mine }) { return try result.get() }
            try Task.checkCancellation()
        }
    }

    private func searchLocked() -> Task<URL, any Error> {
        if needsNoProof { return Task { [serverURL] in serverURL } }
        if let good { return Task { good } }
        if let search { return search }
        let mine = round
        var list = addresses.all(with: serverURL)
        if let last, let i = list.firstIndex(of: last) { list.swapAt(0, i) }
        let t = Task { [self, list] in
            do {
                let url = try await self.first(of: list)
                self.found(url, round: mine)
                return url
            } catch {
                self.lock.withLock { if self.round == mine { self.search = nil } }
                throw error
            }
        }
        search = t
        return t
    }

    private func found(_ url: URL, round mine: Int) {
        let tell: (@Sendable (URL) -> Void)? = lock.withLock {
            guard round == mine else { return nil }
            good = url
            last = url
            search = nil
            return change
        }
        guard let tell else { return }
        if let lastKey { UserDefaults.standard.set(url.absoluteString, forKey: lastKey) }
        tell(url)
    }

    /// The last good one gets a head start; then all others at the same time.
    private func first(of list: [URL]) async throws -> URL {
        try await withThrowingTaskGroup(of: (URL, AcornError?)?.self) { group in
            func ask(_ u: URL) {
                group.addTask {
                    do { try await self.prove(u); return (u, nil) } catch { return (u, AcornError.from(error)) }
                }
            }
            ask(list[0])
            var waiting = Array(list.dropFirst()), open = 1, problems: [AcornError] = []
            if !waiting.isEmpty { group.addTask { [headStart] in try? await Task.sleep(for: headStart); return nil } }
            while open > 0, let answer = try await group.next() {
                if let (url, problem) = answer {
                    guard let problem else { group.cancelAll(); return url }
                    open -= 1
                    problems.append(problem)
                }
                // The head start is over, or the first one has failed.
                for u in waiting { ask(u); open += 1 }
                waiting = []
            }
            group.cancelAll()
            // "Signed out" and "somebody else" say more than "no answer".
            throw problems.first { $0.isUnauthorized } ?? problems.first { $0.code == Self.stranger.code } ?? problems.first ?? AcornError.from(CancellationError())
        }
    }

    static let stranger = AcornError(code: "not_your_server", message: String(localized: "Another server answers at this address."),
                                     hint: String(localized: "Check the network."))

    /// Throws unless this very server answers at `url`. Sends no token.
    public func prove(_ url: URL) async throws {
        struct Question: Encodable { var deviceId: String; var nonce: String }
        struct Answer: Decodable { var proof: String }
        let nonce = Data(SymmetricKey(size: .bits256).withUnsafeBytes { Data($0) }).base64EncodedString()
        var r = try APIClient(baseURL: url).makeRequest(.post, "/api/prove", body: JSONEncoder().encode(Question(deviceId: deviceId, nonce: nonce)))
        r.timeoutInterval = 8
        r.cachePolicy = .reloadIgnoringLocalCacheData
        let (data, answer): (Data, HTTPURLResponse)
        do { (data, answer) = try await transport.send(r) } catch { throw AcornError.from(error) }
        // A stranger could send the question on to the real server with a redirect.
        guard let from = answer.url, Self.origin(from) == Self.origin(url) else { throw Self.stranger }
        switch answer.statusCode {
        case 200:
            guard let a = try? JSONDecoder().decode(Answer.self, from: data), Self.isProof(a.proof, token: token, nonce: nonce) else { throw Self.stranger }
        case 401:
            // Only Acorn says that a device is signed out; a sign-in page in front of something else says 401, too.
            guard (try? AcornJSON.decoder.decode(ErrorEnvelope.self, from: data)) != nil else { throw Self.stranger }
            throw AcornError.answer(status: 401, body: data)
        case 500...:
            throw AcornError.answer(status: answer.statusCode, body: data)
        default:
            throw AcornError.answer(status: answer.statusCode, body: data) == .olderServer ? .olderServer : Self.stranger
        }
    }

    static func isProof(_ proof: String, token: String, nonce: String) -> Bool {
        guard let code = Data(base64Encoded: proof) else { return false }
        let hash = SHA256.hash(data: Data(token.utf8)).map { String(format: "%02x", $0) }.joined()
        return HMAC<SHA256>.isValidAuthenticationCode(code, authenticating: Data("acorn-server-proof-v1\n\(nonce)".utf8), using: SymmetricKey(data: Data(hash.utf8)))
    }

    fileprivate static func origin(_ u: URL) -> String {
        let scheme = u.scheme?.lowercased() ?? ""
        return "\(scheme)://\(u.host()?.lowercased() ?? ""):\(u.port ?? (scheme == "https" ? 443 : 80))"
    }
}

extension APIClient {
    /// The client of a paired server, with all its addresses.
    public init(account: ServerAccount, transport: any HTTPTransport, remembers: Bool = false) {
        self.init(baseURL: account.serverURL, token: account.token, transport: transport)
        route = ServerRoute(account: account, transport: transport, remembers: remembers)
    }

    /// The same request at the address that answers now. Every request goes
    /// through here before it is sent, because it carries the token.
    public func addressed(_ r: URLRequest) async throws -> URLRequest {
        guard let route else { return r }
        return try Self.moved(r, from: baseURL, to: await route.resolved())
    }

    /// For a player that starts at once: only an address that is known already.
    public func addressedNow(_ r: URLRequest) throws -> URLRequest {
        guard let route else { return r }
        guard let to = route.current else { throw AcornError.from(URLError(.notConnectedToInternet)) }
        return try Self.moved(r, from: baseURL, to: to)
    }

    /// Runs one request, and looks for another address when nobody answers.
    func noting<T>(_ r: URLRequest, _ send: (URLRequest) async throws -> T) async throws -> T {
        let used = route?.current
        do { return try await send(r) } catch {
            if let route, let used, AcornError.from(error).isConnectivity { route.forget(used) }
            throw error
        }
    }

    /// Throws for a request to anybody else: it carries the token.
    static func moved(_ r: URLRequest, from: URL, to: URL) throws -> URLRequest {
        guard let url = r.url, ServerRoute.origin(url) == ServerRoute.origin(from),
              var c = URLComponents(url: url, resolvingAgainstBaseURL: false), let target = URLComponents(url: to, resolvingAgainstBaseURL: false) else {
            throw AcornError.from(URLError(.badURL))
        }
        guard from != to else { return r }
        let old = trimmed(from), new = trimmed(to)
        c.scheme = target.scheme
        c.host = target.host
        c.port = target.port
        if c.percentEncodedPath.hasPrefix(old) { c.percentEncodedPath = new + c.percentEncodedPath.dropFirst(old.count) }
        var out = r
        out.url = c.url
        return out
    }

    private static func trimmed(_ u: URL) -> String {
        let p = URLComponents(url: u, resolvingAgainstBaseURL: false)?.percentEncodedPath ?? ""
        return p.hasSuffix("/") ? String(p.dropLast()) : p
    }

    // MARK: Addresses

    /// One address the server knows of itself.
    public struct KnownAddress: Codable, Hashable, Sendable {
        public var url: URL
    }
    private struct Known: Codable, Sendable { @Lenient var addresses: [KnownAddress] }

    public func knownAddresses() async throws -> [URL] {
        let k: Known = try await request(.get, "/api/addresses")
        return k.addresses.map(\.url)
    }
}

extension AcornStore {
    /// Every address of this server that may be used.
    public var allAddresses: [URL] { addresses.all(with: account.serverURL) }

    /// Reads what the server knows of itself. Asked at every connection, and
    /// server 0.3.0 does not have it: without an answer the app goes on, without
    /// a word, with the addresses it has.
    func refreshAddresses() async {
        guard let route = api.route, let told = try? await api.knownAddresses() else { return }
        var proven: URL?
        if !addresses.proves {
            // From now on it always must, so it has to work once.
            guard let at = route.current, (try? await route.prove(at)) != nil else { return }
            proven = at
        }
        var a = addresses
        a.told = told
        a.proves = true
        if a != addresses { keep(a, proven: proven) }
    }

    /// Adds an address after the server has proven itself there.
    public func addAddress(_ text: String) async throws {
        guard let url = ServerAddress.normalize(text) else {
            throw AcornError(code: "network_bad_url", message: String(localized: "That isn't a valid server address."), hint: String(localized: "Use something like http://my-server:7777."))
        }
        guard !allAddresses.contains(url) else { throw AcornError(code: "conflict", message: String(localized: "This address is in the list already.")) }
        guard let route = api.route else { return }
        try await route.prove(url)
        var a = addresses
        a.removed.removeAll { $0 == url }
        if url != account.serverURL, !a.told.contains(url) { a.added.append(url) }
        keep(a)
    }

    /// The last one stays. What the server tells again stays away, too.
    public func removeAddress(_ url: URL) {
        guard allAddresses.count > 1, allAddresses.contains(url) else { return }
        var a = addresses
        a.added.removeAll { $0 == url }
        a.removed.append(url)
        keep(a)
        if addressInUse == url { stream?.followAddress() }
    }

    private func keep(_ a: ServerAddresses, proven: URL? = nil) {
        addresses = a
        api.route?.update(a, proven: proven)
        onAddresses?(a)
    }
}
