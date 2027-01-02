import Foundation

public struct NotificationPrefs: Hashable, Sendable {
    public var enabled = true
    public var approvals = true
    public var answers = true
    public var notes = true
    public var errors = true
    public var sound = true
    public var badge = true

    public static let key = "notifications"

    public init() {}

    public func allows(_ kind: LocalAlert.Kind) -> Bool {
        guard enabled else { return false }
        switch kind {
        case .approval, .question: return approvals
        case .answer: return answers
        case .note: return notes
        case .error: return errors
        }
    }

    public static func load(_ defaults: UserDefaults = .standard) -> NotificationPrefs {
        defaults.string(forKey: key).flatMap(NotificationPrefs.init(rawValue:)) ?? NotificationPrefs()
    }

    public func save(_ defaults: UserDefaults = .standard) { defaults.set(rawValue, forKey: Self.key) }
}

extension NotificationPrefs: RawRepresentable {
    /// A separate shape for JSON: a type that is both Codable and
    /// RawRepresentable would encode itself through `rawValue` forever.
    private struct Stored: Codable {
        var enabled, approvals, answers, notes, errors, sound, badge: Bool?
    }

    public init?(rawValue: String) {
        guard let s = try? JSONDecoder().decode(Stored.self, from: Data(rawValue.utf8)) else { return nil }
        self.init()
        enabled = s.enabled ?? enabled
        approvals = s.approvals ?? approvals
        answers = s.answers ?? answers
        notes = s.notes ?? notes
        errors = s.errors ?? errors
        sound = s.sound ?? sound
        badge = s.badge ?? badge
    }

    public var rawValue: String {
        let s = Stored(enabled: enabled, approvals: approvals, answers: answers, notes: notes, errors: errors, sound: sound, badge: badge)
        let encoder = JSONEncoder()
        encoder.outputFormatting = .sortedKeys
        return (try? encoder.encode(s)).flatMap { String(data: $0, encoding: .utf8) } ?? "{}"
    }
}

public struct LocalAlert: Hashable, Sendable {
    public enum Kind: String, Hashable, Sendable { case approval, question, answer, note, error }

    public var id: String
    public var kind: Kind
    public var botId: String
    public var title: String
    public var subtitle: String?
    public var body: String
    public var link: DeepLink
    public var approvalId: String?
    public var canAllow = false
    public var reply: AlertReply?

    public init(id: String, kind: Kind, botId: String, title: String, subtitle: String? = nil, body: String, link: DeepLink, approvalId: String? = nil, reply: AlertReply? = nil) {
        self.reply = reply
        self.id = id
        self.kind = kind
        self.botId = botId
        self.title = title
        self.subtitle = subtitle
        self.body = body
        self.link = link
        self.approvalId = approvalId
    }

    public static func approvalId(_ id: String) -> String { "approval." + id }
    public static func noteId(_ id: String) -> String { "note." + id }
}

public struct NotificationPolicy: Sendable {
    public static let maxAge: TimeInterval = 120
    static let maxTurns = 64
    static let maxPosted = 500

    public enum Action: Hashable, Sendable {
        case post(LocalAlert)
        case remove([String])
    }

    public struct Context {
        public var now: Date
        public var replayed: Bool
        public var focusedBotId: String?
        public var deviceId: String?
        public var prefs: NotificationPrefs
        public var isMuted: (String) -> Bool = { _ in false }
        public var botName: (String) -> String?
        public var botIdForThread: (String) -> String?
        public var groupForThread: (String) -> GroupRef?
        public var taskForThread: (String) -> String?

        public struct GroupRef: Hashable, Sendable {
            public var id: String
            public var name: String
            public init(id: String, name: String) {
                self.id = id
                self.name = name
            }
        }

        public init(now: Date = Date(), replayed: Bool = false, focusedBotId: String? = nil, prefs: NotificationPrefs = NotificationPrefs(),
                    botName: @escaping (String) -> String? = { _ in nil }, botIdForThread: @escaping (String) -> String? = { _ in nil },
                    groupForThread: @escaping (String) -> GroupRef? = { _ in nil }, taskForThread: @escaping (String) -> String? = { _ in nil }) {
            self.taskForThread = taskForThread
            self.groupForThread = groupForThread
            self.now = now
            self.replayed = replayed
            self.focusedBotId = focusedBotId
            self.prefs = prefs
            self.botName = botName
            self.botIdForThread = botIdForThread
        }
    }

    struct Turn: Sendable {
        var botId: String
        var trigger: String?
        var threadId: String?
        var forOthers = false
        var answerItemId: String?
        var answer = ""
        var failed = false
    }

    private var turns: [String: Turn] = [:]
    private var turnOrder: [String] = []
    private var answerItems: [String: String] = [:]
    private var posted: Set<String> = []
    private var postedOrder: [String] = []
    var inSharedReminder: Set<String> = []
    var rowsShown = Self.rowsShownHere

    public init() {}

