import Foundation

// MARK: - Requests, decisions and rules

public enum Risk: String, OpenEnum {
    case low, medium, high
    public static var unknownValue: Self { .medium }
}

public enum ApprovalState: String, OpenEnum {
    case pending, allowed, denied, expired, cancelled
    public static var unknownValue: Self { .pending }
}

/// The kind of an option on a card: what the decision would be.
public enum ApprovalOptionKind: String, OpenEnum {
    case allowOnce = "allow_once"
    case allowAlways = "allow_always"
    case deny
    case denyAlways = "deny_always"
    case answer
    case other
    public static var unknownValue: Self { .other }
}

public struct ApprovalOption: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    @Lenient public var kind: ApprovalOptionKind
}

/// What a request is about: a question or a secret for the bot, or an action.
/// Only the kinds the app treats in their own way.
public enum ApprovalKind: String, OpenEnum {
    case question
    case secretRequest = "secret_request"
    case execute, apple, mail
    /// A tool of a connection.
    case mcp
    case edit, read, delete, move, search, fetch
    /// A website the bot may not open yet.
    case site
    case other
    public static var unknownValue: Self { .other }
}

/// What the user may change on the card.
public enum ApprovalEditable: String, OpenEnum {
    case email, none
    public static var unknownValue: Self { .none }
}

public struct ApprovalRequest: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var botId: String
    @Lenient public var threadId: String
    public var itemId: String?
    public var turnId: String?
    @Lenient public var title: String
    @Lenient public var kind: ApprovalKind
    public var server: String?
    public var tool: String?
    public var input: JSONValue?
    public var preview: String?
    @Lenient public var risk: Risk
    @Lenient public var options: [ApprovalOption]
    @Lenient public var state: ApprovalState
    public var decidedBy: String?
    public var ruleId: String?
    public var createdAt: Date
    /// What the user wrote: the answer, or why not.
    public var answer: String?

    // What the card shows besides the bare request.
    /// When the card ends; nil = open until it is answered.
    public var expiresAt: Date?
    public var summary: String?
    /// Why, in the bot's own words.
    public var reason: String?
    public var because: ApprovalBecause?
    @Lenient public var warnings: [ApprovalWarning]
    @Lenient public var changes: [ApprovalChange]
    @Lenient public var ruleChoices: [RuleChoice]
    @Lenient public var endChoices: [RuleEndChoice]
    /// How long the rule made on this card counts (nil = always, or no rule).
    public var ruleEnd: String?
    /// The user allowed this so often that a rule may be worth it.
    public var suggestion: RuleSuggestion?
    @Lenient public var questions: [AskedQuestion]
    public var secretRequest: SecretAsk?
    @Lenient public var editable: ApprovalEditable
    @Lenient public var edits: [ApprovalChange]
    @Lenient public var attachments: [AttachmentRef]
    public var askedAgainAt: Date?
    /// What the safety check said: advice on an open card, the reason of a blocked one.
    public var review: ApprovalReview?
    /// Whose text the bot had read when it asked.
    @Lenient public var outside: [String]
    /// Who allowed what the safety check had blocked.
    public var overruledBy: String?

    /// A question from `ask_user` rather than a permission request.
    public var isQuestion: Bool { kind == .question }
}

public enum ApprovalDecision: String, Codable, Hashable, Sendable {
    case allowOnce = "allow_once"
    case allowAlways = "allow_always"
    case deny
    case denyAlways = "deny_always"
    case answer
}

/// `POST /api/approvals/{id}` body. `decision` is `allow_once|allow_always|deny`;
/// for questions it is the chosen option id (or `deny`), and free text goes in `note`.
public struct ApprovalDecisionRequest: Codable, Hashable, Sendable {
    public var decision: String
    public var note: String?
    /// The rule of an "always" (nil = the standard one).
    public var scope: RuleScope?
    /// The email as changed on the card (`allow_once` only).
    public var email: EmailEdit?
    public var answers: [QuestionAnswer]?
    public var attachments: [AttachmentRef]?

    public init(decision: String, note: String? = nil) {
        self.decision = decision
        self.note = note
    }

    /// Maps a UI decision to the wire body. A typed answer without an option is sent as
    /// `allow_once` + `note`, which the server records as the answer.
    public init(_ decision: ApprovalDecision, optionId: String? = nil, answer: String? = nil) {
        switch decision {
        case .answer: self.init(decision: optionId ?? ApprovalDecision.allowOnce.rawValue, note: answer)
        default: self.init(decision: decision.rawValue, note: answer)
        }
    }
}

