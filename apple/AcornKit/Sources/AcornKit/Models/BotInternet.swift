import Foundation

/// What a bot reaches on the internet.
public enum InternetAccess: String, OpenEnum, CaseIterable {
    public static let unknownValue = InternetAccess.before
    case all, sites, off
    /// A bot from before the choice existed: "Use the internet" is about its
    /// web tools only, not about its commands.
    case before = ""
}

extension BotPermissions {
    /// The switch "Use the internet". A bot with a list goes back to its list.
    mutating func useInternet(_ on: Bool) {
        network = on
        // nil: the server knows only the switch.
        if internet != nil { internet = !on ? .off : sites?.isEmpty == false ? .sites : .all }
    }

    /// The same bot with another choice. The list stays for later.
    public func with(internet choice: InternetAccess, sites list: [String]? = nil) -> BotPermissions {
        var p = self
        p.internet = choice
        p.network = choice != .off
        if let list { p.sites = list }
        return p
    }
}

/// `GET /api/bots/{id}/internet`: what the choice does on this server.
public struct BotInternetState: Codable, Hashable, Sendable {
    /// The list holds for the bot's commands too. Else `why` says what is missing.
    @Lenient public var commands: Bool
    public var why: String?
    /// Stay open for the bot's agent, whatever the list says.
    @Lenient public var brain: [String]
    /// false: Acorn does not know the addresses of this agent.
    @Lenient public var brainKnown: Bool
}

extension APIClient {
    public func botInternet(_ id: String) async throws -> BotInternetState { try await request(.get, "/api/bots/\(id)/internet") }
}

extension ApprovalRequest {
    /// The website this card is about. A yes puts it on the list of the bot,
    /// so it is not for one time.
    public var site: String? { kind == .site ? preview : nil }
}

extension AcornStore {
    /// Changes what a bot reaches: the choice, its list, or both. One after
    /// the other with the switches (`setAccess`), and on top of what the bot
    /// has then: a yes on a card adds to the list too.
    public func setInternet(_ choice: InternetAccess? = nil, adding: [String] = [], removing: String? = nil, bot id: String) async throws {
        let before = accessChange
        let change = Task {
            _ = try? await before?.value
            guard let now = bot(id)?.permissions, let mode = choice ?? now.internet else { return }
            // A server without the choice knows only the switch of the web tools. It would
            // open every website for a list, and leave the commands open for "Off".
            if now.internet == nil, mode == .sites || mode == .off && !now.network { throw AcornError.olderServer }
            let list = ((now.sites ?? []) + adding).filter { $0 != removing }
            _ = try await updateBot(id, BotPatch(permissions: now.with(internet: mode, sites: list)))
        }
        accessChange = change
        try await change.value
    }
}