    public mutating func handle(_ event: ServerEvent, _ ctx: Context) -> [Action] {
        switch event {
        case .turnStarted(let t):
            track(t.turnId, Turn(botId: t.botId, trigger: t.trigger, threadId: t.threadId, forOthers: t.forUser == false))
            return []

        case .itemCreated(let item), .itemUpdated(let item):
            return handle(item: item, ctx)

        case .itemDelta(let d):
            if let turnId = answerItems[d.itemId], turns[turnId]?.answerItemId == d.itemId {
                turns[turnId]?.answer += d.textDelta
            }
            return []

        case .turnCompleted(let t):
            let turn = turns.removeValue(forKey: t.turnId)
            turnOrder.removeAll { $0 == t.turnId }
            answerItems = answerItems.filter { $0.value != t.turnId }
            let trigger = t.trigger ?? turn?.trigger
            guard trigger == "user" || trigger == "group" || trigger == "task_results", let turn, !turn.failed, !turn.forOthers,
                  ctx.taskForThread(turn.threadId ?? t.threadId) == nil,
                  t.status != "error", t.status != "cancelled" else { return [] }
            let text = PlainText.fromMarkdown(turn.answer)
            guard !text.isEmpty else { return [] }
            let botId = t.botId.isEmpty ? turn.botId : t.botId
            if let group = ctx.groupForThread(t.threadId.isEmpty ? turn.threadId ?? "" : t.threadId) {
                let alert = LocalAlert(id: "answer." + t.turnId, kind: .answer, botId: group.id,
                                       title: Self.name(ctx.botName(botId), in: group.name), body: Self.clip(text),
                                       link: .group(group.id, item: turn.answerItemId),
                                       reply: AlertReply(threadId: t.threadId.isEmpty ? turn.threadId ?? "" : t.threadId, groupItemId: turn.answerItemId))
                return post(alert, createdAt: nil, ctx)
            }
            let alert = LocalAlert(id: "answer." + t.turnId, kind: .answer, botId: botId,
                                   title: ctx.botName(botId) ?? String(localized: "Your bot"), body: Self.clip(text),
                                   link: .bot(botId, item: turn.answerItemId),
                                   reply: AlertReply(threadId: t.threadId.isEmpty ? turn.threadId ?? "" : t.threadId))
            return post(alert, createdAt: nil, ctx)

        case .approvalRequested(let a), .approvalResolved(let a):
            guard a.state == .pending else { return [.remove([LocalAlert.approvalId(a.id)] + sharedReminder(endedBy: a.id))] }
            let group = ctx.groupForThread(a.threadId)
            let name = Self.name(ctx.botName(a.botId), in: group?.name)
            let task = ctx.taskForThread(a.threadId)
            let chat = group?.id ?? a.botId
            var alert: LocalAlert
            if a.isQuestion {
                alert = LocalAlert(id: LocalAlert.approvalId(a.id), kind: .question, botId: chat, title: String(localized: "\(name) asks you"), subtitle: task,
                                   body: Self.clip(a.title), link: .approval(a.id), reply: AlertReply(threadId: a.threadId, questionId: a.id))
            } else if a.isSecretRequest {
                let what = a.secretRequest?.name ?? String(localized: "a secret")
                alert = LocalAlert(id: LocalAlert.approvalId(a.id), kind: .question, botId: chat, title: String(localized: "\(name) needs a secret"),
                                   body: Self.clip([what, a.reason].compactMap { $0 }.joined(separator: "\n")), link: .approval(a.id))
            } else {
                let whole = Self.bodyWithSeriousWarningFirst(a), body = Self.clip(whole)
                alert = LocalAlert(id: LocalAlert.approvalId(a.id), kind: .approval, botId: chat, title: String(localized: "\(name) needs your OK"), subtitle: task,
                                   body: body, link: .approval(a.id), approvalId: a.id)
                alert.canAllow = a.canBeAllowedOutsideTheApp && body == whole && whole.utf8.count <= Self.bytesShownByIOS && Self.rows(whole) <= rowsShown
            }
            return post(alert, createdAt: a.createdAt, ctx)

        case .approvalReminder(let r):
            return remind(r, ctx)

        case .notificationDeleted(let id):
            return [.remove([LocalAlert.noteId(id)])]

        case .notificationUpdated(let n) where n.returnedAt == nil || n.snoozedUntil != nil:
            return n.read || n.snoozedUntil != nil ? [.remove([LocalAlert.noteId(n.id)])] : []

        case .notification(let n), .notificationUpdated(let n):
            if n.read { return [.remove([LocalAlert.noteId(n.id)])] }
            guard let botId = n.botId, !botId.isEmpty else {
                let alert = LocalAlert(id: LocalAlert.noteId(n.id), kind: .note, botId: "acorn", title: n.title.isEmpty ? "Acorn" : n.title,
                                       body: Self.clip(n.body), link: .inbox)
                return post(alert, createdAt: n.sortDate, again: n.returnedAt, ctx)
            }
            let name = ctx.botName(botId)
            let title = n.title.trimmingCharacters(in: .whitespacesAndNewlines)
            let alert = LocalAlert(id: LocalAlert.noteId(n.id), kind: .note, botId: botId,
                                   title: title.isEmpty ? (name ?? String(localized: "Your bot")) : title,
                                   subtitle: title.isEmpty ? nil : name,
                                   body: Self.clip(PlainText.fromMarkdown(n.body)),
                                   link: n.itemId.map { .bot(botId, item: $0) } ?? .bot(botId))
            return post(alert, createdAt: n.sortDate, again: n.returnedAt, ctx)

        default:
            return []
        }
    }