public enum RuleAction: String, OpenEnum, CaseIterable {
    case allow, deny, ask
    public static var unknownValue: Self { .ask }
}

public struct RuleMatch: Codable, Hashable, Sendable {
    public var kind: String?
    public var server: String?
    public var tool: String?
    public var pattern: String?
    /// Compared letter by letter: "*" and "?" are then ordinary characters.
    public var exact: Bool?
    public init(kind: String? = nil, server: String? = nil, tool: String? = nil, pattern: String? = nil, exact: Bool? = nil) {
        self.exact = exact
        self.kind = kind
        self.server = server
        self.tool = tool
        self.pattern = pattern
    }
}

public struct ApprovalRule: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var botId: String?
    public var match: RuleMatch
    public var action: RuleAction
    @Lenient public var description: String
    public var createdAt: Date
    @Lenient public var hits: Int
    public var ends: RuleEnds?
    public var endedAt: Date?
}

public struct ApprovalRuleInput: Codable, Hashable, Sendable {
    public var botId: String?
    public var match: RuleMatch
    public var action: RuleAction
    public var description: String
    /// The id of a `RuleEndChoice`: a new end from now on. nil = as it is.
    public var end: String?
    public init(botId: String?, match: RuleMatch, action: RuleAction, description: String, end: String? = nil) {
        self.end = end
        self.botId = botId
        self.match = match
        self.action = action
        self.description = description
    }
}

// MARK: - Details

// What an approval card shows besides the bare request ("ApprovalDetails" in
// docs/PROTOCOL.md), and the logic behind the cards. Everything is optional:
// each kind of request sends only what it has.

/// Why Acorn asks: a rule of the user, the bot's preset, the tool itself, or
/// other people's text that the bot has read.
public struct ApprovalBecause: Codable, Hashable, Sendable {
    public enum Kind: String, OpenEnum {
        case rule, preset, tool, outside
        public static var unknownValue: Self { .tool }
    }
    public var kind: Kind
    public var text: String
    public var ruleId: String?
    public var preset: String?
}

/// One specific warning ("Sends to 3 people").
public struct ApprovalWarning: Codable, Hashable, Sendable {
    public enum Kind: String, OpenEnum {
        case irreversible, sends, costs, leaves, secret, admin, other
        public static var unknownValue: Self { .other }
        /// Worth a second look before many requests are allowed at once.
        public var isSerious: Bool { self != .leaves && self != .other }
    }
    public var kind: Kind
    public var text: String
}

/// One field before and after.
public struct ApprovalChange: Codable, Hashable, Sendable {
    public var label: String
    @Lenient public var before: String
    @Lenient public var after: String
}

/// One rule that "Always allow" can make. Only its id goes back to the server.
public struct RuleChoice: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var title: String
    public var detail: String?
    public var match: RuleMatch
    /// Covers much more than this one request.
    @Lenient public var wide: Bool
    @Lenient public var allBots: Bool
}

public struct RuleScope: Codable, Hashable, Sendable {
    public var choice: String
    public var allBots: Bool
    /// The id of a `RuleEndChoice`; nil = always.
    public var end: String?
    public init(choice: String, allBots: Bool = false, end: String? = nil) {
        self.choice = choice
        self.allBots = allBots
        self.end = end
    }
}

/// One question of `ask_user`.
public struct AskedQuestion: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var text: String
    @Lenient public var options: [ApprovalOption]
    @Lenient public var multiple: Bool
}

public struct QuestionAnswer: Codable, Hashable, Sendable {
    public var questionId: String
    public var optionIds: [String]?
    public var text: String?
    public init(questionId: String, optionIds: [String]? = nil, text: String? = nil) {
        self.questionId = questionId
        self.optionIds = optionIds
        self.text = text
    }
}

/// A secret that a bot asks for. The value never comes back from the server.
public struct SecretAsk: Codable, Hashable, Sendable {
    public var name: String
    public var label: String?
    public var url: String?
    @Lenient public var replaces: Bool
}

/// The part of an outgoing email the user can change on the card.
public struct EmailEdit: Codable, Hashable, Sendable {
    public var to: [String]
    public var cc: [String]
    /// They get the mail, and the others do not see it.
    public var bcc: [String]
    public var subject: String
    public var text: String
    /// Ids of the files that go out: one can be taken off, none added.
    public var files: [String]
    public init(to: [String], cc: [String] = [], bcc: [String] = [], subject: String, text: String, files: [String] = []) {
        self.to = to
        self.cc = cc
        self.bcc = bcc
        self.files = files
        self.subject = subject
        self.text = text
    }

