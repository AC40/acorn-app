import AcornKit
import AcornUI
import AppIntents

// What the controls do (Control Center, Lock Screen, Action button). The
// system opens the app only when it finds the intent in the app and in the
// widgets, so these are in both. They run in the app. Only one `OpenIntent`
// may open a bot (`OpenBotIntent`), so the two for bots are plain intents
// that run in the foreground. A control has its own two, with the bare id: the
// system looks up a `BotEntity` again before it runs an intent, and does
// nothing when there is no bot chosen or it cannot ask the server.

/// The app's side. Nil in the widgets' process, where no control ever runs.
@MainActor enum ControlDoor {
    static var open: (@MainActor (ControlRequest) -> Void)?
}

struct TalkToBotIntent: AppIntent {
    static let title: LocalizedStringResource = "Talk to Bot"
    static let description = IntentDescription("Calls a bot.", categoryName: "Bots", searchKeywords: ["call", "voice", "speak"])
    static let supportedModes: IntentModes = .foreground
    static let authenticationPolicy = IntentAuthenticationPolicy.requiresAuthentication

    @Parameter(title: "Bot", requestValueDialog: "Which bot?", optionsProvider: SingleBots()) var target: BotEntity

    static var parameterSummary: some ParameterSummary { Summary("Talk to \(\.$target)") }

    init() {}
    init(_ bot: BotEntity) { target = bot }

    @MainActor func perform() async throws -> some IntentResult {
        ControlDoor.open?(.talk(bot: target.id))
        return .result()
    }
}

struct WriteToBotIntent: AppIntent {
    static let title: LocalizedStringResource = "Write to Bot"
    static let description = IntentDescription("Opens the chat with a bot, ready to type.", categoryName: "Bots", searchKeywords: ["ask", "message", "chat"])
    static let supportedModes: IntentModes = .foreground
    static let authenticationPolicy = IntentAuthenticationPolicy.requiresAuthentication

    @Parameter(title: "Bot", requestValueDialog: "Which bot?", optionsProvider: SingleBots()) var target: BotEntity

    static var parameterSummary: some ParameterSummary { Summary("Write to \(\.$target)") }

    init() {}
    init(_ bot: BotEntity) { target = bot }

    @MainActor func perform() async throws -> some IntentResult {
        ControlDoor.open?(.ask(bot: target.id))
        return .result()
    }
}

struct TalkControlIntent: AppIntent {
    static let title: LocalizedStringResource = "Talk to a Bot"
    static let isDiscoverable = false
    static let supportedModes: IntentModes = .foreground
    static let authenticationPolicy = IntentAuthenticationPolicy.requiresAuthentication

    /// Empty: the bot that was active last.
    @Parameter(title: "Bot", default: "") var bot: String

    init() {}
    init(bot: String) { self.bot = bot }

    @MainActor func perform() async throws -> some IntentResult {
        ControlDoor.open?(.talk(bot: bot))
        return .result()
    }
}

struct AskControlIntent: AppIntent {
    static let title: LocalizedStringResource = "Ask a Bot"
    static let isDiscoverable = false
    static let supportedModes: IntentModes = .foreground
    static let authenticationPolicy = IntentAuthenticationPolicy.requiresAuthentication

    /// Empty: the bot that was active last.
    @Parameter(title: "Bot", default: "") var bot: String

    init() {}
    init(bot: String) { self.bot = bot }

    @MainActor func perform() async throws -> some IntentResult {
        ControlDoor.open?(.ask(bot: bot))
        return .result()
    }
}

/// `OpenIntent` needs something to open.
enum RecordingPlace: String, AppEnum {
    case talk
    static let typeDisplayRepresentation: TypeDisplayRepresentation = "Recording"
    static let caseDisplayRepresentations: [RecordingPlace: DisplayRepresentation] = [.talk: "Talk"]
}

struct RecordTalkIntent: OpenIntent {
    static let title: LocalizedStringResource = "Record a Talk"
    static let description = IntentDescription("Opens Acorn, ready to record a talk or a call.", categoryName: "Meetings", searchKeywords: ["meeting", "microphone", "notes"])
    static let supportedModes: IntentModes = .foreground
    static let authenticationPolicy = IntentAuthenticationPolicy.requiresAuthentication

    @Parameter(title: "Recording", default: .talk) var target: RecordingPlace

    static var parameterSummary: some ParameterSummary { Summary("Record a talk") }

    @MainActor func perform() async throws -> some IntentResult {
        ControlDoor.open?(.record)
        return .result()
    }
}

/// Which bot a control is for.
struct ControlBotIntent: ControlConfigurationIntent {
    static let title: LocalizedStringResource = "Choose Bot"
    static let description = IntentDescription("The bot this control is for.")
    static let isDiscoverable = false

    @Parameter(title: "Bot", optionsProvider: SingleBots()) var bot: BotEntity?
}
