import AcornKit
import Foundation

/// What a failed turn needs: the words over it, and the buttons that help
/// against its cause. `TurnErrorCard` draws it.
struct RecoveryPlan {
    enum Step: Hashable { case signIn, key, install, raise, fallback, brain, goOn }

    var recovery: Recovery
    /// What the program or the server said.
    var message: String
    /// The server's hint.
    var hint: String?
    var botName: String?
    /// The brain the bot has now, when it is not the one that failed.
    var newBrain: String?
    /// The agent or the provider that failed, once their lists are here.
    var agent: AgentInfo?
    var provider: ProviderInfo?
    /// The fallback the spending limit offers.
    var fallback: String?
    /// The spending limit stops the bot no longer.
    var maySpend = false
    /// This device may change keys, brains and limits.
    var maySetUp = true
    var now = Date()

    var name: String { botName ?? String(localized: "The bot") }
    /// Inside a sentence.
    var midName: String { botName?.isolated ?? String(localized: "the bot") }

    /// The cause is gone: signed in, installed or allowed to spend more since.
    private var isFixed: Bool {
        switch recovery.cause {
        case .signedOut: agent?.auth == .ok
        case .notInstalled: agent?.ready == true
        case .spending: maySpend
        default: false
        }
    }

    /// The limit has not started again yet.
    private var tooEarly: Bool { recovery.cause == .limit && newBrain == nil && (recovery.resetsAt.map { $0 > now } ?? false) }

    /// Part of the work is there: it goes on, it does not start again.
    var goesOn: Bool { recovery.cause == .interrupted || recovery.ran > 0 || !recovery.unclear.isEmpty }

    /// The work can wait for the limit and then go on by itself.
    var canWaitForLimit: Bool { recovery.cause == .limit && recovery.canRetry && recovery.resetsAt != nil && newBrain == nil }

    /// What helps first, then the rest.
    var steps: [Step] {
        let list: [Step] = if newBrain != nil || isFixed {
            [.goOn, .brain]
        } else {
            switch recovery.cause {
            case .signedOut: [recovery.source.isAgent ? .signIn : .key, .brain, .goOn]
            case .key: [.key, .brain, .goOn]
            case .notInstalled: [.install, .brain]
            case .model, .limit: [.brain, .goOn]
            case .spending: [.raise, recovery.spending?.fallback == nil ? .brain : .fallback, .goOn]
            case .down, .unknown: [.goOn, .brain]
            case .interrupted: [.goOn]
            }
        }
        return list.filter { $0 == .goOn ? recovery.canRetry : maySetUp }
    }

    func title(_ step: Step) -> String {
        switch step {
        case .signIn: String(localized: "Sign In…")
        case .key: provider?.configured == false ? String(localized: "Add Key…") : String(localized: "Change Key…")
        case .install: agent?.installing == true ? String(localized: "Installing…") : String(localized: "Install \(recovery.source.name)")
        case .raise: String(localized: "Raise Limit…")
        case .fallback: String(localized: "Use \(fallback ?? String(localized: "Fallback"))")
        case .brain: recovery.cause == .model ? String(localized: "Choose Another Model…") : String(localized: "Change Brain…")
        case .goOn: tooEarly ? String(localized: "Try Now") : goesOn ? String(localized: "Continue") : String(localized: "Try Again")
        }
    }

    func help(_ step: Step) -> String {
        switch step {
        case .goOn where goesOn: String(localized: "\(name) goes on where it stopped. What is done is not done again.")
        case .goOn: String(localized: "\(name) answers your message now")
        case .fallback: String(localized: "\(name) goes on with it until the month ends or you raise the limit. It costs nothing extra.")
        default: ""
        }
    }

    /// Plain words over what a program answered.
    var headline: String {
        guard message.isRawError else { return message }
        let source = recovery.source.name.isEmpty ? String(localized: "The brain") : recovery.source.name
        return switch recovery.cause {
        case .signedOut: String(localized: "\(source) is signed out.")
        case .key: String(localized: "\(source) did not accept the key.")
        case .limit: String(localized: "\(source) has reached its limit.")
        case .notInstalled: String(localized: "\(source) is not installed.")
        case .interrupted: String(localized: "This was interrupted.")
        default: String(localized: "\(source) answered with an error.")
        }
    }

    /// What to do, or what the brain said about it.
    var advice: String? {
        if let newBrain { return String(localized: "\(name) now runs on \(newBrain).") }
        switch recovery.cause {
        case .signedOut: return isFixed ? String(localized: "\(recovery.source.name) is signed in again.") : String(localized: "Sign in, then \(midName) can go on with this.")
        case .key: return provider?.configured == false ? String(localized: "Add a key, then \(midName) can go on with this.") : String(localized: "Check the key, then \(midName) can go on with this.")
        case .notInstalled: return isFixed ? String(localized: "\(recovery.source.name) is ready.") : nil
        case .limit:
            guard recovery.resetsAt == nil else { return nil }
            return recovery.source.isAgent ? String(localized: "\(recovery.source.name) does not say when it starts again. Try later, or change the brain.") : hintWithoutNote
        case .spending: return isFixed ? String(localized: "The limit is higher now.") : hintWithoutNote
        case .interrupted: return nil
        default: return hintWithoutNote
        }
    }

    /// The note has a line of its own on the card.
    private var hintWithoutNote: String? {
        guard var text = hint else { return nil }
        if let note = recovery.note, text.hasPrefix(note) { text = text.dropFirst(note.count).trimmingCharacters(in: .whitespaces) }
        return text.isEmpty ? nil : text
    }
}
