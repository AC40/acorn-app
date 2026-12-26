import AcornKit
import AcornUI
import AppIntents
import SwiftUI
import WidgetKit

@main
struct AcornWidgets: WidgetBundle {
    var body: some Widget {
        ApprovalsWidget()
        UnreadWidget()
        BotWidget()
        RoutinesWidget()
        TalkControl()
        AskControl()
        RecordControl()
        #if os(iOS)
        WorkActivityWidget()
        #endif
    }
}

struct AcornEntry: TimelineEntry {
    var date: Date
    var result: GlanceResult
    var chatId: String?
    var answer: WidgetAnswer?
}

/// Asks the server, and falls back to what the app saved.
enum GlanceTimeline {
    static func entries(chatId: String? = nil) async -> Timeline<AcornEntry> {
        let now = Date()
        let result = await GlanceLoader().load(now: now)
        AcornTheme.useShared()
        let answer = SharedSpace.current.read(.widgetAnswer, as: WidgetAnswer.self).flatMap { $0.isFresh(at: now) ? $0 : nil }
        var entries = [AcornEntry(date: now, result: result, chatId: chatId, answer: answer)]
        // A routine that ran, or a request that ran out, leaves by itself.
        var turns = (result.glance?.routines.compactMap(\.nextRunAt) ?? []) + (result.glance?.approvals.compactMap(\.expiresAt) ?? [])
        if let answer { turns.append(answer.at + WidgetAnswer.life) }
        for d in turns.sorted().filter({ $0 > now && $0 < now + 3600 }).prefix(5) { entries.append(AcornEntry(date: d + 1, result: result, chatId: chatId, answer: answer)) }
        // The app asks for a new timeline itself while it runs. This is for the rest of the time.
        let pause: TimeInterval = switch result { case .ready(_, isLive: true): 20 * 60; case .ready, .unreachable: 10 * 60; default: 60 * 60 }
        return Timeline(entries: entries, policy: .after(now + pause))
    }

    /// For the widget gallery: made-up bots, never the user's.
    static var sample: Glance {
        func face(_ i: Int) -> Avatar { Avatar(colors: AcornColor.blobPalettes[i], seed: 11 * i + 5) }
        let now = Date(), morning = Calendar.current.date(bySettingHour: 8, minute: 0, second: 0, of: now + 86_400) ?? now
        return Glance(accountId: "", chats: [
            GlanceChat(id: "1", name: "Juniper", avatars: [face(1)], state: .working, detail: String(localized: "Reads your mail"), unread: 2, preview: String(localized: "Three mails need an answer today.")),
            GlanceChat(id: "2", name: "Otto", avatars: [face(2)], unread: 1, preview: String(localized: "The report is ready.")),
        ], approvals: [GlanceApproval(id: "1", chatId: "1", botName: "Juniper", avatar: face(1), text: String(localized: "run a command"), target: "brew upgrade", canAnswer: true, createdAt: now - 300)],
        routines: [GlanceRoutine(id: "1", name: String(localized: "Morning briefing"), botId: "1", botName: "Juniper", avatar: face(1), nextRunAt: morning),
                   GlanceRoutine(id: "2", name: String(localized: "Tidy the downloads"), botId: "2", botName: "Otto", avatar: face(2), nextRunAt: morning + 7200)], mayApprove: true)
    }
}

struct GlanceProvider: TimelineProvider {
    func placeholder(in context: Context) -> AcornEntry { AcornEntry(date: Date(), result: .ready(GlanceTimeline.sample, isLive: true)) }

    func getSnapshot(in context: Context, completion: @escaping @Sendable (AcornEntry) -> Void) {
        if context.isPreview { AcornTheme.useShared(); return completion(placeholder(in: context)) }
        Task { completion(await GlanceTimeline.entries().entries[0]) }
    }

    func getTimeline(in context: Context, completion: @escaping @Sendable (Timeline<AcornEntry>) -> Void) {
        Task { completion(await GlanceTimeline.entries()) }
    }
}

struct BotProvider: AppIntentTimelineProvider {
    func placeholder(in context: Context) -> AcornEntry { AcornEntry(date: Date(), result: .ready(GlanceTimeline.sample, isLive: true)) }

    func snapshot(for configuration: ChooseBotIntent, in context: Context) async -> AcornEntry {
        if context.isPreview { AcornTheme.useShared(); return placeholder(in: context) }
        return await GlanceTimeline.entries(chatId: configuration.bot?.id).entries[0]
    }

    func timeline(for configuration: ChooseBotIntent, in context: Context) async -> Timeline<AcornEntry> {
        await GlanceTimeline.entries(chatId: configuration.bot?.id)
    }
}

/// `AcornWidgetView` in the size the system asks for.
struct AcornWidgetEntryView: View {
    var kind: WidgetKind
    var entry: AcornEntry
    @Environment(\.widgetFamily) private var family

    var body: some View {
        AcornWidgetView(kind: kind, family: family, result: entry.result, chatId: entry.chatId, answer: entry.answer, now: entry.date)
            .environment(\.widgetDecisionButton) { d, label in AnyView(Button(intent: AnswerRequestIntent(d)) { label }.buttonStyle(.plain)) }
            .containerBackground(for: .widget) { SolidPage() }
    }
}

struct ApprovalsWidget: Widget {
    var body: some WidgetConfiguration {
        StaticConfiguration(kind: WidgetKind.approvals.id, provider: GlanceProvider()) { AcornWidgetEntryView(kind: .approvals, entry: $0) }
            .configurationDisplayName(WidgetKind.approvals.title).description(WidgetKind.approvals.note).supportedFamilies(WidgetKind.approvals.families)
    }
}

struct UnreadWidget: Widget {
    var body: some WidgetConfiguration {
        StaticConfiguration(kind: WidgetKind.unread.id, provider: GlanceProvider()) { AcornWidgetEntryView(kind: .unread, entry: $0) }
            .configurationDisplayName(WidgetKind.unread.title).description(WidgetKind.unread.note).supportedFamilies(WidgetKind.unread.families)
    }
}

struct BotWidget: Widget {
    var body: some WidgetConfiguration {
        AppIntentConfiguration(kind: WidgetKind.bot.id, intent: ChooseBotIntent.self, provider: BotProvider()) { AcornWidgetEntryView(kind: .bot, entry: $0) }
            .configurationDisplayName(WidgetKind.bot.title).description(WidgetKind.bot.note).supportedFamilies(WidgetKind.bot.families)
    }
}

struct RoutinesWidget: Widget {
    var body: some WidgetConfiguration {
        StaticConfiguration(kind: WidgetKind.routines.id, provider: GlanceProvider()) { AcornWidgetEntryView(kind: .routines, entry: $0) }
            .configurationDisplayName(WidgetKind.routines.title).description(WidgetKind.routines.note).supportedFamilies(WidgetKind.routines.families)
    }
}
