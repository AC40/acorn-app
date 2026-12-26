import SwiftUI

// What bots may use, and how each thing is right now: words and rules, no views.

extension BotAbility {
    var title: String {
        switch self {
        case .shell: String(localized: "Run commands")
        case .network: String(localized: "Use the internet")
        case .messageBots: String(localized: "Talk to other bots")
        case .manageBots: String(localized: "Manage bots")
        case .computer: String(localized: "Use your Mac")
        }
    }

    var detail: String {
        switch self {
        case .shell: String(localized: "In its own folder on the server.")
        case .network: String(localized: "Read web pages. With “Run commands” on, commands can reach the internet too.")
        case .messageBots: String(localized: "Send and answer messages between bots.")
        case .manageBots: String(localized: "Create, change and delete other bots.")
        case .computer: String(localized: "See the screen, click and type. It always asks first.")
        }
    }

    var symbol: String {
        switch self {
        case .shell: "terminal"
        case .network: "globe"
        case .messageBots: "bubble.left.and.bubble.right"
        case .manageBots: "person.2.badge.gearshape"
        case .computer: "desktopcomputer"
        }
    }
}

/// The groups that things a bot can use are shown in, everywhere the same.
enum AccessGroup: String, CaseIterable, Identifiable {
    case abilities, services, mail, calendars, apple, secrets
    var id: String { rawValue }

    var title: String {
        switch self {
        case .abilities: String(localized: "Abilities")
        case .services: String(localized: "Services")
        case .mail: String(localized: "Mail accounts")
        case .calendars: String(localized: "Calendars")
        case .apple: String(localized: "Apple apps")
        case .secrets: String(localized: "Secrets")
        }
    }

    @MainActor func items(_ store: AcornStore) -> [AccessItem] {
        switch self {
        case .abilities: BotAbility.allCases.map(AccessItem.ability)
        case .services: store.connections.map { .connection($0.id) }
        case .mail: (store.mail?.accounts ?? []).map { .mail($0.id) }
        case .calendars: (store.calendarAccounts?.accounts ?? []).map { .calendars($0.id) }
        // Only what some device offers, or what a bot has already.
        case .apple: AppleKind.allCases.filter { k in store.apple?.devices.contains { $0[k].on } == true || !store.bots(with: .apple(k)).isEmpty }.map(AccessItem.apple)
        case .secrets: store.secrets.map { .secret($0.id) }
        }
    }
}

/// How a thing is right now.
struct AccessState: Equatable {
    enum Level { case works, waits, broken, off }
    var level: Level
    var text: String
    var color: Color {
        switch level {
        case .works: AcornColor.moss
        case .waits: AcornColor.amber
        case .broken: AcornColor.rust
        case .off: AcornColor.inkTertiary
        }
    }
}

extension AcornStore {
    func title(of item: AccessItem) -> String {
        switch item {
        case .ability(let a): a.title
        case .mail(let id): mail?.account(id)?.title ?? String(localized: "Mail account")
        case .calendars(let id): calendarAccounts?.account(id)?.name ?? String(localized: "Calendar account")
        // Beside "Mail accounts", "Mail" alone would be unclear.
        case .apple(let k): k == .mail ? String(localized: "Mail app") : AppleKindInfo.of(k).title
        case .connection(let id): connections.first { $0.id == id }?.name ?? String(localized: "Connection")
        case .secret(let id): secrets.first { $0.id == id }?.name ?? String(localized: "Secret")
        }
    }