    private mutating func handle(item: Item, _ ctx: Context) -> [Action] {
        switch item.kind {
        case .assistantMessage:
            guard let turnId = item.turnId else { return [] }
            if turns[turnId] == nil {
                let groupBot = ctx.groupForThread(item.threadId) != nil ? item.author.id : nil
                guard let botId = groupBot ?? ctx.botIdForThread(item.threadId) else { return [] }
                track(turnId, Turn(botId: botId, trigger: nil, threadId: item.threadId))
            }
            if item.data?["quiet"]?.boolValue == true {
                if turns[turnId]?.answerItemId == item.id {
                    turns[turnId]?.answerItemId = nil
                    turns[turnId]?.answer = ""
                }
                return []
            }
            if turns[turnId]?.answerItemId != item.id || !(item.text ?? "").isEmpty {
                turns[turnId]?.answer = item.text ?? ""
            }
            turns[turnId]?.answerItemId = item.id
            answerItems[item.id] = turnId
            return []

        case .error:
            if let turnId = item.turnId { turns[turnId]?.failed = true }
            guard ctx.taskForThread(item.threadId) == nil else { return [] }
            guard let botId = item.turnId.flatMap({ turns[$0]?.botId }) ?? ctx.botIdForThread(item.threadId) else { return [] }
            let group = ctx.groupForThread(item.threadId)
            let name = Self.name(ctx.botName(botId), in: group?.name)
            let text = (item.text ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let alert = LocalAlert(id: "error." + item.id, kind: .error, botId: group?.id ?? botId, title: String(localized: "\(name) stopped with an error"),
                                   body: Self.clip(text.isEmpty ? String(localized: "The turn failed.") : text),
                                   link: group.map { .group($0.id, item: item.id) } ?? .bot(botId, item: item.id))
            return post(alert, createdAt: item.createdAt, ctx)

        default:
            return []
        }
    }

    private mutating func post(_ alert: LocalAlert, createdAt: Date?, again: Date? = nil, _ ctx: Context) -> [Action] {
        let key = alert.id + (again.map { "@\($0.timeIntervalSince1970)" } ?? "")
        guard !ctx.replayed,
              ctx.prefs.allows(alert.kind),
              !ctx.isMuted(alert.botId),
              ctx.focusedBotId != alert.botId,
              !posted.contains(key) else { return [] }
        if let createdAt, ctx.now.timeIntervalSince(createdAt) > Self.maxAge { return [] }
        posted.insert(key)
        postedOrder.append(key)
        if postedOrder.count > Self.maxPosted {
            let drop = postedOrder.prefix(postedOrder.count - Self.maxPosted)
            for id in drop { posted.remove(id) }
            postedOrder.removeFirst(drop.count)
        }
        return [.post(alert)]
    }

    private mutating func track(_ turnId: String, _ turn: Turn) {
        if turns[turnId] == nil { turnOrder.append(turnId) }
        turns[turnId] = turn
        while turnOrder.count > Self.maxTurns {
            let old = turnOrder.removeFirst()
            turns[old] = nil
            answerItems = answerItems.filter { $0.value != old }
        }
    }

    private static func name(_ bot: String?, in group: String?) -> String {
        let bot = bot ?? String(localized: "A bot")
        return group.map { String(localized: "\(bot) in \($0)") } ?? bot
    }

    private static func bodyWithSeriousWarningFirst(_ a: ApprovalRequest) -> String {
        var body = a.wish.prefix(1).uppercased() + a.wish.dropFirst()
        if let preview = a.preview?.trimmingCharacters(in: .whitespacesAndNewlines), !preview.isEmpty, !body.contains(preview) {
            body += "\n" + preview
        }
        let first = a.warnings.firstIndex { $0.kind.isSerious }
        if let first { body = a.warnings[first].text + ". " + body }
        let others = a.warnings.indices.filter { $0 != first }.map { a.warnings[$0].text }
        return ([body] + others).joined(separator: "\n").trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private static let bytesShownByIOS = 256, lettersInARow = 35
    #if os(macOS)
    static let rowsShownHere = 3
    #else
    static let rowsShownHere = 10
    #endif

    static func rows(_ text: String) -> Int {
        text.split(omittingEmptySubsequences: false, whereSeparator: \.isNewline).reduce(0) { $0 + max(1, ($1.count + lettersInARow - 1) / lettersInARow) }
    }

    static func clip(_ text: String, limit: Int = 256) -> String {
        let t = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard t.count > limit else { return t }
        return String(t.prefix(limit - 1)).trimmingCharacters(in: .whitespacesAndNewlines) + "…"
    }
}
