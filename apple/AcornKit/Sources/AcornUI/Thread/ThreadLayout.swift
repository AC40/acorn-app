import Foundation

/// A row in the thread: one item, a run of tool calls, or a day divider.
nonisolated public enum ThreadRow: Identifiable, Hashable, Sendable {
    case item(Item, showsAvatar: Bool)
    case work([Item], showsAvatar: Bool)
    /// Thinking, one item or several in a row, shown as one "Thought for…" line.
    case thoughts([Item], showsAvatar: Bool)
    /// Several waiting requests of one bot, in one card.
    case approvals([Item])
    /// Emails, routine runs and messages between bots: one, or several in a row.
    case events([ThreadEvent])
    case day(Date)
    /// "New messages", before the first message the reader has not seen.
    case newMessages

    public var id: String {
        switch self {
        // A message keeps its row from the tap to the server's copy, so it is not drawn twice.
        case .item(let item, _): return item.clientId.map { "msg-" + $0 } ?? item.id
        case .work(let items, _): return "work-" + (items.first?.id ?? "")
        // The first thought's id: the row keeps its place (and stays open)
        // while more thoughts join it.
        case .thoughts(let items, _): return items.first?.id ?? ""
        // One per bot, so the card stays the same while requests come and go.
        case .approvals(let items): return "approvals-" + (items.first?.pendingPermission?.botId ?? "")
        // The first one's: more events join without a new row.
        case .events(let events): return events.first?.id ?? ""
        case .day(let d): return "day-\(Int(d.timeIntervalSince1970))"
        case .newMessages: return Self.newMessagesId
        }
    }

    /// True when the row shows the item.
    public func contains(itemId: String) -> Bool {
        switch self {
        case .item(let item, _): return item.id == itemId
        case .work(let items, _), .thoughts(let items, _), .approvals(let items): return items.contains { $0.id == itemId }
        case .events(let events): return events.contains { $0.id == itemId }
        case .day, .newMessages: return false
        }
    }

    public static let newMessagesId = "new-messages"

    /// How high the row is at least, guessed from its text on the widest
    /// thread. A long message may be folded: no more than its first part counts.
    var leastHeight: CGFloat {
        guard case .item(let item, _) = self, let text = item.text else { return 20 }
        return min(CGFloat(text.utf8.count / 110 + 1) * 18 + 16, 300)
    }

    /// The newest item in the row (its `seq`).
    public var lastSeq: Int {
        switch self {
        case .item(let item, _): return item.seq
        case .work(let items, _), .thoughts(let items, _): return items.last?.seq ?? 0
        // The card can stand above messages that came between its requests.
        case .approvals(let items): return items.map(\.seq).min() ?? 0
        case .events(let events): return events.last?.item.seq ?? 0
        case .day, .newMessages: return 0
        }
    }
}

/// Turns thread items into display rows.
public enum ThreadLayout {
    /// False for the items the user chose not to see (Settings › Appearance).
    /// Messages, approvals and errors are always shown.
    public static func shows(_ item: Item, _ display: ThreadDisplay) -> Bool {
        switch item.kind {
        case .toolCall: return display.toolCalls != .hidden
        case .thinking: return display.showsThinking
        case .turnSummary: return display.showsSummary
        // A fresh session that was taken back.
        case .system: return item.status != .cancelled
        default: return true
        }
    }

    /// The turns of routine runs beside the chat. Their steps show at the
    /// run's line (`EventsRow`), not between the chat's messages.
    static func besideTurns(in items: [Item]) -> Set<String> {
        var turns: Set<String> = []
        for item in items where (item.kind == .routineRun || item.kind == .taskResults) && item.isBesideRun {
            if let turn = item.turnId { turns.insert(turn) }
        }
        return turns
    }

    private static func isBesideStep(_ item: Item, _ turns: Set<String>) -> Bool {
        guard !turns.isEmpty, let turn = item.turnId else { return false }
        switch item.kind {
        case .toolCall, .thinking, .plan, .turnSummary: return turns.contains(turn)
        default: return false
        }
    }

    /// The turns of routine runs whose only answer is that there is nothing
    /// new. The run's line says so; its steps and answer are behind it.
    static func emptyRuns(in items: [Item]) -> Set<String> {
        var runs: Set<String> = [], nothing: Set<String> = [], said: Set<String> = []
        for item in items {
            guard let turn = item.turnId else { continue }
            if item.kind == .routineRun { runs.insert(turn) }
            guard item.kind == .assistantMessage, item.status != .streaming else { continue }
            if item.saysNothingNew { nothing.insert(turn) } else { said.insert(turn) }
        }
        return runs.intersection(nothing).subtracting(said)
    }

    /// Requests that a restart of the server ended and that were asked again
    /// right after: only the last one says something.
    static func askedAgain(_ items: [Item]) -> Set<String> {
        var out: Set<String> = []
        var last: Item?
        for item in items where item.kind == .approval {
            if let last, last.status == .cancelled, last.text == item.text, last.author == item.author { out.insert(last.id) }
            last = item
        }
        return out
    }