    /// "a@x.org, Bea <b@x.org>; c@x.org" → three addresses. The server checks them.
    public static func addresses(_ field: String) -> [String] {
        field.split { $0 == "," || $0 == ";" || $0.isNewline }.map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
    }
}

/// `GET/PATCH /api/approval-settings`.
public struct ApprovalSettings: Codable, Hashable, Sendable {
    /// How long a card waits; 0 = until it is answered.
    public var waitSeconds: Int
    /// The ends the rule editor can give. Empty with a server whose rules have none.
    @Lenient public var endChoices: [RuleEndChoice]
    public init(waitSeconds: Int) {
        self.waitSeconds = waitSeconds
        endChoices = []
    }

    public static let choices = [1800, 7200, 28800, 86400, 0]

    public static func title(_ seconds: Int) -> String {
        switch seconds {
        case 0: return String(localized: "Until answered")
        case ..<3600: return String(localized: "\(seconds / 60) minutes")
        case 3600: return String(localized: "1 hour")
        default: return String(localized: "\(seconds / 3600) hours")
        }
    }
}

/// An action of a bot, on a card or in the list of what was decided.
public protocol BotAction {
    var kind: ApprovalKind { get }
    var server: String? { get }
    var tool: String? { get }
    var title: String { get }
    var summary: String? { get }
    var preview: String? { get }
}

extension BotAction {
    /// Finishes "<Bot> wants to …", with the title as a fallback.
    public var wish: String {
        if let summary, !summary.isEmpty { return summary }
        return ToolTitle.approvalTitle(title, server: server, tool: tool).afterOtherWords
    }

    /// The preview when it says more than the sentence already does.
    public var extraPreview: String? {
        guard let p = preview?.trimmingCharacters(in: .whitespacesAndNewlines), !p.isEmpty else { return nil }
        guard isCommand || !(wish.contains(p) || wish.contains(ToolTitle.shortPath(p))) else { return nil }
        return p
    }

    public var isCommand: Bool { kind == .execute || tool == "computer_shell" || tool == "computer_applescript" }
}

extension ApprovalRequest: BotAction {
    /// The bot needs a secret: a secure field, never a yes.
    public var isSecretRequest: Bool { kind == .secretRequest }
    /// A single yes stays: a website for good, a kept secret, or what a routine
    /// runs again and again. It needs a device with every right.
    public var lasts: Bool {
        kind == .site || server == "acorn" && ["secret_keep", "routine_watch_command", "routine_event"].contains(tool)
    }
    /// A yes/no request, not a question and not a secret request.
    public var isPermission: Bool { !isQuestion && !isSecretRequest }

    /// A mail or message to people. It goes out only after its whole text was
    /// on screen: not from a notification and not with "Allow all".
    public var sendsText: Bool { editable == .email || (kind == .apple && tool?.hasSuffix("_send") == true) }

    /// May wait in one card with others of the bot.
    public var canStack: Bool { isPermission && state == .pending && !sendsText }

    /// Ended without an answer, and not yet given back to the bot.
    public var canAskAgain: Bool { (state == .expired || state == .cancelled) && askedAgainAt == nil }

    /// The questions of the card; a plain question counts as one.
    public var allQuestions: [AskedQuestion] {
        questions.isEmpty ? [AskedQuestion(id: "", text: title, options: options.filter { $0.id != "reply" }, multiple: false)] : questions
    }

