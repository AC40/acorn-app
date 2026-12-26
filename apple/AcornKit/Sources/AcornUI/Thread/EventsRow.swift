import SwiftUI

/// Something that happened in the chat and is no message of the two who talk:
/// an email came in, a routine ran, a bot wrote to another one, background
/// tasks ended.
nonisolated public struct ThreadEvent: Identifiable, Hashable, Sendable {
    nonisolated enum Kind: Hashable, Sendable { case email, routine, botMessage, tasks }

    var item: Item
    var kind: Kind
    /// A routine run that had nothing to say: its steps and its "Nothing new"
    /// are behind its line.
    var foundNothing = false
    public var id: String { item.id }

    init?(_ item: Item, foundNothing: Bool = false) {
        // The layout asks for each item on each change: first what costs nothing.
        guard [.userMessage, .routineRun, .botMessage, .taskResults].contains(item.kind) else { return nil }
        switch item.payload {
        case .userMessage(let d) where d.source?.kind == .email: kind = .email
        case .routineRun: kind = .routine
        case .botMessage: kind = .botMessage
        case .taskResults: kind = .tasks
        default: return nil
        }
        self.item = item
        self.foundNothing = foundNothing
    }

    /// What did not go well keeps a line of its own: a count would hide it.
    var standsAlone: Bool {
        if item.status == .error || item.status == .queued || item.status == .streaming { return true }
        if case .taskResults(let d) = item.payload { return d.failed > 0 }
        return false
    }

    /// "3 emails", "2 emails · 1 routine ran", "6 events".
    static func summary(_ events: [ThreadEvent]) -> String {
        var kinds: [Kind] = []
        for e in events where !kinds.contains(e.kind) { kinds.append(e.kind) }
        guard kinds.count < 3 else { return String(localized: "\(events.count) events") }
        return kinds.map { kind in words(kind, events.count { $0.kind == kind }) }.joined(separator: " · ")
    }

    private static func words(_ kind: Kind, _ count: Int) -> String {
        switch kind {
        case .email: count == 1 ? String(localized: "1 email") : String(localized: "\(count) emails")
        case .routine: count == 1 ? String(localized: "1 routine ran") : String(localized: "\(count) routines ran")
        case .botMessage: count == 1 ? String(localized: "1 message between bots") : String(localized: "\(count) messages between bots")
        case .tasks: count == 1 ? String(localized: "1 task report") : String(localized: "\(count) task reports")
        }
    }

    /// One symbol for a group of one kind.
    static func symbol(_ events: [ThreadEvent]) -> String {
        guard let kind = events.first?.kind, events.allSatisfy({ $0.kind == kind }) else { return "tray.full" }
        return switch kind {
        case .email: "envelope"
        case .routine: "clock.arrow.circlepath"
        case .botMessage: "bubble.left.and.bubble.right"
        case .tasks: "square.stack.3d.up"
        }
    }
}

/// Events as quiet lines in the bot's column, like "Thought for 6s". One event
/// is one line, and a click shows all of it. Several in a row are one line
/// with their number; a click lists them.
struct EventsRow: View {
    var events: [ThreadEvent]
    var bot: Bot
    @Environment(ThreadFocus.self) private var focus: ThreadFocus?
    @Environment(AcornStore.self) private var store
    /// Outside a thread (a picture, a preview) nobody else keeps it.
    @State private var opened: Set<String> = []

    /// Kept with the group in `ThreadFocus.unfolded`, next to the ids of items.
    static func groupKey(_ events: [ThreadEvent]) -> String { "events-" + (events.first?.id ?? "") }

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            if events.count == 1, let only = events.first {
                EventItemView(event: only, bot: bot, isOpen: isOpen(only.id)) { toggle(only.id) }
            } else {
                let key = Self.groupKey(events), open = isOpen(key)
                HStack(spacing: 6) {
                    EventLine(symbol: ThreadEvent.symbol(events), title: ThreadEvent.summary(events), detail: open ? nil : names, date: events.last?.item.createdAt, isOpen: open) { toggle(key) }
                    if !open { BesideRunsState(botId: bot.id, runIds: events.compactMap(\.item.besideRunId)) }
                }
                if open {
                    VStack(alignment: .leading, spacing: 2) {
                        ForEach(events) { e in EventItemView(event: e, bot: bot, isOpen: isOpen(e.id)) { toggle(e.id) } }
                    }
                    .besideRule()
                    .transition(.reveal)
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(.leading, ThreadMetrics.contentInset)
    }

    private func isOpen(_ id: String) -> Bool { focus?.unfolded.contains(id) ?? opened.contains(id) }

    private func toggle(_ id: String) {
        let opening = !isOpen(id)
        Motion.toggle(opening: opening) {
            if let focus { opening ? focus.unfold(id) : focus.close(id) } else if opening { opened.insert(id) } else { opened.remove(id) }
        }
    }

    /// Whom the events are about, each once: "Lena Hoffmann, Google".
    private var names: String? {
        var out: [String] = []
        for e in events {
            let name: String? = switch e.item.payload {
            case .userMessage(let d): d.source.map(EmailWords.sender)
            case .routineRun(let d): d.routineName
            case .botMessage(let d): store.bot(d.direction == .in ? d.fromBotId : d.toBotId)?.name
            default: nil
            }
            if let name, !name.isEmpty, !out.contains(name) { out.append(name) }
        }
        return out.isEmpty ? nil : out.joined(separator: ", ")
    }
}

/// The one line of an event or of a group: what, more about it, when.
struct EventLine: View {
    var symbol: String
    var tint = AcornColor.inkTertiary
    var title: String
    var detail: String?
    var date: Date?
    var isOpen: Bool
    var action: () -> Void

