import AcornKit
import AcornUI
import AppIntents
import SwiftUI
import WidgetKit

struct ControlBotProvider: AppIntentControlValueProvider {
    func previewValue(configuration: ControlBotIntent) -> BotEntity? { configuration.bot }

    func currentValue(configuration: ControlBotIntent) async throws -> BotEntity? {
        let hidesNames = IntentWorld.space.settings.lock.hidesOutside
        switch await ControlBot.find(chosen: configuration.bot?.id, hidesNames: hidesNames, chats: { try await IntentWorld.chats() }) {
        case .nobody: return nil
        case .nameless(let id): return BotEntity(hidden: id)
        case .asChosen: return configuration.bot
        case .named(let chat): return BotEntity(chat)
        }
    }
}

struct TalkControl: ControlWidget {
    var body: some ControlWidgetConfiguration {
        AppIntentControlConfiguration(kind: ControlKind.talk.id, provider: ControlBotProvider()) { bot in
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
        AppIntentControlConfiguration(kind: ControlKind.ask.id, provider: ControlBotProvider()) { bot in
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
        StaticControlConfiguration(kind: ControlKind.record.id) {
            ControlWidgetButton(action: RecordTalkIntent()) {
                Label("Record a Talk", systemImage: "record.circle")
                    .controlWidgetActionHint("Record a Talk")
            }
        }
        .displayName("Record a Talk")
        .description("Opens Acorn, ready to record.")
    }
}