    /// The body that answers the card. A plain question sends the chosen option
    /// or the words; a card with a list of questions sends one answer for each
    /// that got one.
    public func answerBody(chosen: [String: Set<String>], texts: [String: String], files: [AttachmentRef]) -> ApprovalDecisionRequest {
        let given = allQuestions.compactMap { q -> QuestionAnswer? in
            // In the order of the options, not of the clicks.
            let ids = q.options.map(\.id).filter { chosen[q.id]?.contains($0) == true }
            let text = (texts[q.id] ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            guard !ids.isEmpty || !text.isEmpty else { return nil }
            return QuestionAnswer(questionId: q.id, optionIds: ids.isEmpty ? nil : ids, text: text.isEmpty ? nil : text)
        }
        var body = questions.isEmpty ? ApprovalDecisionRequest(.answer, optionId: given.first?.optionIds?.first, answer: given.first?.text)
            : ApprovalDecisionRequest(.answer)
        if !questions.isEmpty { body.answers = given }
        if !files.isEmpty { body.attachments = files }
        return body
    }

    /// The email in `input`, when the user may change it here.
    public var editableEmail: EmailEdit? {
        guard editable == .email, let input else { return nil }
        func list(_ key: String) -> [String] { input[key]?.arrayValue?.compactMap(\.stringValue) ?? [] }
        return EmailEdit(to: list("to"), cc: list("cc"), bcc: list("bcc"), subject: input["subject"]?.stringValue ?? "", text: input["text"]?.stringValue ?? "",
                         files: emailFiles.map(\.id))
    }

    /// The files of that email: copies, made before the user was asked.
    public var emailFiles: [AttachmentRef] {
        guard editable == .email, let files = input?["files"]?.arrayValue else { return [] }
        return files.compactMap { file in
            guard let id = file["id"]?.stringValue else { return nil }
            return AttachmentRef(id: id, name: file["name"]?.stringValue ?? "", mimeType: file["mimeType"]?.stringValue ?? "",
                                 size: Int(file["size"]?.doubleValue ?? 0), url: file["url"]?.stringValue ?? "")
        }
    }

    /// The account an outgoing mail leaves from.
    public var emailFrom: String? { editable == .email ? input?["from"]?.stringValue : nil }

    /// Where answers to it go, when that is not the sender.
    public var emailReplyTo: String? { editable == .email ? input?["replyTo"]?.stringValue : nil }

    /// True for a request that needs its own look before "Allow all".
    public var isSerious: Bool { risk == .high || warnings.contains { $0.kind.isSerious } }
}

// MARK: - Expiry

/// How long a card stays open, in words.
public enum ApprovalExpiry {
    /// "12 min left", "3 h left", "Until Tue 09:15"; nil when it does not end.
    public static func text(_ expires: Date?, now: Date = .now, locale: Locale = .current, timeZone: TimeZone = .current) -> String? {
        guard let expires else { return nil }
        let left = expires.timeIntervalSince(now)
        switch left {
        case ...0: return String(localized: "Ending now")
        case ..<60: return String(localized: "Less than a minute left")
        case ..<3600: return String(localized: "\(Int(left / 60)) min left")
        case ..<(6 * 3600): 
            let h = Int(left / 3600), m = Int(left.truncatingRemainder(dividingBy: 3600) / 60)
            return m == 0 || h > 2 ? String(localized: "\(h) h left") : String(localized: "\(h) h \(m) min left")
        default:
            var style = Date.FormatStyle(date: .omitted, time: .shortened, locale: locale, timeZone: timeZone)
            if left > 12 * 3600 { style = style.weekday(.abbreviated) }
            return String(localized: "Open until \(expires.formatted(style))")
        }
    }

    /// The last minutes: the text gets a colour.
    public static func isClose(_ expires: Date?, now: Date = .now) -> Bool {
        expires.map { $0.timeIntervalSince(now) < 300 } ?? false
    }
}

// MARK: - Stacks

/// What a list of waiting cards shows: one card, or the requests of one bot
/// in one place (an agent often asks for several things at once).
public enum ApprovalGroup: Hashable, Identifiable, Sendable {
    case one(ApprovalRequest)
    case stack([ApprovalRequest])

    public var id: String {
        switch self {
        case .one(let a): return a.id
        case .stack(let list): return "stack-" + list[0].botId + list[0].threadId
        }
    }
    public var requests: [ApprovalRequest] {
        switch self {
        case .one(let a): return [a]
        case .stack(let list): return list
        }
    }

    /// Groups waiting requests, keeping the order of the list. Only yes/no
    /// requests of the same bot in the same thread join; a question or a
    /// secret needs an answer of its own. In a stack the oldest is first: the
    /// bot asked for it first.
    public static func groups(_ list: [ApprovalRequest]) -> [ApprovalGroup] {
        var byKey: [String: [ApprovalRequest]] = [:]
        for a in list where a.canStack { byKey[key(a), default: []].append(a) }
        var done: Set<String> = []
        return list.compactMap { a in
            guard a.canStack, let same = byKey[key(a)], same.count > 1 else { return .one(a) }
            guard done.insert(key(a)).inserted else { return nil }
            return .stack(same.sorted { ($0.createdAt, $0.id) < ($1.createdAt, $1.id) })
        }
    }

