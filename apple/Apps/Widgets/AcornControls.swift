import AcornKit
import AcornUI
import AppIntents
import SwiftUI
import WidgetKit

// The controls for Control Center, the Lock Screen and the Action button.
// The kinds must not change: the user's controls would disappear.

/// The chosen bot with its name of today; without a choice the one that was
/// active last.
struct ControlBotProvider: AppIntentControlValueProvider {
    func previewValue(configuration: ControlBotIntent) -> BotEntity? { configuration.bot }

    func currentValue(configuration: ControlBotIntent) async throws -> BotEntity? {
        // The app lock hides names, also in Control Center.
        if IntentWorld.space.settings.lock.hidesOutside { return configuration.bot.map { BotEntity(hidden: $0.id) } }
        guard let chats = try? await IntentWorld.chats() else { return configuration.bot }
        if let chosen = configuration.bot { return chats.first { $0.id == chosen.id }.map(BotEntity.init) ?? chosen }
        return chats.first { !$0.isGroup && !$0.away }.map(BotEntity.init)
    }
}

struct TalkControl: ControlWidget {
    var body: some ControlWidgetConfiguration {
        AppIntentControlConfiguration(kind: "app.acorn.control.talk", provider: ControlBotProvider()) { bot in
            ControlWidgetButton(action: TalkControlIntent(bot: bot?.id ?? "")) {
                Label(bot.map { String(localized: "Talk to \($0.name)") } ?? String(localized: "Talk to a Bot"), systemImage: "waveform")
                    .controlWidgetActionHint(bot.map { String(localized: "Talk to \($0.name)") } ?? String(localized: "Talk to a Bot"))
            }
        }
        .displayName("Talk to a Bot")
        .description("Calls the bot you choose.")
        .promptsForUserConfiguration()
    }
}

struct AskControl: ControlWidget {
    var body: some ControlWidgetConfiguration {
        AppIntentControlConfiguration(kind: "app.acorn.control.ask", provider: ControlBotProvider()) { bot in
            ControlWidgetButton(action: AskControlIntent(bot: bot?.id ?? "")) {
                Label(bot.map { String(localized: "Ask \($0.name)") } ?? String(localized: "Ask a Bot"), systemImage: "bubble.left.fill")
                    .controlWidgetActionHint(bot.map { String(localized: "Ask \($0.name)") } ?? String(localized: "Ask a Bot"))
            }
        }
        .displayName("Ask a Bot")
        .description("Opens the chat with the bot you choose, ready to type.")
        .promptsForUserConfiguration()
    }
}

struct RecordControl: ControlWidget {
    var body: some ControlWidgetConfiguration {
        StaticControlConfiguration(kind: "app.acorn.control.record") {
            ControlWidgetButton(action: RecordTalkIntent()) {
                Label("Record a Talk", systemImage: "record.circle")
                    .controlWidgetActionHint("Record a Talk")
            }
        }
        .displayName("Record a Talk")
        .description("Opens Acorn, ready to record.")
    }
}
