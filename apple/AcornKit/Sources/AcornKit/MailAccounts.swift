import Foundation

public enum MailSecurity: String, OpenEnum, CaseIterable {
    case tls, starttls
    public static let unknownValue = MailSecurity.tls
}

public struct MailServer: Codable, Hashable, Sendable {
    @Lenient public var host: String
    @Lenient public var port: Int
    @Lenient public var security: MailSecurity

    public init(host: String, port: Int, security: MailSecurity) {
        self.host = host
        self.port = port
        self.security = security
    }

    public var display: String { host.isEmpty ? "" : "\(host):\(port)" }
}

public enum MailAuth: String, OpenEnum {
    case password, microsoft
    public static let unknownValue = MailAuth.password
}

public enum MailState: String, OpenEnum {
    case connecting, syncing, ok, signIn = "sign_in", offline
    public static let unknownValue = MailState.connecting
}

public struct MailStatus: Codable, Hashable, Sendable {
    @Lenient public var state: MailState
    public var message: String?
    public var code: String?
    public var checked: Date?
    public var done: Int?
    public var total: Int?
}

public enum MailSending: String, OpenEnum {
    case on
    case off
    case blocked
    case unknown = ""
    public static let unknownValue = MailSending.unknown
}

public struct MailAccount: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    @Lenient public var address: String
    public var name: String?
    public var fromName: String?
    public var user: String?
    @Lenient public var auth: MailAuth
    public var imap: MailServer
    public var smtp: MailServer
    @Lenient public var sending: MailSending
    @Lenient public var botIds: [String]
    public var provider: String?
    public var status: MailStatus
    @Lenient public var mails: Int

    public var title: String { name.flatMap { $0.isEmpty ? nil : $0 } ?? address }
    public var readsOnly: Bool { sending == .off }
    public var needsAdmin: Bool { status.state == .signIn && status.code == MailAccount.adminApproval }
    public static let adminApproval = "admin_approval"

    public var statusLine: String {
        switch status.state {
        case .connecting: return String(localized: "Connecting…")
        case .syncing:
            guard let total = status.total, total > 0 else { return String(localized: "Loading mail…") }
            return String(localized: "Loading mail… \(min(status.done ?? 0, total).formatted()) of \(total.formatted())")
        case .ok: return readsOnly ? String(localized: "Connected · read-only") : sending == .blocked ? String(localized: "Connected · can’t send") : String(localized: "Connected")
        case .signIn: return status.message ?? String(localized: "Sign in again")
        case .offline: return status.message ?? String(localized: "Mail server unreachable. Retrying automatically.")
        }
    }
}

public struct MailMicrosoft: Codable, Hashable, Sendable {
    @Lenient public var ready: Bool
    public var clientId: String?
    public var tenant: String?
    @Lenient public var fixed: Bool
    @Lenient public var redirect: String
}

public struct MailOverview: Codable, Hashable, Sendable {
    @Lenient public var accounts: [MailAccount]
    @Lenient public var keepDays: Int
    @Lenient public var keepChoices: [Int]
    public var microsoft: MailMicrosoft?

    public func account(_ id: String?) -> MailAccount? { accounts.first { $0.id == id } }
}

public struct MailLookup: Codable, Hashable, Sendable {
    @Lenient public var address: String
    @Lenient public var provider: String
    @Lenient public var found: Bool
    @Lenient public var auth: MailAuth
    public var passwordUrl: String?
    @Lenient public var steps: [String]
    public var note: String?
    public var user: String?
    public var imap: MailServer?
    public var smtp: MailServer?
    public var problem: String?
    public var adminUrl: String?
    public var existing: String?
}

public struct MailAccountInput: Codable, Hashable, Sendable {
    public var address: String?
    public var name: String?
    public var fromName: String?
    public var user: String?
    public var password: String?
    public var imap: MailServer?
    public var smtp: MailServer?
    public var sending: MailSending?
    public var botIds: [String]?
    public var redirectUri: String?

    public init(address: String? = nil, name: String? = nil, fromName: String? = nil, user: String? = nil, password: String? = nil,
                imap: MailServer? = nil, smtp: MailServer? = nil, sending: MailSending? = nil, botIds: [String]? = nil) {
        self.address = address
        self.name = name
        self.fromName = fromName
        self.user = user
        self.password = password
        self.imap = imap
        self.smtp = smtp
        self.sending = sending
        self.botIds = botIds
    }
}

public struct MailSignInStart: Codable, Hashable, Sendable {
    public var url: String
    @Lenient public var state: String
}

public struct MailAdded: Codable, Hashable, Sendable {
    public var account: MailAccount
    public var notice: String?
    public init(account: MailAccount, notice: String? = nil) {
        self.account = account
        self.notice = notice
    }
}