    var body: some View {
        Button(action: action) {
            HStack(spacing: 6) {
                Image(systemName: symbol).font(.system(size: 10, weight: .semibold)).foregroundStyle(tint).frame(width: textScaled(14)).accessibilityHidden(true)
                Text(title).font(.acornCaption.weight(.medium)).foregroundStyle(AcornColor.inkSecondary).lineLimit(1).layoutPriority(1)
                if let detail, !detail.isEmpty {
                    Text(detail).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).lineLimit(1).truncationMode(.tail)
                }
                if let date {
                    Text(date, format: .dateTime.hour().minute()).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary).fixedSize()
                }
                Image(systemName: "chevron.right").font(.system(size: 8, weight: .bold)).foregroundStyle(AcornColor.inkTertiary).rotationEffect(.degrees(isOpen ? 90 : 0)).accessibilityHidden(true)
            }
            .frame(minHeight: Self.height)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityElement(children: .combine)
        .accessibilityHint(isOpen ? "Hides the details" : "Shows the details")
    }

    /// A thumb needs more room than a pointer.
    #if os(iOS)
    private static let height: CGFloat = 32
    #else
    private static let height: CGFloat = 22
    #endif
}

extension View {
    /// What belongs to the line above it: set in, with a rule at its left.
    fileprivate func besideRule() -> some View {
        padding(.leading, 12)
            .overlay(alignment: .leading) { Rectangle().fill(AcornColor.hairlineStrong).frame(width: 2) }
            .padding(.leading, 6)
    }
}

/// One event: its line, and all of it once opened.
private struct EventItemView: View {
    var event: ThreadEvent
    var bot: Bot
    var isOpen: Bool
    var toggle: () -> Void
    @Environment(AcornStore.self) private var store

    var body: some View {
        let item = event.item
        VStack(alignment: .leading, spacing: 4) {
            line
            if isOpen {
                details
                    .messageChrome(item, bot: bot)
                    .besideRule()
                    .padding(.bottom, 6)
                    .transition(.reveal)
            } else if !item.reactions.isEmpty {
                // The words are away, the reactions to them stay in sight.
                Text(verbatim: item.reactions.map(\.emoji).reduce(into: [String]()) { if !$0.contains($1) { $0.append($1) } }.joined())
                    .font(.acornCaption).padding(.leading, 20)
            }
        }
    }

    @ViewBuilder private var line: some View {
        let item = event.item
        switch item.payload {
        case .userMessage(let d):
            if let source = d.source {
                EventLine(symbol: "envelope", title: EmailWords.sender(source), detail: EmailWords.subject(source), date: source.date ?? item.createdAt, isOpen: isOpen, action: toggle)
            }
        case .routineRun(let d):
            HStack(spacing: 6) {
                EventLine(symbol: "clock.arrow.circlepath", title: d.routineName.isEmpty ? String(localized: "Routine") : d.routineName,
                          detail: RoutineWords.ran(item, d, foundNothing: event.foundNothing), isOpen: isOpen, action: toggle)
                if d.beside {
                    BesideRunsState(botId: bot.id, runIds: [d.runId ?? ""])
                    BesideRunStop(botId: bot.id, data: d, queued: item.status == .queued)
                }
            }
        case .botMessage(let d):
            EventLine(symbol: d.direction == .out ? "arrow.up.right" : "arrow.down.left", title: BotMessageWords.title(item, d, bot: bot, store: store),
                      detail: d.expectsReply ? String(localized: "waiting for reply") : nil, date: item.createdAt, isOpen: isOpen, action: toggle)
        case .taskResults(let d):
            EventLine(symbol: "square.stack.3d.up", tint: d.failed > 0 ? AcornColor.rust : AcornColor.inkTertiary, title: TaskResultsList.title(d), date: item.createdAt, isOpen: isOpen, action: toggle)
        default: EmptyView()
        }
    }

    @ViewBuilder private var details: some View {
        let item = event.item
        switch item.payload {
        case .userMessage(let d):
            if let source = d.source { EmailMessageView(item: item, data: d, source: source) }
        case .routineRun(let d): RoutineRunDetails(item: item, bot: bot, showsSteps: d.beside || event.foundNothing)
        case .botMessage(let d): BotMessageView(item: item, data: d, bot: bot).modifier(MessageLinks(item: item, bot: bot))
        case .taskResults(let d): TaskResultsList(data: d)
        default: EmptyView()
        }
    }
}

enum EmailWords {
    static func subject(_ s: MessageSource) -> String { s.subject.flatMap { $0.isEmpty ? nil : $0 } ?? String(localized: "(no subject)") }
    static func sender(_ s: MessageSource) -> String { s.from.flatMap { $0.isEmpty ? nil : $0 } ?? s.fromAddress ?? String(localized: "unknown sender") }
}

@MainActor enum BotMessageWords {
    /// "Pip wrote to Scout"
    static func title(_ item: Item, _ data: BotMessageData, bot: Bot, store: AcornStore) -> String {
        if data.direction == .out { return String(localized: "\(bot.name) wrote to \(store.bot(data.toBotId)?.name ?? String(localized: "another bot"))") }
        return String(localized: "\(store.bot(data.fromBotId)?.name ?? item.author.name ?? String(localized: "A bot")) wrote to \(bot.name)")
    }
}
