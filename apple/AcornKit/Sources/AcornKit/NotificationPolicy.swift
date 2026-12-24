import Foundation

/// What the user wants to hear about (Settings › Notifications). Kept on the
/// device: the server has no field for it, and each device may want its own.
public struct NotificationPrefs: Hashable, Sendable {
    /// "Show notifications": the master switch.
    public var enabled = true
    /// Approval requests and questions (`ask_user`).
    public var approvals = true
    /// A bot finished a reply to the user's message.
    public var answers = true
    /// `notification` events: `notify_user` and routine results.
    public var notes = true
    /// An error stopped a turn.
    public var errors = true
    public var sound = true
    /// The open approvals and unread notes on the Dock icon (app icon on iPhone).
    public var badge = true
    /// Bots whose "Notifications" switch is off (Bot Settings).
    public var mutedBots: Set<String> = []

    public static let key = "notifications"

    public init() {}

    public func isMuted(_ botId: String) -> Bool { mutedBots.contains(botId) }

    public mutating func setNotifies(_ on: Bool, botId: String) {
        if on { mutedBots.remove(botId) } else { mutedBots.insert(botId) }
    }

    public func allows(_ kind: LocalAlert.Kind) -> Bool {
        guard enabled else { return false }
        switch kind {
        case .approval, .question: return approvals
        case .answer: return answers
        case .note: return notes
        case .error: return errors
        }
    }

    /// The saved prefs (defaults when nothing is saved).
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
        var mutedBots: [String]?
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
        mutedBots = Set(s.mutedBots ?? [])
    }

    public var rawValue: String {
        let s = Stored(enabled: enabled, approvals: approvals, answers: answers, notes: notes, errors: errors, sound: sound, badge: badge,
                       mutedBots: mutedBots.sorted())
        let encoder = JSONEncoder()
        encoder.outputFormatting = .sortedKeys
        return (try? encoder.encode(s)).flatMap { String(data: $0, encoding: .utf8) } ?? "{}"
    }
}

/// One system notification to show.
public struct LocalAlert: Hashable, Sendable {
    public enum Kind: String, Hashable, Sendable { case approval, question, answer, note, error }

    /// Also the notification's request id: the same news posted twice
    /// replaces itself instead of showing twice.
    public var id: String
    public var kind: Kind
    /// Groups the notifications of one bot (thread identifier).
    public var botId: String
    public var title: String
    public var subtitle: String?
    public var body: String
    /// Where a click goes.
    public var link: DeepLink
    /// Set for approvals (not questions): the notification offers Allow once and Deny.
    public var approvalId: String?

