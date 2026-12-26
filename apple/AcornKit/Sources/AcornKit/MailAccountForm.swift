import Foundation

/// A mail account as the user types it, and the request that comes out of it.
public struct MailAccountForm: Equatable, Sendable {
    public var address = ""
    public var password = ""
    public var name = ""
    public var fromName = ""
    public var user = ""
    public var imap = Server(.reading)
    public var smtp = Server(.sending)
    public var sends = true

    public init() {}

    public init(_ a: MailAccount) {
        address = a.address
        (name, fromName, user) = (a.name ?? "", a.fromName ?? "", a.user ?? "")
        (imap, smtp, sends) = (Server(.reading, a.imap), Server(.sending, a.smtp), !a.readsOnly)
    }

    /// One server as the user types it; empty fields stay with what Acorn found.
    public struct Server: Equatable, Sendable {
        public enum Purpose: Sendable { case reading, sending }

        public let purpose: Purpose
        public var host = ""
        public var port = ""
        public var security = MailSecurity.tls

        init(_ purpose: Purpose) { self.purpose = purpose }

        init(_ purpose: Purpose, _ s: MailServer) {
            self.purpose = purpose
            (host, port, security) = (s.host, String(s.port), s.security)
        }

        public func usualPort(_ security: MailSecurity) -> Int {
            switch purpose {
            case .reading: security == .tls ? 993 : 143
            case .sending: security == .tls ? 465 : 587
            }
        }

        /// The usual port goes with the choice; a port of the user's own stays.
        public mutating func choose(_ new: MailSecurity) {
            if port == String(usualPort(security)) { port = String(usualPort(new)) }
            security = new
        }

        /// Nil: the user typed nothing, and Acorn takes the server it finds.
        func server(found: MailServer?) throws -> MailServer? {
            if host.trimmed.isEmpty, port.trimmed.isEmpty, security == found?.security ?? .tls { return nil }
            return try server(named: host.trimmed.isEmpty ? found?.host ?? "" : host.trimmed)
        }

        func server(named name: String) throws -> MailServer {
            guard !name.isEmpty else {
                throw AcornError(code: "invalid", message: purpose == .reading ? String(localized: "The server for reading (IMAP) needs a name.") : String(localized: "The server for sending (SMTP) needs a name."))
            }
            guard let number = port.trimmed.isEmpty ? usualPort(security) : Int(port.trimmed), 1...65535 ~= number else {
                throw AcornError(code: "invalid", message: purpose == .reading ? String(localized: "The port for reading (IMAP) must be a number from 1 to 65535.") : String(localized: "The port for sending (SMTP) must be a number from 1 to 65535."))
            }
            return MailServer(host: name, port: number, security: security)
        }

        /// Nil: still the server that the account has.
        func change(from old: MailServer) throws -> MailServer? {
            guard self != Self(purpose, old) else { return nil }
            let new = try server(named: host.trimmed)
            return new == old ? nil : new
        }
    }

    public var hasAddress: Bool {
        let parts = address.trimmed.split(separator: "@", omittingEmptySubsequences: false)
        return parts.count == 2 && !parts[0].isEmpty && parts[1].contains(".") && !parts[1].hasSuffix(".") && !parts[1].hasPrefix(".")
    }

    /// The request that adds the account.
    public func input(lookup: MailLookup, botIds: [String]) throws -> MailAccountInput {
        MailAccountInput(address: address.trimmed, user: user.trimmed.isEmpty ? nil : user.trimmed,
                         password: lookup.auth == .microsoft ? nil : password, imap: try imap.server(found: lookup.imap),
                         smtp: sends ? try smtp.server(found: lookup.smtp) : nil, sending: sends ? nil : .off, botIds: botIds)
    }

    /// Only what the user changed: the server tries a new server or password before it saves it.
    public func changes(from a: MailAccount) throws -> MailAccountInput {
        var i = MailAccountInput()
        if name.trimmed != a.name ?? "" { i.name = name.trimmed }
        if fromName.trimmed != a.fromName ?? "" { i.fromName = fromName.trimmed }
        if user.trimmed != a.user ?? "" { i.user = user.trimmed }
        if !password.trimmed.isEmpty { i.password = password }
        i.imap = try imap.change(from: a.imap)
        if sends { i.smtp = try smtp.change(from: a.smtp) }
        if sends == a.readsOnly { i.sending = sends ? .on : .off }
        return i
    }
}

private extension String {
    var trimmed: String { trimmingCharacters(in: .whitespacesAndNewlines) }
}
