import AuthenticationServices
import SwiftUI

/// Adds or changes one connection: what the user has typed, and the way to
/// the server (save, check, sign in).
@MainActor @Observable
final class ConnectionSetup {
    enum Source {
        case template(ConnectionTemplate)
        /// The user's own server, with a text already in the paste field.
        case own(pasted: String = "")
        case edit(Connection)
    }

    enum Phase: Equatable {
        /// With the reason why it could not be saved or reached.
        case form(AcornError?)
        case checking, signingIn, connected
        /// Saved, but not working. Without an error, the connection itself says why.
        case failed(AcornError?)
    }

    /// One header or variable while it is edited.
    struct Entry: Identifiable {
        let id = UUID()
        var name = ""
        /// Nil until something is typed. The server refuses an entry with
        /// neither a value nor a secret, but takes an empty value.
        var value: String?
        /// The secret that takes the place of the value.
        var secret: String?

        init() {}
        init(_ entry: NameValue) {
            name = entry.name
            value = entry.value
            secret = entry.secretRef
        }

        var input: NameValue { NameValue(name: name, value: secret == nil ? value : nil, secretRef: secret) }
    }

    let source: Source
    private let store: AcornStore
    private(set) var phase = Phase.form(nil)
    /// The connection this sheet made: saving again changes it instead of adding a second one.
    private(set) var createdId: String?

    // A template's fields.
    var inputs: [String: String] = [:]
    var secrets: [String: String] = [:]

    // The user's own server.
    var pasted = ""
    var name = ""
    var transport = ConnectionTransport.http
    var url = ""
    var command = ""
    var args = ""
    var headers: [Entry] = []
    var env: [Entry] = []

    var botIds: [String]?

    init(_ source: Source, store: AcornStore) {
        self.source = source
        self.store = store
        switch source {
        case .template: break
        case .own(let pasted):
            self.pasted = pasted
            readPasted()
        case .edit(let c):
            fill(c.input)
            botIds = c.botIds
        }
    }

    // MARK: The form

    var isNew: Bool { if case .edit = source { false } else { true } }

    /// The connection as it is on the server.
    var saved: Connection? { targetId.flatMap { id in store.connections.first { $0.id == id } } }
    private var targetId: String? { if case .edit(let c) = source { c.id } else { createdId } }

    /// Fills the fields from the pasted text, when it can be read.
    func readPasted() { if let found = ConnectionPaste.parse(pasted) { fill(found) } }

    private func fill(_ c: ConnectionInput) {
        name = c.name
        transport = c.transport
        url = c.url ?? ""
        command = c.command ?? ""
        args = Self.joined(c.args ?? [])
        headers = (c.headers ?? []).map(Entry.init)
        env = (c.env ?? []).map(Entry.init)
    }

    /// Arguments as one line that `ConnectionPaste.tokens` splits back into the same list.
    static func joined(_ args: [String]) -> String {
        args.map { arg in
            guard arg.isEmpty || arg.contains(where: { $0.isWhitespace || $0 == "\"" || $0 == "'" || $0 == "\\" }) else { return arg }
            return "\"" + arg.replacingOccurrences(of: "\\", with: "\\\\").replacingOccurrences(of: "\"", with: "\\\"") + "\""
        }.joined(separator: " ")
    }

    /// The name used when the Name field is left empty.
    var derivedName: String? {
        if transport == .http {
            return URL(string: url.trimmed).flatMap { $0.host() == nil ? nil : ConnectionPaste.name(forURL: $0) }
        }
        return command.isEmpty ? nil : ConnectionPaste.name(forCommand: command, args: ConnectionPaste.tokens(args))
    }

    func isInVault(_ secret: String) -> Bool { store.secrets.contains { $0.name == secret } }

    var isValid: Bool {
        if case .template(let t) = source {
            return t.inputNeeds.allSatisfy { need in need.id.map { inputs[$0]?.trimmed.isEmpty == false } ?? true }
                && t.secrets.allSatisfy { isInVault($0) || secrets[$0]?.isEmpty == false }
        }
        guard transport == .http else { return !command.trimmed.isEmpty }
        guard let u = URL(string: url.trimmed), let scheme = u.scheme?.lowercased() else { return false }
        return (scheme == "https" || scheme == "http") && u.host() != nil
    }

    var input: ConnectionInput {
        if case .template(let t) = source {
            var input = t.filledInput(inputs.mapValues { $0.trimmed })
            input.botIds = botIds
            return input
        }
        let isWeb = transport == .http
        return ConnectionInput(name: name.trimmed.nonEmpty ?? derivedName ?? String(localized: "Server"), transport: transport,
                               url: isWeb ? url.trimmed : nil,
                               // Empty lists are sent: that is how the last header goes away.
                               headers: isWeb ? headers.map(\.input) : [],
                               command: isWeb ? nil : command.trimmed,
                               args: isWeb ? [] : ConnectionPaste.tokens(args),
                               env: isWeb ? [] : env.map(\.input), botIds: botIds)
    }

    // MARK: To the server

    /// `signIn` runs the browser sign-in of the connection with this id.
    func save(signIn: (String) async throws -> Void) async {
        phase = .checking
        let id: String
        do {
            if case .template(let t) = source {
                // New values become vault secrets; the template's input names them.
                for secret in t.secrets where !isInVault(secret) {
                    try await store.saveSecret(id: nil, SecretInput(name: secret, label: "\(t.name) · \(t.label(ofSecret: secret) ?? secret)",
                                                                    value: secrets[secret] ?? "", description: "", botIds: nil))
                }
            }
            id = try await store.saveConnection(id: targetId, input).id
            if isNew { createdId = id }
        } catch {
            phase = .form(AcornError.from(error))
            return
        }
        await check(id, signIn: signIn)
    }

    /// Try Again and Sign In, once it is saved.
    func retry(signIn: (String) async throws -> Void) async {
        if let targetId { await check(targetId, signIn: signIn) }
    }

    private func check(_ id: String, signIn: (String) async throws -> Void) async {
        phase = .checking
        do {
            try await store.testConnection(id)
            if saved?.status == .needsAuth {
                phase = .signingIn
                try await signIn(id)
            }
            phase = saved?.status == .ok ? .connected : .failed(nil)
        } catch let e as ASWebAuthenticationSessionError where e.code == .canceledLogin {
            // The user closed the browser window: Sign In is offered again.
            phase = .failed(nil)
        } catch {
            phase = .failed(AcornError.from(error))
        }
    }

    /// Back to the form, which still says what went wrong.
    func changeSettings() { if case .failed(let error) = phase { phase = .form(error) } }

    /// Takes away the connection this sheet made. False when the server refused.
    func remove() async -> Bool {
        guard let createdId else { return false }
        do { try await store.deleteConnection(createdId); return true } catch {
            phase = .failed(AcornError.from(error))
            return false
        }
    }
}

extension ConnectionTemplate {
    /// What the catalog calls a secret: "Personal access token".
    func label(ofSecret name: String) -> String? {
        needs.first { $0.kind == "secret" && $0.id == name }?.label
    }
}