    /// What tells two services or accounts with the same name apart: the
    /// account of one, the address of the other. nil when the name is enough.
    func distinction(of item: AccessItem) -> String? {
        switch item {
        case .connection(let id):
            guard let c = connections.first(where: { $0.id == id }) else { return nil }
            let twins = connections.filter { $0.name == c.name }.sorted { $0.id < $1.id }
            guard twins.count > 1 else { return nil }
            func address(_ c: Connection) -> String { c.url.flatMap { URL(string: $0) }.map { ($0.host() ?? "") + ($0.path() == "/" ? "" : $0.path()) } ?? ([c.command ?? ""] + (c.args ?? [])).joined(separator: " ") }
            let own = address(c)
            if !own.isEmpty, twins.count(where: { address($0) == own }) == 1 { return own }
            return twins.firstIndex { $0.id == id }.map { String(localized: "No. \($0 + 1)") }
        case .mail(let id):
            guard let a = mail?.account(id), let all = mail?.accounts, all.count(where: { $0.title == a.title }) > 1, a.address != a.title else { return nil }
            return a.address
        default: return nil
        }
    }

    func state(of item: AccessItem) -> AccessState {
        switch item {
        case .ability(.computer):
            let macs = devices.filter { $0.computer?.enabled == true }
            guard !macs.isEmpty else { return .init(level: .off, text: String(localized: "No Mac allows it yet")) }
            let ready = macs.filter(\.online)
            return ready.isEmpty ? .init(level: .waits, text: String(localized: "\(macs.map(\.name).allOf) not reachable now")) : .init(level: .works, text: String(localized: "On \(ready.map(\.name).allOf)"))
        case .ability(let a): return .init(level: .works, text: a.detail)
        case .mail(let id):
            guard let a = mail?.account(id) else { return .init(level: .off, text: "") }
            switch a.status.state {
            case .ok: return .init(level: .works, text: a.statusLine)
            case .connecting, .syncing, .offline: return .init(level: .waits, text: a.statusLine)
            case .signIn: return .init(level: .broken, text: a.statusLine)
            }
        case .calendars(let id):
            guard let a = calendarAccounts?.account(id) else { return .init(level: .off, text: "") }
            switch a.status.state {
            case .ok: return .init(level: .works, text: a.statusLine)
            case .unreachable: return .init(level: .waits, text: a.statusLine)
            case .signIn: return .init(level: .broken, text: a.statusLine)
            }
        case .apple(let k):
            let sharing = (apple?.devices ?? []).filter { $0[k].on }, works = sharing.filter { $0[k].works }
            if sharing.isEmpty { return .init(level: .off, text: String(localized: "No device shares it")) }
            if works.isEmpty { return .init(level: .broken, text: String(localized: "\(sharing.map(\.name).allOf) must allow it first")) }
            let ready = works.filter { $0.online && $0.awake }
            return ready.isEmpty ? .init(level: .waits, text: String(localized: "From \(works.map(\.name).allOf), not reachable now")) : .init(level: .works, text: String(localized: "From \(ready.map(\.name).allOf)"))
        case .connection(let id):
            guard let c = connections.first(where: { $0.id == id }) else { return .init(level: .off, text: "") }
            let tools = c.tools.isEmpty ? "" : c.tools.count == 1 ? " · " + String(localized: "1 tool") : " · " + String(localized: "\(c.tools.count) tools")
            switch c.status {
            case .ok: return .init(level: .works, text: c.status.label + tools)
            case .unknown: return .init(level: .waits, text: c.status.label + tools)
            case .needsAuth, .error: return .init(level: .broken, text: c.status.label)
            }
        case .secret(let id):
            let s = secrets.first { $0.id == id }
            return .init(level: .works, text: s.map { !$0.label.isEmpty && $0.label != $0.name ? $0.label : $0.valueHint } ?? "")
        }
    }

    /// All that the access pages show, read again.
    func refreshAccess() async {
        async let c: Void = refreshConnections()
        async let s: Void = refreshSecrets()
        async let a: Void = refreshApple()
        async let d: Void = refreshDevices()
        async let m: Void? = try? refreshMail()
        async let k: Void = refreshCalendars()
        _ = await (c, s, a, d, m, k)
    }
}

extension AccessItem {
    var isAbility: Bool { if case .ability = self { true } else { false } }
    var isSecret: Bool { if case .secret = self { true } else { false } }
}
