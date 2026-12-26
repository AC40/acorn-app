import AcornKit
import AcornUI
import AppIntents
import CoreSpotlight

/// A bot or a group, for Siri, Shortcuts, Spotlight and the widget.
nonisolated struct BotEntity: IndexedEntity {
    static let typeDisplayRepresentation = TypeDisplayRepresentation(name: "Bot", numericFormat: "\(placeholder: .int) bots")
    static let defaultQuery = BotQuery()

    var id: String
    var name: String
    var role: String
    var handle: String
    var isGroup: Bool

    init(_ c: GlanceChat) {
        id = c.id
        name = c.name
        role = c.role
        handle = c.handle
        isGroup = c.isGroup
    }

    /// The app lock hides names, but a saved shortcut must keep its bot.
    init(hidden id: String) {
        self.id = id
        name = String(localized: "Bot")
        role = String(localized: "Open Acorn to see its name")
        handle = ""
        isGroup = false
    }

    var displayRepresentation: DisplayRepresentation {
        DisplayRepresentation(title: "\(name)", subtitle: role.isEmpty ? nil : "\(role)", image: .init(systemName: isGroup ? "person.2.fill" : "bubble.left.fill"),
                              synonyms: handle.isEmpty ? [] : ["\(handle)"])
    }

    var attributeSet: CSSearchableItemAttributeSet {
        let a = CSSearchableItemAttributeSet(contentType: .content)
        a.displayName = name
        a.contentDescription = role.isEmpty ? (isGroup ? String(localized: "Acorn group") : String(localized: "Acorn bot")) : role
        a.keywords = ["Acorn", String(localized: "bot"), handle].filter { !$0.isEmpty }
        return a
    }
}

nonisolated struct BotQuery: EntityStringQuery, EnumerableEntityQuery {
    func entities(for ids: [String]) async throws -> [BotEntity] {
        guard !IntentWorld.hidesNames else { return ids.map(BotEntity.init(hidden:)) }
        let chats = (try? await IntentWorld.chats()) ?? []
        return ids.compactMap { id in chats.first { $0.id == id }.map(BotEntity.init) }
    }

    func entities(matching text: String) async throws -> [BotEntity] {
        let chats = try await IntentWorld.chats()
        // Siri may add a word or leave the capitals out.
        let hits = chats.filter { $0.name.localizedStandardContains(text) || $0.handle.localizedStandardContains(text) || text.localizedStandardContains($0.name) }
        return hits.map(BotEntity.init)
    }

    func suggestedEntities() async throws -> [BotEntity] { try await IntentWorld.chats().filter { !$0.away }.map(BotEntity.init) }
    func allEntities() async throws -> [BotEntity] { try await IntentWorld.chats().map(BotEntity.init) }
}

/// Bots only: a group answers with several voices.
nonisolated struct SingleBots: DynamicOptionsProvider {
    func results() async throws -> [BotEntity] { try await IntentWorld.chats().filter { !$0.isGroup && !$0.away }.map(BotEntity.init) }
}

nonisolated struct RoutineEntity: IndexedEntity {
    static let typeDisplayRepresentation = TypeDisplayRepresentation(name: "Routine", numericFormat: "\(placeholder: .int) routines")
    static let defaultQuery = RoutineQuery()

    var id: String
    var name: String
    var bot: String
    var schedule: String

    init(_ r: GlanceRoutine) {
        id = r.id
        name = r.name
        bot = r.botName
        schedule = r.schedule
    }

    init(hidden id: String) {
        self.id = id
        name = String(localized: "Routine")
        bot = ""
        schedule = String(localized: "Open Acorn to see its name")
    }

    private var note: String { [bot, schedule].filter { !$0.isEmpty }.joined(separator: " · ") }

    var displayRepresentation: DisplayRepresentation {
        DisplayRepresentation(title: "\(name)", subtitle: note.isEmpty ? nil : "\(note)", image: .init(systemName: "clock.arrow.circlepath"))
    }

    var attributeSet: CSSearchableItemAttributeSet {
        let a = CSSearchableItemAttributeSet(contentType: .content)
        a.displayName = name
        a.contentDescription = note.isEmpty ? String(localized: "Acorn routine") : note
        a.keywords = ["Acorn", String(localized: "routine")]
        return a
    }
}

