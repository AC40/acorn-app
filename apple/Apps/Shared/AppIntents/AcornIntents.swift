import AcornKit
import AcornUI
import AppIntents
import CoreSpotlight
import os

/// The app behind the intents. They run in the app's own process.
@MainActor
enum IntentApp {
    static weak var model: AppModel? {
        didSet { ControlDoor.open = take }
    }

    private static func take(_ request: ControlRequest) {
        #if os(macOS)
        MacAppDelegate.open([])
        #endif
        // The app may wait for Face ID, longer than an intent may run.
        Task { await model?.take(request) }
    }

    /// Shows a link in the app, with its window in front.
    static func open(_ link: DeepLink) {
        #if os(macOS)
        MacAppDelegate.open([link.url])
        #else
        model?.handle(url: link.url)
        #endif
    }
}

extension AppIntent {
    /// With the app lock on, nothing is asked, sent or read before the user
    /// unlocked Acorn: the intent opens it and waits there.
    @MainActor func unlockFirst() async throws {
        guard let lock = IntentApp.model?.system?.lock else {
            if IntentWorld.space.isLocked { throw IntentProblem.locked }
            return
        }
        // The app may have been started just for this intent.
        guard lock.isLocked || IntentWorld.space.isLocked else { return }
        guard systemContext.currentMode.canContinueInForeground else { throw IntentProblem.locked }
        try await continueInForeground("Unlock Acorn to go on.", alwaysConfirm: false)
        guard await lock.waitUntilUnlocked() else { throw IntentProblem.locked }
    }

    /// Opens Acorn when the system lets the intent do that.
    @MainActor func show(_ link: DeepLink) async -> Bool {
        guard systemContext.currentMode.canContinueInForeground, (try? await continueInForeground(alwaysConfirm: false)) != nil else { return false }
        IntentApp.open(link)
        return true
    }
}

struct AskBotIntent: AppIntent {
    static let title: LocalizedStringResource = "Ask Bot"
    static let description = IntentDescription("Asks a bot and gives you its answer. If the bot needs longer, the answer comes in Acorn.", categoryName: "Bots", searchKeywords: ["question", "answer", "chat"], resultValueName: "Answer")
    static let authenticationPolicy = IntentAuthenticationPolicy.requiresAuthentication
    static let supportedModes: IntentModes = [.background, .foreground(.dynamic)]

    @Parameter(title: "Bot", requestValueDialog: "Which bot?", optionsProvider: SingleBots()) var bot: BotEntity
    @Parameter(title: "Question", inputOptions: String.IntentInputOptions(multiline: true), requestValueDialog: "What do you want to ask?") var question: String

    static var parameterSummary: some ParameterSummary { Summary("Ask \(\.$bot) \(\.$question)") }

    @MainActor func perform() async throws -> some IntentResult & ReturnsValue<String> & ProvidesDialog {
        try await unlockFirst()
        let text = question.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { throw $question.needsValueError("What do you want to ask?") }
        do {
            let chat = try await IntentWorld.chat(bot)
            guard !chat.isGroup else { throw IntentProblem.said(String(localized: "A group answers in Acorn. Ask one bot, or use Send Message.")) }
            switch try await IntentWorld.service().ask(text, chat: chat) {
            case .answer(let answer, _):
                return .result(value: answer, dialog: "\(PlainText.fromMarkdown(answer))")
            case .done: return .result(value: "", dialog: "\(chat.name) is done.")
            case .working: return .result(value: "", dialog: "\(chat.name) is still working on it. You will find the answer in Acorn.")
            case .needsApproval(let id, _):
                // Only the app answers a request: it shows what the bot wants to do.
                _ = await show(.approval(id))
                return .result(value: "", dialog: "\(chat.name) needs your OK first. Answer the request in Acorn.")
            case .failed(let why): throw IntentProblem.said(why)
            }
        } catch { throw IntentProblem(error) }
    }
}

struct SendMessageIntent: AppIntent {
    static let title: LocalizedStringResource = "Send Message to Bot"
    static let description = IntentDescription("Sends a message to a bot or a group. The answer comes in Acorn.", categoryName: "Bots", searchKeywords: ["tell", "write", "note"])
    static let authenticationPolicy = IntentAuthenticationPolicy.requiresAuthentication
    static let supportedModes: IntentModes = [.background, .foreground(.dynamic)]

    @Parameter(title: "Bot", requestValueDialog: "To which bot?") var bot: BotEntity
    @Parameter(title: "Message", inputOptions: String.IntentInputOptions(multiline: true), requestValueDialog: "What do you want to say?") var message: String

    static var parameterSummary: some ParameterSummary { Summary("Send \(\.$message) to \(\.$bot)") }

    @MainActor func perform() async throws -> some IntentResult & ProvidesDialog {
        try await unlockFirst()
        let text = message.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { throw $message.needsValueError("What do you want to say?") }
        do {
            let chat = try await IntentWorld.chat(bot)
            _ = try await IntentWorld.service().send(text, to: chat)
            return .result(dialog: "Sent to \(chat.name).")
        } catch { throw IntentProblem(error) }
    }
}

