import AppIntents

/// Which bot the bot widget shows.
struct ChooseBotIntent: WidgetConfigurationIntent {
    static let title: LocalizedStringResource = "Choose Bot"
    static let description = IntentDescription("The bot this widget shows.")

    @Parameter(title: "Bot") var bot: BotEntity?
}
