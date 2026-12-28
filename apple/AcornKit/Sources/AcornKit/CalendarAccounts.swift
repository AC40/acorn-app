import Foundation

public enum CalendarState: String, OpenEnum {
    case ok, signIn = "sign_in", unreachable
    public static let unknownValue = CalendarState.ok
}

public struct CalendarStatus: Codable, Hashable, Sendable {
    @Lenient public var state: CalendarState
    public var message: String?
    public var checkedAt: Date?
}

public struct RemoteCalendar: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    @Lenient public var name: String
    public var color: String?
    public var readOnly: Bool?
}

public struct CalendarAccount: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    @Lenient public var name: String
    @Lenient public var provider: String
    @Lenient public var server: String
    @Lenient public var user: String
    @Lenient public var botIds: [String]
    @Lenient public var defaultCalendar: String
    @Lenient public var calendars: [RemoteCalendar]
    public var status: CalendarStatus

    public var writable: [RemoteCalendar] { calendars.filter { $0.readOnly != true } }

    public var statusLine: String {
        switch status.state {
        case .ok: String(localized: "Connected · \(calendars.count == 1 ? String(localized: "1 calendar") : String(localized: "\(calendars.count) calendars"))")
        case .signIn: status.message ?? String(localized: "Enter a new password")
        case .unreachable: status.message ?? String(localized: "Server unreachable. Retrying automatically.")
        }
    }
}

public struct CalendarProvider: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    @Lenient public var name: String
    @Lenient public var server: String
    @Lenient public var userLabel: String
    public var passwordUrl: String?
    @Lenient public var steps: [String]
}

public struct CalendarOverview: Codable, Hashable, Sendable {
    @Lenient public var accounts: [CalendarAccount]
    @Lenient public var providers: [CalendarProvider]

    public func account(_ id: String?) -> CalendarAccount? { accounts.first { $0.id == id } }
}

public struct CalendarAccountInput: Codable, Hashable, Sendable {
    public var provider: String?
    public var server: String?
    public var user: String?
    public var password: String?
    public var name: String?
    public var botIds: [String]?
    public var defaultCalendar: String?

    public init(provider: String? = nil, server: String? = nil, user: String? = nil, password: String? = nil, name: String? = nil,
                botIds: [String]? = nil, defaultCalendar: String? = nil) {
        self.provider = provider
        self.server = server
        self.user = user
        self.password = password
        self.name = name
        self.botIds = botIds
        self.defaultCalendar = defaultCalendar
    }
}

extension APIClient {
    private static let serviceTimeout: TimeInterval = 90

    public func calendars() async throws -> CalendarOverview { try await request(.get, "/api/calendars") }

    public func addCalendarAccount(_ input: CalendarAccountInput) async throws -> CalendarAccount {
        try await request(.post, "/api/calendars/accounts", body: input, timeout: Self.serviceTimeout)
    }

    public func updateCalendarAccount(_ id: String, _ input: CalendarAccountInput) async throws -> CalendarAccount {
        try await request(.patch, "/api/calendars/accounts/\(Self.esc(id))", body: input, timeout: Self.serviceTimeout)
    }

    public func deleteCalendarAccount(_ id: String) async throws -> CalendarOverview {
        try await request(.delete, "/api/calendars/accounts/\(Self.esc(id))")
    }

    public func checkCalendarAccount(_ id: String) async throws -> CalendarAccount {
        try await request(.post, "/api/calendars/accounts/\(Self.esc(id))/check", body: Empty(), timeout: Self.serviceTimeout)
    }
}

extension AcornStore {
    public func refreshCalendars() async { await refresh({ try await self.api.calendars() }) { self.calendarAccounts = $0 } }

    public func loadCalendars() async throws { try await readList({ try await self.api.calendars() }) { self.calendarAccounts = $0 } }

    private func take(_ a: CalendarAccount) {
        guard var o = calendarAccounts else { return }
        if let i = o.accounts.firstIndex(where: { $0.id == a.id }) { o.accounts[i] = a } else { o.accounts.append(a) }
        calendarAccounts = o
    }

    public func addCalendarAccount(_ input: CalendarAccountInput) async throws { take(try await api.addCalendarAccount(input)) }

    public func updateCalendarAccount(_ id: String, _ input: CalendarAccountInput) async throws { take(try await api.updateCalendarAccount(id, input)) }

    public func deleteCalendarAccount(_ id: String) async throws { calendarAccounts = try await api.deleteCalendarAccount(id) }

    public func checkCalendarAccount(_ id: String) async throws { take(try await api.checkCalendarAccount(id)) }

    func setCalendarAccount(_ id: String, bot: String, on: Bool) async throws {
        guard let a = calendarAccounts?.account(id) else {
            throw AcornError(code: "not_found", message: String(localized: "Acorn doesn't have this calendar account."), hint: String(localized: "Open the calendar accounts again."))
        }
        try await updateCalendarAccount(id, CalendarAccountInput(botIds: a.botIds.filter { $0 != bot } + (on ? [bot] : [])))
    }
}