struct RunRoutineIntent: AppIntent {
    static let title: LocalizedStringResource = "Run Routine"
    static let description = IntentDescription("Starts a routine now. Its result comes in Acorn.", categoryName: "Routines", searchKeywords: ["start", "automation"])
    static let authenticationPolicy = IntentAuthenticationPolicy.requiresAuthentication
    static let supportedModes: IntentModes = [.background, .foreground(.dynamic)]

    @Parameter(title: "Routine", requestValueDialog: "Which routine?") var routine: RoutineEntity

    static var parameterSummary: some ParameterSummary { Summary("Run \(\.$routine)") }

    @MainActor func perform() async throws -> some IntentResult & ProvidesDialog {
        try await unlockFirst()
        do {
            guard let r = try await IntentWorld.routines().first(where: { $0.id == routine.id }) else { throw IntentProblem.routineGone }
            try await IntentWorld.service().run(routine: r.id)
            return .result(dialog: r.botName.isEmpty ? "“\(r.name)” started." : "\(r.botName) started “\(r.name)”.")
        } catch { throw IntentProblem(error) }
    }
}

struct OpenBotIntent: OpenIntent {
    static let title: LocalizedStringResource = "Open Bot"
    static let description = IntentDescription("Opens the chat with a bot or a group.", categoryName: "Bots")
    static let supportedModes: IntentModes = .foreground

    @Parameter(title: "Bot", requestValueDialog: "Which bot?") var target: BotEntity

    static var parameterSummary: some ParameterSummary { Summary("Open \(\.$target)") }

    @MainActor func perform() async throws -> some IntentResult {
        // Opening needs no unlocking: Acorn's own lock screen is over it.
        guard let model = IntentApp.model, let store = model.realStore else { throw IntentProblem.notConnected }
        if store.chat(target.id) == nil { await store.refreshAll() }
        guard let chat = store.chat(target.id) else { throw IntentProblem.botGone }
        if case .group = chat { IntentApp.open(.group(chat.id)) } else { IntentApp.open(.bot(chat.id)) }
        return .result()
    }
}

struct OpenRoutineIntent: OpenIntent {
    static let title: LocalizedStringResource = "Open Routine"
    static let description = IntentDescription("Opens a routine in Acorn.", categoryName: "Routines")
    static let supportedModes: IntentModes = .foreground

    @Parameter(title: "Routine", requestValueDialog: "Which routine?") var target: RoutineEntity

    static var parameterSummary: some ParameterSummary { Summary("Open \(\.$target)") }

    @MainActor func perform() async throws -> some IntentResult {
        IntentApp.open(.routine(target.id))
        return .result()
    }
}

nonisolated struct AcornShortcuts: AppShortcutsProvider {
    static let shortcutTileColor = ShortcutTileColor.orange

    static var appShortcuts: [AppShortcut] {
        AppShortcut(intent: AskBotIntent(), phrases: ["Ask \(\.$bot) in \(.applicationName)", "Ask \(.applicationName)", "Ask a bot in \(.applicationName)"],
                    shortTitle: "Ask a Bot", systemImageName: "questionmark.bubble")
        AppShortcut(intent: SendMessageIntent(), phrases: ["Send a message to \(\.$bot) in \(.applicationName)", "Tell \(\.$bot) in \(.applicationName)", "Send a message with \(.applicationName)"],
                    shortTitle: "Send a Message", systemImageName: "paperplane")
        AppShortcut(intent: RunRoutineIntent(), phrases: ["Run \(\.$routine) in \(.applicationName)", "Run a routine in \(.applicationName)", "Start \(\.$routine) with \(.applicationName)"],
                    shortTitle: "Run a Routine", systemImageName: "clock.arrow.circlepath")
        AppShortcut(intent: OpenBotIntent(), phrases: ["Open \(\.$target) in \(.applicationName)", "Show \(\.$target) in \(.applicationName)", "Open a bot in \(.applicationName)"],
                    shortTitle: "Open a Bot", systemImageName: "bubble.left")
    }
}

/// Bots and routines in Spotlight.
@MainActor
enum SpotlightIndex {
    /// What Spotlight surely holds. Nil: not known, so the next update writes all.
    private static var indexed: Set<String>?
    private static var work: Task<Void, Never>?

    /// Nil takes everything away (signed out, or the lock hides content).
    static func update(_ g: Glance?) {
        let bots = (g?.chats ?? []).map(BotEntity.init), routines = (g?.routines ?? []).map(RoutineEntity.init)
        let now = Set(bots.map { "\($0.id)|\($0.name)|\($0.role)" } + routines.map { "\($0.id)|\($0.name)|\($0.bot)|\($0.schedule)" })
        let before = work
        work = Task {
            await before?.value
            guard now != indexed else { return }
            indexed = nil
            let index = CSSearchableIndex.default()
            do {
                // Names that changed or went away must not stay.
                try await index.deleteAppEntities(ofType: BotEntity.self)
                try await index.deleteAppEntities(ofType: RoutineEntity.self)
                if !bots.isEmpty { try await index.indexAppEntities(bots) }
                if !routines.isEmpty { try await index.indexAppEntities(routines) }
                indexed = now
            } catch {
                Logger(subsystem: "app.acorn", category: "spotlight").error("The index could not be updated: \(error)") // stays English
            }
            AcornShortcuts.updateAppShortcutParameters()
        }
    }
}