    private static func key(_ a: ApprovalRequest) -> String { a.botId + "/" + a.threadId }
}

/// Says when the requests of a stack are not alike, so that "Allow all" is
/// not one click for a file change and a payment.
public enum ApprovalMix {
    /// nil when all are alike and none is serious.
    public static func warning(_ list: [ApprovalRequest]) -> String? {
        let serious = list.filter(\.isSerious)
        guard !serious.isEmpty else {
            // Different risk without a specific reason still gets a word.
            return Set(list.map(\.risk)).count > 1 ? String(localized: "These requests do not carry the same risk.") : nil
        }
        // Every serious warning of every request counts: one `rm` among three
        // commands that read a secret must not stay unsaid.
        var counts: [(text: String, rank: Int, n: Int)] = []
        for a in serious {
            let found = a.warnings.filter(\.kind.isSerious).map { ($0.text, [.irreversible, .costs, .admin].contains($0.kind) ? 0 : 1) }
            for (text, rank) in found.isEmpty ? [(String(localized: "High risk"), 0)] : found {
                if let i = counts.firstIndex(where: { $0.text == text }) { counts[i].n += 1 } else { counts.append((text, rank, 1)) }
            }
        }
        // The worst first; what only one request does before what all do.
        counts.sort { ($0.rank, $0.n, $0.text) < ($1.rank, $1.n, $1.text) }
        var parts = counts.prefix(3).map { "\($0.n)× \($0.text)" }.joined(separator: ", ")
        if counts.count > 3 { parts = String(localized: "\(parts) and \(counts.count - 3) more") }
        if serious.count == list.count { return String(localized: "Look at these first: \(parts).") }
        return serious.count == 1 ? String(localized: "1 of these \(list.count) needs a closer look: \(parts).")
            : String(localized: "\(serious.count) of these \(list.count) need a closer look: \(parts).")
    }
}

// MARK: - Before and after

/// Lines of two texts side by side, for the before/after view.
public enum TextDiff {
    public enum Line: Hashable, Sendable {
        case same(String), removed(String), added(String)
        /// Unchanged lines that are left out.
        case gap(Int)
    }

    /// Above this many lines per side the middle is shown as replaced as a
    /// whole: the exact diff costs lines × lines.
    static let limit = 600

    /// - context: unchanged lines kept around a change.
    public static func lines(_ before: String, _ after: String, context: Int = 2) -> [Line] {
        var a = before.isEmpty ? [] : before.components(separatedBy: "\n")
        var b = after.isEmpty ? [] : after.components(separatedBy: "\n")
        // Equal lines at both ends need no diff; most changes are small.
        var head: [String] = [], tail: [String] = []
        while let x = a.first, x == b.first { head.append(x); a.removeFirst(); b.removeFirst() }
        while let x = a.last, x == b.last { tail.append(x); a.removeLast(); b.removeLast() }
        var out = head.map(Line.same)
        if a.count > limit || b.count > limit {
            out += a.map(Line.removed) + b.map(Line.added)
        } else {
            out += middle(a, b)
        }
        out += tail.reversed().map(Line.same)
        return fold(out, context: context)
    }

    private static func middle(_ a: [String], _ b: [String]) -> [Line] {
        guard !a.isEmpty, !b.isEmpty else { return a.map(Line.removed) + b.map(Line.added) }
        // Longest common subsequence.
        var t = [[Int]](repeating: [Int](repeating: 0, count: b.count + 1), count: a.count + 1)
        for i in stride(from: a.count - 1, through: 0, by: -1) {
            for j in stride(from: b.count - 1, through: 0, by: -1) {
                t[i][j] = a[i] == b[j] ? t[i + 1][j + 1] + 1 : max(t[i + 1][j], t[i][j + 1])
            }
        }
        var out: [Line] = [], i = 0, j = 0
        while i < a.count && j < b.count {
            if a[i] == b[j] { out.append(.same(a[i])); i += 1; j += 1 }
            else if t[i + 1][j] >= t[i][j + 1] { out.append(.removed(a[i])); i += 1 }
            else { out.append(.added(b[j])); j += 1 }
        }
        return out + a[i...].map(Line.removed) + b[j...].map(Line.added)
    }

    private static func fold(_ lines: [Line], context: Int) -> [Line] {
        func same(_ l: Line) -> Bool { if case .same = l { return true } else { return false } }
        guard let first = lines.firstIndex(where: { !same($0) }) else { return [] }
        var keep = [Bool](repeating: false, count: lines.count)
        for i in first..<lines.count where !same(lines[i]) {
            for k in max(0, i - context)...min(lines.count - 1, i + context) { keep[k] = true }
        }
        var out: [Line] = [], hidden = 0, held: Line?
        func flush() {
            // One left-out line takes as much room as the gap that names it.
            if hidden == 1, let held { out.append(held) } else if hidden > 0 { out.append(.gap(hidden)) }
            hidden = 0
        }
        for (i, l) in lines.enumerated() {
            if keep[i] { flush(); out.append(l) } else { hidden += 1; held = l }
        }
        flush()
        return out
    }
}