nonisolated struct RoutineQuery: EntityStringQuery, EnumerableEntityQuery {
    func entities(for ids: [String]) async throws -> [RoutineEntity] {
        guard !IntentWorld.hidesNames else { return ids.map(RoutineEntity.init(hidden:)) }
        let all = (try? await IntentWorld.routines()) ?? []
        return ids.compactMap { id in all.first { $0.id == id }.map(RoutineEntity.init) }
    }

    func entities(matching text: String) async throws -> [RoutineEntity] {
        try await IntentWorld.routines().filter { $0.name.localizedStandardContains(text) || text.localizedStandardContains($0.name) }.map(RoutineEntity.init)
    }

    func suggestedEntities() async throws -> [RoutineEntity] { try await IntentWorld.routines().filter(\.isOn).map(RoutineEntity.init) }
    func allEntities() async throws -> [RoutineEntity] { try await IntentWorld.routines().map(RoutineEntity.init) }
}

/// What an intent says when it cannot do its work. Siri reads it aloud.
nonisolated enum IntentProblem: Error, CustomLocalizedStringResourceConvertible {
    case notConnected, locked, botGone, routineGone, said(String)

    var localizedStringResource: LocalizedStringResource {
        switch self {
        case .notConnected: "Acorn is not connected to a server. Open Acorn and pair it first."
        case .locked: "Acorn is locked. Unlock it first."
        case .botGone: "This bot is no longer in Acorn. Choose another one."
        case .routineGone: "This routine is no longer in Acorn. Choose another one."
        case .said(let text): "\(text)"
        }
    }

    init(_ error: any Error) {
        if let e = error as? IntentProblem { self = e; return }
        let e = AcornError.from(error)
        // Siri would read the marks of `code` aloud.
        self = .said([e.message, e.hint].compactMap { $0 }.joined(separator: " ").replacingOccurrences(of: "`", with: ""))
    }
}

/// The server and the names, for the app as well as for the widget's process.
nonisolated enum IntentWorld {
    static var space: SharedSpace { .current }

    /// The lock hides names while Acorn is locked.
    static var hidesNames: Bool { space.settings.lock.hidesOutside && space.isLocked }

    /// The sign-in: the shared copy, or the app's own in a build without extensions.
    static func account() throws -> ServerAccount {
        let shared = try? SharedAccount.active(in: space, credentials: SharedCredentialStore.current)
        guard let a = try? shared ?? SharedAccount.active(in: space, credentials: isExtension ? nil : KeychainCredentialStore()) else { throw IntentProblem.notConnected }
        return a
    }

    private static var isExtension: Bool { Bundle.main.bundlePath.hasSuffix(".appex") }

    static func service() throws -> BotService { BotService(account: try account()) }

    /// From the server; the names of the last time when it does not answer.
    static func chats() async throws -> [GlanceChat] {
        guard !hidesNames else { throw IntentProblem.locked }
        let account = try account()
        do { return try await GlanceLoader.fetch(account, transport: URLSessionTransport.brief).chats } catch {
            if let saved: ShareChats = space.read(.chats), saved.accountId == account.id, !saved.chats.isEmpty { return saved.chats }
            throw IntentProblem(error)
        }
    }

    static func routines() async throws -> [GlanceRoutine] {
        guard !hidesNames else { throw IntentProblem.locked }
        let account = try account()
        do { return try await GlanceLoader.fetch(account, transport: URLSessionTransport.brief).routines } catch {
            if let saved: Glance = space.read(.glance), saved.accountId == account.id { return saved.routines }
            throw IntentProblem(error)
        }
    }

    static func chat(_ e: BotEntity) async throws -> GlanceChat {
        guard let c = try await chats().first(where: { $0.id == e.id }) else { throw IntentProblem.botGone }
        return c
    }
}