    public init(id: String, kind: Kind, botId: String, title: String, subtitle: String? = nil, body: String, link: DeepLink, approvalId: String? = nil) {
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

/// Decides which live events become system notifications. The one place for
/// the rules; the apps only post what it returns.
///
/// Notifies for: an approval request or a question; a `notification` event
/// (`notify_user`, routine results); a turn the user started that finished
/// with an answer; an error that stopped a turn.
/// Never for: quiet routine answers, work a bot or a routine started that
/// ended without a note, anything while the user looks at that bot's thread,
/// replayed events, news older than `maxAge`, a bot whose switch is off, or
/// the same news twice.
public struct NotificationPolicy: Sendable {
    /// News older than this is not announced (it was missed, not new).
    public static let maxAge: TimeInterval = 120
    /// Turns and posted ids are forgotten beyond these counts.
    static let maxTurns = 64
    static let maxPosted = 500

    public enum Action: Hashable, Sendable {
        case post(LocalAlert)
        /// Take these notifications away (the approval was decided, the note read).
        case remove([String])
    }

    /// What the policy needs to know about the app at the moment of the event.
    public struct Context {
        public var now: Date
        /// The event is a replay after a reconnect.
        public var replayed: Bool
        /// The bot whose thread is on screen in the focused key window; nil
        /// when the app is in the background or shows something else.
        public var focusedBotId: String?
        public var prefs: NotificationPrefs
        /// No notifications from this chat (kept on the server).
        public var isMuted: (String) -> Bool = { _ in false }
        /// Snoozed: only approvals and questions come through.
        public var isSnoozed: (String) -> Bool = { _ in false }
        /// Unread messages of a chat, and its name, for the end of a snooze.
        public var unread: (String) -> Int = { _ in 0 }
        public var chatName: (String) -> String? = { _ in nil }
        public var isGroup: (String) -> Bool = { _ in false }
        public var botName: (String) -> String?
        /// The bot that owns a thread.
        public var botIdForThread: (String) -> String?
        /// The group that owns a thread (id and name); nil for a bot's thread.
        /// A group is treated like a bot: its id groups, focuses and links.
        public var groupForThread: (String) -> GroupRef?
        /// The title of the background task that owns a thread.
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
        /// Reads the results of tasks for a routine or a bot, not for the user.
        var forOthers = false
        var answerItemId: String?
        var answer = ""
        var failed = false
    }

    private var turns: [String: Turn] = [:]
    private var turnOrder: [String] = []
    /// Answer item id → turn id, to add streamed text.
    private var answerItems: [String: String] = [:]
    private var posted: Set<String> = []
    private var postedOrder: [String] = []

    public init() {}

    /// Whether an alert with this id was already posted.
    public func hasPosted(_ id: String) -> Bool { posted.contains(id) }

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
            // Only a turn the user started: routines report with notes, and
            // work between bots is not the user's to hear about. A member's
            // turn in a group answers the user's message there.
            let trigger = t.trigger ?? turn?.trigger
            // The results of background tasks are the late answer to the user,
            // unless a routine or another bot waits for them. What is said in
            // a task's own thread is not news: its chat reports the result.
            guard trigger == "user" || trigger == "group" || trigger == "task_results", let turn, !turn.failed, !turn.forOthers,
                  ctx.taskForThread(turn.threadId ?? t.threadId) == nil,
                  t.status != "error", t.status != "cancelled" else { return [] }
            let text = PlainText.fromMarkdown(turn.answer)
            guard !text.isEmpty else { return [] }
            let botId = t.botId.isEmpty ? turn.botId : t.botId
            if let group = ctx.groupForThread(t.threadId.isEmpty ? turn.threadId ?? "" : t.threadId) {
                let alert = LocalAlert(id: "answer." + t.turnId, kind: .answer, botId: group.id,
                                       title: "\(ctx.botName(botId) ?? "A bot") in \(group.name)", body: Self.clip(text),
                                       link: .group(group.id, item: turn.answerItemId))
                return post(alert, createdAt: nil, ctx)
            }
            let alert = LocalAlert(id: "answer." + t.turnId, kind: .answer, botId: botId,
                                   title: ctx.botName(botId) ?? "Your bot", body: Self.clip(text),
                                   link: .bot(botId, item: turn.answerItemId))
            return post(alert, createdAt: nil, ctx)

        case .approvalRequested(let a), .approvalResolved(let a):
            guard a.state == .pending else { return [.remove([LocalAlert.approvalId(a.id)])] }
            let group = ctx.groupForThread(a.threadId)
            let name = (ctx.botName(a.botId) ?? "A bot") + (group.map { " in \($0.name)" } ?? "")
            let task = ctx.taskForThread(a.threadId)
            let chat = group?.id ?? a.botId
            let alert: LocalAlert
            if a.isQuestion {
                alert = LocalAlert(id: LocalAlert.approvalId(a.id), kind: .question, botId: chat, title: "\(name) asks you", subtitle: task,
                                   body: Self.clip(a.title), link: .approval(a.id))
            } else if a.isSecretRequest {
                // No Allow button: it needs a value, on the card.
                let what = a.secretRequest?.name ?? "a secret"
                alert = LocalAlert(id: LocalAlert.approvalId(a.id), kind: .question, botId: chat, title: "\(name) needs a secret",
                                   body: Self.clip([what, a.reason].compactMap { $0 }.joined(separator: "\n")), link: .approval(a.id))
            } else {
                var body = a.hasDetails ? a.wish.prefix(1).uppercased() + a.wish.dropFirst()
                    : ToolTitle.approvalTitle(a.title, server: a.server, tool: a.tool)
                if let preview = a.preview?.trimmingCharacters(in: .whitespacesAndNewlines), !preview.isEmpty, !body.contains(preview) {
                    body += "\n" + preview
                }
                // The button in the notification says yes at once, so what
                // cannot be taken back must be readable there.
                if let warning = a.warnings.first(where: { $0.kind.isSerious }) { body = warning.text + ". " + body }
                alert = LocalAlert(id: LocalAlert.approvalId(a.id), kind: .approval, botId: chat, title: "\(name) needs your OK", subtitle: task,
                                   body: Self.clip(body), link: .approval(a.id),
                                   // A mail or message goes out only after its whole text was on screen.
                                   approvalId: a.sendsText ? nil : a.id)
            }
            return post(alert, createdAt: a.createdAt, ctx)

        case .notificationDeleted(let id):
            return [.remove([LocalAlert.noteId(id)])]

        case .chatListUpdated(let list):
            // A snooze ended while messages wait: say so once.
            var actions: [Action] = []
            for (id, place) in list.chats.sorted(by: { $0.key < $1.key }) {
                guard let at = place.returnedAt, !place.isSnoozed(at: ctx.now) else { continue }
                let n = ctx.unread(id)
                guard n > 0 else { continue }
                let alert = LocalAlert(id: "snooze.\(id).\(Int(at.timeIntervalSince1970))", kind: .note, botId: id, title: ctx.chatName(id) ?? "Your bot",
                                       body: n == 1 ? "Back from snooze with 1 unread message" : "Back from snooze with \(n) unread messages",
                                       link: ctx.isGroup(id) ? .group(id) : .bot(id))
                actions += post(alert, createdAt: at, ctx)
            }
            return actions

        case .notificationUpdated(let n) where n.returnedAt == nil || n.snoozedUntil != nil:
            // Snoozed, read or marked unread: nothing new to tell.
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
                                   title: title.isEmpty ? (name ?? "Your bot") : title,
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
                // `turn.started` was missed (it came before this connection).
                // In a group the item's author is the member.
                let groupBot = ctx.groupForThread(item.threadId) != nil ? item.author.id : nil
                guard let botId = groupBot ?? ctx.botIdForThread(item.threadId) else { return [] }
                track(turnId, Turn(botId: botId, trigger: nil, threadId: item.threadId))
            }
            // A quiet answer (routine run that found nothing) is never news.
            if item.data?["quiet"]?.boolValue == true {
                if turns[turnId]?.answerItemId == item.id {
                    turns[turnId]?.answerItemId = nil
                    turns[turnId]?.answer = ""
                }
                return []
            }
            // The last answer of the turn is the one to show.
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
            let name = (ctx.botName(botId) ?? "A bot") + (group.map { " in \($0.name)" } ?? "")
            let text = (item.text ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let alert = LocalAlert(id: "error." + item.id, kind: .error, botId: group?.id ?? botId, title: "\(name) stopped with an error",
                                   body: Self.clip(text.isEmpty ? "The turn failed." : text),
                                   link: group.map { .group($0.id, item: item.id) } ?? .bot(botId, item: item.id))
            return post(alert, createdAt: item.createdAt, ctx)

        default:
            return []
        }
    }

    /// The checks every alert passes, then remembers it as posted.
    /// `again`: when a snoozed note came back; it is news once more then.
    private mutating func post(_ alert: LocalAlert, createdAt: Date?, again: Date? = nil, _ ctx: Context) -> [Action] {
        let key = alert.id + (again.map { "@\($0.timeIntervalSince1970)" } ?? "")
        let isAsk = alert.kind == .approval || alert.kind == .question
        guard !ctx.replayed,
              ctx.prefs.allows(alert.kind),
              !ctx.prefs.isMuted(alert.botId), !ctx.isMuted(alert.botId),
              isAsk || !ctx.isSnoozed(alert.botId),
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

    /// Notification text: one paragraph, at most about four lines.
    static func clip(_ text: String, limit: Int = 280) -> String {
        let t = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard t.count > limit else { return t }
        return String(t.prefix(limit - 1)).trimmingCharacters(in: .whitespacesAndNewlines) + "…"
    }
}
