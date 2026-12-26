import Foundation

// Who may use what. Everything a bot can be allowed to use is an `AccessItem`,
// and every screen asks and changes it here: the page of a bot, the page of a
// connection, and Settings › Access show the same switch from two sides.

/// What a bot may do without any connection.
public enum BotAbility: String, CaseIterable, Hashable, Sendable {
    case shell, network, messageBots, manageBots, computer

    var key: WritableKeyPath<BotPermissions, Bool> {
        switch self {
        case .shell: \.shell
        case .network: \.network
        case .messageBots: \.messageBots
        case .manageBots: \.manageBots
        case .computer: \.useComputer
        }
    }
}

public enum AccessItem: Hashable, Sendable, Identifiable {
    case ability(BotAbility)
    case mail(String)
    /// A calendar account on the server.
    case calendars(String)
    case apple(AppleKind)
    case connection(String)
    case secret(String)

    public var id: String {
        switch self {
        case .ability(let a): "ability." + a.rawValue
        case .mail(let id): "mail." + id
        case .calendars(let id): "calendars." + id
        case .apple(let k): "apple." + k.rawValue
        case .connection(let id): "connection." + id
        case .secret(let id): "secret." + id
        }
    }

    /// It can be open to all bots, also the ones that come later.
    public var canBeForAll: Bool {
        switch self {
        case .connection, .secret: true
        case .ability, .mail, .calendars, .apple: false
        }
    }
}

/// Body and answer of `PUT /api/access`.
public struct AccessInput: Codable, Hashable, Sendable {
    public enum Kind: String, Codable, Sendable { case connection, secret }
    public var kind: Kind
    public var id: String
    public var botId: String?
    public var on: Bool
}

public struct AccessResult: Codable, Sendable {
    public var connection: Connection?
    public var secret: Secret?
    @Lenient public var bots: [Bot]
}

extension APIClient {
    public func setAccess(_ input: AccessInput) async throws -> AccessResult { try await request(.put, "/api/access", body: input) }
}

/// The two lists of a connection or a secret, read as the server reads them.
enum AccessRule {
    static func connection(_ c: Connection, _ bot: Bot) -> Bool {
        bot.connectionIds.contains(c.id) || (c.botIds?.contains(bot.id) ?? true)
    }

    static func secret(_ s: Secret, _ bot: Bot) -> Bool {
        (bot.secretIds?.contains(s.id) ?? true) && (s.botIds?.contains(bot.id) ?? true)
    }
}

extension AcornStore {
    public func allows(_ item: AccessItem, _ bot: Bot) -> Bool {
        switch item {
        case .ability(let a): bot.permissions[keyPath: a.key]
        case .mail(let id): mail?.account(id)?.botIds.contains(bot.id) ?? false
        case .calendars(let id): calendarAccounts?.account(id)?.botIds.contains(bot.id) ?? false
        case .apple(let kind): apple?.kinds(of: bot.id).contains(kind) ?? false
        case .connection(let id): connections.first { $0.id == id }.map { AccessRule.connection($0, bot) } ?? false
        case .secret(let id): secrets.first { $0.id == id }.map { AccessRule.secret($0, bot) } ?? false
        }
    }

    public func bots(with item: AccessItem) -> [Bot] { bots.filter { allows(item, $0) } }

    /// Open to every bot, also the ones that come later.
    public func isForAll(_ item: AccessItem) -> Bool {
        switch item {
        case .connection(let id): connections.first { $0.id == id }.map { $0.botIds == nil } ?? false
        case .secret(let id): secrets.first { $0.id == id }.map { $0.botIds == nil } ?? false
        case .ability, .mail, .calendars, .apple: false
        }
    }

    public enum Share: Sendable { case all, some, none }

    /// How many of the bots of today may use a thing.
    public func share(of item: AccessItem) -> Share {
        let n = bots(with: item).count
        return n == 0 && !isForAll(item) ? .none : n == bots.count ? .all : .some
    }

    /// Lets one bot use a thing, or takes it away. `bot` nil: all bots at once,
    /// for connections and secrets also the ones that come later.
    public func setAccess(_ item: AccessItem, bot: Bot?, on: Bool) async throws {
        try await afterOtherAccess { [self] in try await changeAccess(item, bot: bot, on: on) }
    }

    /// One change after the other: each sends a whole list, so two quick
    /// clicks would undo each other.
    func afterOtherAccess(_ change: @escaping @MainActor () async throws -> Void) async throws {
        let before = accessChange
        let mine = Task {
            _ = try? await before?.value
            try await change()
        }
        accessChange = mine
        try await mine.value
    }

    private func changeAccess(_ item: AccessItem, bot: Bot?, on: Bool) async throws {
        switch item {
        case .ability(let a):
            for bot in bot.map({ [$0] }) ?? bots where self.bot(bot.id).map({ $0.permissions[keyPath: a.key] != on }) == true {
                guard var p = self.bot(bot.id)?.permissions else { continue }
                if a == .network { p.useInternet(on) } else { p[keyPath: a.key] = on }
                _ = try await updateBot(bot.id, BotPatch(permissions: p))
            }
        case .mail(let id):
            if let bot { try await setMailAccount(id, bot: bot.id, on: on) } else { try await updateMailAccount(id, MailAccountInput(botIds: on ? bots.map(\.id) : [])) }
        case .calendars(let id):
            if let bot { try await setCalendarAccount(id, bot: bot.id, on: on) } else { try await updateCalendarAccount(id, CalendarAccountInput(botIds: on ? bots.map(\.id) : [])) }
        case .apple(let kind):
            for bot in bot.map({ [$0] }) ?? bots {
                let now = apple?.kinds(of: bot.id) ?? []
                guard now.contains(kind) != on else { continue }
                try await setAppleKinds(on ? now.union([kind]) : now.subtracting([kind]), bot: bot.id)
            }
        case .connection(let id): try await setListAccess(.connection, id, bot: bot, on: on)
        case .secret(let id): try await setListAccess(.secret, id, bot: bot, on: on)
        }
    }

    private func setListAccess(_ kind: AccessInput.Kind, _ id: String, bot: Bot?, on: Bool) async throws {
        takeAccess(try await api.setAccess(AccessInput(kind: kind, id: id, botId: bot?.id, on: on)))
    }
}
