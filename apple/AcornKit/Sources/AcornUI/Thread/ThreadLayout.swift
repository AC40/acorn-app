import Foundation

nonisolated public enum ThreadRow: Identifiable, Hashable, Sendable {
    case item(Item, showsAvatar: Bool, continues: Bool = false)
    case work([Item], showsAvatar: Bool)
    case thoughts([Item], showsAvatar: Bool)
    case approvals([Item])
    case events([ThreadEvent])
    case brainSwitch(BrainSwitch)
    case time(Date)
    case newMessages

    public var id: String {
        switch self {
        case .item(let item, _, _): return item.clientId.map { "msg-" + $0 } ?? item.id
        case .work(let items, _): return "work-" + (items.first?.id ?? "")
        case .thoughts(let items, _): return items.first?.id ?? ""
        case .approvals(let items): return "approvals-" + (items.first?.pendingPermission?.botId ?? "")
        case .events(let events): return events.first?.id ?? ""
        case .brainSwitch(let change): return change.id
        case .time(let d): return "time-\(Int(d.timeIntervalSince1970 / 60))"
        case .newMessages: return Self.newMessagesId
        }
    }

    public func contains(itemId: String) -> Bool {
        switch self {
        case .item(let item, _, _): return item.id == itemId
        case .work(let items, _), .thoughts(let items, _), .approvals(let items): return items.contains { $0.id == itemId }
        case .events(let events): return events.contains { $0.id == itemId }
        case .brainSwitch(let change): return change.itemIds.contains(itemId)
        case .time, .newMessages: return false
        }
    }

    var isFromUser: Bool {
        guard case .item(let item, _, _) = self else { return false }
        return item.kind == .userMessage
    }

    var takesThePlaceOfTheDots: Bool {
        guard case .item(let item, _, _) = self else { return false }
        return item.kind == .assistantMessage && item.status == .streaming
    }

    public static let newMessagesId = "new-messages"

    var leastHeight: CGFloat {
        guard case .item(let item, _, _) = self, let text = item.text else { return 20 }
        return min(CGFloat(text.utf8.count / 110 + 1) * 18 + 16, 300)
    }

    public var lastSeq: Int {
        switch self {
        case .item(let item, _, _): return item.seq
        case .work(let items, _), .thoughts(let items, _): return items.last?.seq ?? 0
        case .approvals(let items): return items.map(\.seq).min() ?? 0
        case .events(let events): return events.last?.item.seq ?? 0
        case .brainSwitch(let change): return change.lastSeq
        case .time, .newMessages: return 0
        }
    }
}

public enum ThreadLayout {
    public static func shows(_ item: Item, _ display: ThreadDisplay) -> Bool {
        switch item.kind {
        case .toolCall: return display.toolCalls != .hidden
        case .thinking: return display.showsThinking
        case .turnSummary: return display.showsSummary
        case .system: return item.status != .cancelled
        default: return true
        }
    }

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

    static func askedAgain(_ items: [Item]) -> Set<String> {
        var out: Set<String> = []
        var last: Item?
        for item in items where item.kind == .approval {
            if let last, last.status == .cancelled, last.text == item.text, last.author == item.author { out.insert(last.id) }
            last = item
        }
        return out
    }

    static let pause: TimeInterval = 3600
    static let runGap: TimeInterval = 300

    public static func rows(for items: [Item], display: ThreadDisplay = ThreadDisplay(), newAfter: Int? = nil, isWhole: Bool = false, apart: Set<String> = [], calendar: Calendar = .current) -> [ThreadRow] {
        let beside = besideTurns(in: items)
        let empty = emptyRuns(in: items)
        let hidden = beside.union(empty)
        let asked = askedAgain(items)
        let switches = BrainSwitches(items)
        let items = items.filter {
            shows($0, display) && !isBesideStep($0, hidden) && !asked.contains($0.id) && !($0.saysNothingNew && $0.turnId.map(empty.contains) == true)
        }
        let stacks = ApprovalStacks(items, apart: apart)
        var rows: [ThreadRow] = []
        var work: [Item] = []
        var lastDay: Date?
        var dayEnd: Date?
        var lastBot: String?
        var lastAt: Date?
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
            if item.kind == .userMessage && item.status == .queued { continue }
            if stacks.hides(item) || switches.hides(item) { continue }
            if item.startedTasks { continue }
            if item.kind == .taskResults && (item.status == .queued || item.status == .cancelled) { continue }

            let day: Date
            if let current = lastDay, let end = dayEnd, item.createdAt >= current, item.createdAt < end {
                day = current
            } else {
                day = calendar.startOfDay(for: item.createdAt)
                dayEnd = calendar.date(byAdding: .day, value: 1, to: day)
            }
            let isNewDay = lastDay != day
            let isAfterPause = item.isSentOrUnsentMessage && lastAt.map { item.createdAt.timeIntervalSince($0) >= pause } == true
            if isNewDay || isAfterPause {
                flushWork()
                if lastDay != nil || isWhole { rows.append(.time(item.createdAt)) }
                lastDay = day
                lastBot = nil
            }
            lastAt = item.createdAt

            if let seen = newAfter, item.seq > seen, item.countsAsUnread {
                newAfter = nil
                flushWork()
                if !rows.isEmpty {
                    rows.append(.newMessages)
                    lastBot = nil
                }
            }

            if let first = work.first, authorKey(first) != authorKey(item) { flushWork() }

            switch item.kind {
            case .toolCall:
                work.append(item)
            case .thinking where !work.isEmpty:
                work.append(item)
            case .thinking:
                flushWork()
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
                } else if let change = switches.change(at: item) {
                    rows.append(.brainSwitch(change))
                } else {
                    if item.kind == .userMessage, case .item(let before, let avatar, _) = rows.last, before.kind == .userMessage,
                       item.createdAt.timeIntervalSince(before.createdAt) < runGap {
                        rows[rows.count - 1] = .item(before, showsAvatar: avatar, continues: true)
                    }
                    rows.append(.item(item,
                                      showsAvatar: isAssistant && (lastBot != key || item.besideRoutineName != nil)))
                }
                if isAssistant { lastBot = item.besideRoutineName == nil ? key : nil }
                else if item.kind != .turnSummary { lastBot = nil }
                continue
            }
        }
        flushWork()
        return rows
    }
}

extension Item {
    nonisolated var saysNothingNew: Bool {
        kind == .assistantMessage && text?.trimmingCharacters(in: .whitespacesAndNewlines) == PlainText.quietAnswerMarker
    }

    var startedTasks: Bool {
        guard kind == .toolCall, status == .done, case .toolCall(let call) = payload else { return false }
        return call.server == "acorn" && call.tool == "task_start"
    }

    nonisolated var pendingPermission: ApprovalRequest? {
        guard kind == .approval, case .approval(let a) = payload, a.canStack else { return nil }
        return a
    }
}

private struct ApprovalStacks {
    private var byLast: [String: [Item]] = [:]
    private var hidden: Set<String> = []

    init(_ items: [Item], apart: Set<String>) {
        var byBot: [String: [Item]] = [:]
        for item in items {
            if let a = item.pendingPermission, !apart.contains(a.id) { byBot[a.botId, default: []].append(item) }
        }
        for list in byBot.values where list.count > 1 {
            byLast[list[list.count - 1].id] = list
            hidden.formUnion(list.dropLast().map(\.id))
        }
    }

    func hides(_ item: Item) -> Bool { !hidden.isEmpty && hidden.contains(item.id) }
    func stack(at item: Item) -> [Item]? { byLast.isEmpty ? nil : byLast[item.id] }
}