    public static func rows(for items: [Item], display: ThreadDisplay = ThreadDisplay(), newAfter: Int? = nil, calendar: Calendar = .current) -> [ThreadRow] {
        let beside = besideTurns(in: items)
        let empty = emptyRuns(in: items)
        let hidden = beside.union(empty)
        let asked = askedAgain(items)
        let items = items.filter {
            shows($0, display) && !isBesideStep($0, hidden) && !asked.contains($0.id) && !($0.saysNothingNew && $0.turnId.map(empty.contains) == true)
        }
        let stacks = ApprovalStacks(items)
        var rows: [ThreadRow] = []
        var work: [Item] = []
        var lastDay: Date?
        /// Where the day of the item before ends: `startOfDay` is asked once
        /// a day, not for each item (it was most of the cost).
        var dayEnd: Date?
        /// The author of the bot rows just above, nil after anything else.
        /// In a group a row of another member shows that member's avatar.
        var lastBot: String?
        /// Set until "New messages" has its place.
        var newAfter = newAfter

        func authorKey(_ item: Item) -> String { item.author.id ?? item.author.name ?? "" }

        func flushWork() {
            if let first = work.first {
                let key = authorKey(first)
                rows.append(.work(work, showsAvatar: lastBot != key))
                lastBot = key
                work = []
            }
        }

        for item in items {
            // Queued messages show above the composer, not in the thread.
            if item.kind == .userMessage && item.status == .queued { continue }
            // A request of a stack shows where the last one of the stack is.
            if stacks.hides(item) { continue }
            // The card of the tasks stands right below and says more.
            if item.startedTasks { continue }
            // The bot has not read these results yet, or never will.
            if item.kind == .taskResults && (item.status == .queued || item.status == .cancelled) { continue }

            let day: Date
            if let current = lastDay, let end = dayEnd, item.createdAt >= current, item.createdAt < end {
                day = current
            } else {
                day = calendar.startOfDay(for: item.createdAt)
                dayEnd = calendar.date(byAdding: .day, value: 1, to: day)
            }
            if lastDay != day {
                flushWork()
                if lastDay != nil { rows.append(.day(day)) }
                lastDay = day
                lastBot = nil
            }

            if let seen = newAfter, item.seq > seen, item.countsAsUnread {
                newAfter = nil
                flushWork()
                // With nothing above it, there is nothing to tell apart.
                if !rows.isEmpty {
                    rows.append(.newMessages)
                    lastBot = nil
                }
            }

            // Another member's turn starts a group of its own.
            if let first = work.first, authorKey(first) != authorKey(item) { flushWork() }

            switch item.kind {
            case .toolCall:
                work.append(item)
            case .thinking where !work.isEmpty:
                // Thinking between tool calls stays in the work group.
                work.append(item)
            case .thinking:
                flushWork()
                // Thoughts in a row (tool calls between them hidden, or an
                // agent that sends its thinking in parts) are one line, not a
                // stack of "Thought for…" lines.
                // In a group only the same member's thoughts join.
                let key = authorKey(item)
                if case .thoughts(let previous, let avatar) = rows.last, previous.first.map(authorKey) == key {
                    rows[rows.count - 1] = .thoughts(previous + [item], showsAvatar: avatar)
                } else {
                    rows.append(.thoughts([item], showsAvatar: lastBot != key))
                }
                lastBot = key
                continue
            default:
                flushWork()
                if let event = ThreadEvent(item, foundNothing: item.turnId.map(empty.contains) == true) {
                    if case .events(let before) = rows.last, !event.standsAlone, before.allSatisfy({ !$0.standsAlone }) {
                        rows[rows.count - 1] = .events(before + [event])
                    } else {
                        rows.append(.events([event]))
                    }
                    lastBot = nil
                    continue
                }
                let isAssistant = item.kind == .assistantMessage
                let key = authorKey(item)
                if let stack = stacks.stack(at: item) {
                    rows.append(.approvals(stack))
                } else {
                    rows.append(.item(item, // An answer from beside the chat is not the next line of the chat's own.
                                      showsAvatar: isAssistant && (lastBot != key || item.besideRoutineName != nil)))
                }
                if isAssistant { lastBot = item.besideRoutineName == nil ? key : nil }
                else if item.kind != .turnSummary { lastBot = nil }
                continue
            }
            // Tool calls belong to the bot's turn; the group shows the avatar
            // when it opens the turn (see flushWork).
        }
        flushWork()
        return rows
    }
}

extension Item {
    /// The answer of a routine run that found nothing. It is a marker for the
    /// server, not a sentence for people.
    nonisolated var saysNothingNew: Bool {
        kind == .assistantMessage && text?.trimmingCharacters(in: .whitespacesAndNewlines) == "NOTHING_TO_REPORT"
    }

    /// The tool call that started background tasks, once it went well.
    var startedTasks: Bool {
        guard kind == .toolCall, status == .done, case .toolCall(let call) = payload else { return false }
        return call.server == "acorn" && call.tool == "task_start"
    }

    /// The request of a card that waits for a yes or no.
    nonisolated var pendingPermission: ApprovalRequest? {
        guard kind == .approval, case .approval(let a) = payload, a.canStack else { return nil }
        return a
    }
}

/// Finds the waiting requests of one bot that show as one card.
private struct ApprovalStacks {
    private var byLast: [String: [Item]] = [:]
    private var hidden: Set<String> = []

    init(_ items: [Item]) {
        var byBot: [String: [Item]] = [:]
        for item in items {
            if let a = item.pendingPermission { byBot[a.botId, default: []].append(item) }
        }
        for list in byBot.values where list.count > 1 {
            byLast[list[list.count - 1].id] = list
            hidden.formUnion(list.dropLast().map(\.id))
        }
    }

    func hides(_ item: Item) -> Bool { !hidden.isEmpty && hidden.contains(item.id) }
    func stack(at item: Item) -> [Item]? { byLast.isEmpty ? nil : byLast[item.id] }
}