extension APIClient {
    public func mail() async throws -> MailOverview { try await request(.get, "/api/mail") }

    private static let serviceTimeout = ServerLimit.mailServer + 10

    public func mailLookup(address: String) async throws -> MailLookup {
        try await request(.post, "/api/mail/lookup", body: ["address": address], timeout: Self.serviceTimeout)
    }

    public func addMailAccount(_ input: MailAccountInput) async throws -> MailAccount {
        try await request(.post, "/api/mail/accounts", body: input, timeout: Self.serviceTimeout)
    }

    public func updateMailAccount(_ id: String, _ input: MailAccountInput) async throws -> MailAccount {
        try await request(.patch, "/api/mail/accounts/\(Self.esc(id))", body: input, timeout: Self.serviceTimeout)
    }

    public func deleteMailAccount(_ id: String) async throws -> MailOverview {
        try await request(.delete, "/api/mail/accounts/\(Self.esc(id))")
    }

    public func checkMailAccount(_ id: String) async throws -> MailAccount {
        try await request(.post, "/api/mail/accounts/\(Self.esc(id))/check", body: Empty(), timeout: Self.serviceTimeout)
    }

    public func setMailSettings(keepDays: Int? = nil, microsoftClientId: String? = nil, microsoftTenant: String? = nil) async throws -> MailOverview {
        struct Body: Encodable { var keepDays: Int?; var microsoftClientId: String?; var microsoftTenant: String? }
        return try await request(.patch, "/api/mail/settings", body: Body(keepDays: keepDays, microsoftClientId: microsoftClientId, microsoftTenant: microsoftTenant))
    }

    public func startMicrosoftMail(_ input: MailAccountInput) async throws -> MailSignInStart {
        try await request(.post, "/api/mail/microsoft/start", body: input)
    }

    public func finishMicrosoftMail(_ answer: [String: String]) async throws -> MailAdded {
        try await request(.post, "/api/mail/microsoft/finish", body: answer)
    }
}

extension AcornStore {
    public func refreshMail() async throws { try await readList({ try await self.api.mail() }) { self.mail = $0 } }

    func take(_ o: MailOverview) {
        let changed = Set(o.accounts.map(\.id)) != Set(mail?.accounts.map(\.id) ?? [])
        mail = o
        if changed, eventCatalog != nil { Task { await refreshEventCatalog() } }
    }

    private func take(_ a: MailAccount) {
        guard var o = mail else { return }
        if let i = o.accounts.firstIndex(where: { $0.id == a.id }) { o.accounts[i] = a } else { o.accounts.append(a) }
        take(o)
    }

    public func addMailAccount(_ input: MailAccountInput) async throws -> MailAccount {
        let a = try await api.addMailAccount(input)
        take(a)
        return a
    }

    @discardableResult
    public func updateMailAccount(_ id: String, _ input: MailAccountInput) async throws -> MailAccount {
        let a = try await api.updateMailAccount(id, input)
        take(a)
        return a
    }

    public func deleteMailAccount(_ id: String) async throws { take(try await api.deleteMailAccount(id)) }

    @discardableResult
    public func checkMailAccount(_ id: String) async throws -> MailAccount {
        let a = try await api.checkMailAccount(id)
        take(a)
        return a
    }

    public func setMailSettings(keepDays: Int? = nil, microsoftClientId: String? = nil, microsoftTenant: String? = nil) async throws {
        take(try await api.setMailSettings(keepDays: keepDays, microsoftClientId: microsoftClientId, microsoftTenant: microsoftTenant))
    }

    public func setMailAccount(_ id: String, bot: String, on: Bool) async throws {
        guard let a = mail?.account(id) else {
            throw AcornError(code: "not_found", message: String(localized: "Acorn doesn't have this mail account."), hint: String(localized: "Open the mail accounts again."))
        }
        let ids = a.botIds.filter { $0 != bot } + (on ? [bot] : [])
        try await updateMailAccount(id, MailAccountInput(botIds: ids))
    }
}

extension ToolTitle {
    static let mailTools: [String: String] = [
        "mailbox_accounts": String(localized: "Look at your mail accounts"), "mailbox_search": String(localized: "Search your mail"), "mailbox_read": String(localized: "Read a mail"),
        "mailbox_attachment": String(localized: "Open an attachment"), "mailbox_draft": String(localized: "Save a draft"), "mailbox_send": String(localized: "Send a mail"),
        "mailbox_reply": String(localized: "Reply to a mail"), "mailbox_move": String(localized: "Move mail"), "mailbox_mark": String(localized: "Mark mail"),
    ]
}
