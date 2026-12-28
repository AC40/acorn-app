import AuthenticationServices
import SwiftUI

@MainActor @Observable
final class ConnectionSetup {
    enum Source {
        case template(ConnectionTemplate)
        case own(pasted: String = "")
        case edit(Connection)
    }

    enum Phase: Equatable {
        case form(AcornError?)
        case checking, signingIn, connected
        case failed(AcornError?)
    }

    struct Entry: Identifiable {
        let id = UUID()
        var name = ""
        var value: String?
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
    private(set) var createdId: String?

    var inputs: [String: String] = [:]
    var secrets: [String: String] = [:]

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

    var isNew: Bool { if case .edit = source { false } else { true } }

    var saved: Connection? { targetId.flatMap { id in store.connections.first { $0.id == id } } }
    private var targetId: String? { if case .edit(let c) = source { c.id } else { createdId } }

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

    static func joined(_ args: [String]) -> String {
        args.map { arg in
            guard arg.isEmpty || arg.contains(where: { $0.isWhitespace || $0 == "\"" || $0 == "'" || $0 == "\\" }) else { return arg }
            return "\"" + arg.replacingOccurrences(of: "\\", with: "\\\\").replacingOccurrences(of: "\"", with: "\\\"") + "\""
        }.joined(separator: " ")
    }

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
                               headers: isWeb ? headers.map(\.input) : [],
                               command: isWeb ? nil : command.trimmed,
                               args: isWeb ? [] : ConnectionPaste.tokens(args),
                               env: isWeb ? [] : env.map(\.input), botIds: botIds)
    }

    func save(signIn: (String) async throws -> Void) async {
        phase = .checking
        let id: String
        do {
            if case .template(let t) = source {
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
            phase = .failed(nil)
        } catch {
            phase = .failed(AcornError.from(error))
        }
    }

    func changeSettings() { if case .failed(let error) = phase { phase = .form(error) } }

    func remove() async -> Bool {
        guard let createdId else { return false }
        do { try await store.deleteConnection(createdId); return true } catch {
            phase = .failed(AcornError.from(error))
            return false
        }
    }
}

extension ConnectionTemplate {
    func label(ofSecret name: String) -> String? {
        needs.first { $0.kind == "secret" && $0.id == name }?.label
    }
}
