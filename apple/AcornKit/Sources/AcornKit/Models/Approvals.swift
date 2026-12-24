import Foundation

// What an approval card shows besides the bare request ("ApprovalDetails" in
// docs/PROTOCOL.md), and the logic behind the cards. Everything is optional:
// an older server does not send it.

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
    public init(choice: String, allBots: Bool = false) {
        self.choice = choice
        self.allBots = allBots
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
    public var subject: String
    public var text: String
    public init(to: [String], cc: [String] = [], subject: String, text: String) {
        self.to = to
        self.cc = cc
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
    public init(waitSeconds: Int) { self.waitSeconds = waitSeconds }

    public static let choices = [1800, 7200, 28800, 86400, 0]

    public static func title(_ seconds: Int) -> String {
        switch seconds {
        case 0: return "Until answered"
        case ..<3600: return "\(seconds / 60) minutes"
        case 3600: return "1 hour"
        default: return "\(seconds / 3600) hours"
        }
    }
}

extension ApprovalRequest {
    /// The bot needs a secret: a secure field, never a yes.
    public var isSecretRequest: Bool { kind == "secret_request" }
    /// A yes/no request, not a question and not a secret request.
    public var isPermission: Bool { !isQuestion && !isSecretRequest }
    /// The server says what the card needs (older ones send only title, preview and risk).
    public var hasDetails: Bool { summary?.isEmpty == false }

    /// Finishes "<Bot> wants to …", with the old title as a fallback.
    public var wish: String {
        if let summary, !summary.isEmpty { return summary }
        return ToolTitle.approvalTitle(title, server: server, tool: tool).lowercasedFirstLetter
    }

    /// The preview when it says more than the sentence already does.
    public var extraPreview: String? {
        guard let p = preview?.trimmingCharacters(in: .whitespacesAndNewlines), !p.isEmpty else { return nil }
        guard isCommand || !(wish.contains(p) || wish.contains(ToolTitle.shortPath(p))) else { return nil }
        return p
    }

    public var isCommand: Bool { kind == "execute" || tool == "computer_shell" || tool == "computer_applescript" }

    /// A mail or message to people. It goes out only after its whole text was
    /// on screen: not from a notification and not with "Allow all".
    public var sendsText: Bool { editable == "email" || (kind == "apple" && tool?.hasSuffix("_send") == true) }

    /// May wait in one card with others of the bot.
    public var canStack: Bool { isPermission && state == .pending && !sendsText }

    /// "Always allow" is there: the server offers a rule, or is too old to say.
    public var canAlwaysAllow: Bool { isPermission && (hasDetails ? !ruleChoices.isEmpty : true) }

    /// Ended without an answer, and not yet given back to the bot.
    public var canAskAgain: Bool { (state == .expired || state == .cancelled) && askedAgainAt == nil }

    /// The questions of the card; a plain question counts as one.
    public var allQuestions: [AskedQuestion] {
        questions.isEmpty ? [AskedQuestion(id: "", text: title, options: options.filter { $0.id != "reply" }, multiple: false)] : questions
    }

    /// The email in `input`, when the user may change it here.
    public var editableEmail: EmailEdit? {
        guard editable == "email", let input else { return nil }
        func list(_ key: String) -> [String] { input[key]?.arrayValue?.compactMap(\.stringValue) ?? [] }
        return EmailEdit(to: list("to"), cc: list("cc"), subject: input["subject"]?.stringValue ?? "", text: input["text"]?.stringValue ?? "")
    }

    /// The account an outgoing mail leaves from.
    public var emailFrom: String? { editable == "email" ? input?["from"]?.stringValue : nil }

    /// True for a request that needs its own look before "Allow all".
    public var isSerious: Bool { risk == .high || warnings.contains { $0.kind.isSerious } }
}

extension String {
    var lowercasedFirstLetter: String {
        // "GitHub issue" and "HTTP request" keep their capitals.
        guard let first, dropFirst().first?.isUppercase != true else { return self }
        return first.lowercased() + dropFirst()
    }
}

// MARK: - Expiry

/// How long a card stays open, in words.
public enum ApprovalExpiry {
    /// "12 min left", "3 h left", "Until Tue 09:15"; nil when it does not end.
    public static func text(_ expires: Date?, now: Date = .now, locale: Locale = .current, timeZone: TimeZone = .current) -> String? {
        guard let expires else { return nil }
        let left = expires.timeIntervalSince(now)
        switch left {
        case ...0: return "Ending now"
        case ..<60: return "Less than a minute left"
        case ..<3600: return "\(Int(left / 60)) min left"
        case ..<(6 * 3600): 
            let h = Int(left / 3600), m = Int(left.truncatingRemainder(dividingBy: 3600) / 60)
            return m == 0 || h > 2 ? "\(h) h left" : "\(h) h \(m) min left"
        default:
            var style = Date.FormatStyle(date: .omitted, time: .shortened, locale: locale, timeZone: timeZone)
            if left > 12 * 3600 { style = style.weekday(.abbreviated) }
            return "Open until \(expires.formatted(style))"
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
            return Set(list.map(\.risk)).count > 1 ? "These requests do not carry the same risk." : nil
        }
        // Every serious warning of every request counts: one `rm` among three
        // commands that read a secret must not stay unsaid.
        var counts: [(text: String, rank: Int, n: Int)] = []
        for a in serious {
            let found = a.warnings.filter(\.kind.isSerious).map { ($0.text, [.irreversible, .costs, .admin].contains($0.kind) ? 0 : 1) }
            for (text, rank) in found.isEmpty ? [("High risk", 0)] : found {
                if let i = counts.firstIndex(where: { $0.text == text }) { counts[i].n += 1 } else { counts.append((text, rank, 1)) }
            }
        }
        // The worst first; what only one request does before what all do.
        counts.sort { ($0.rank, $0.n, $0.text) < ($1.rank, $1.n, $1.text) }
        var parts = counts.prefix(3).map { "\($0.n)× \($0.text)" }.joined(separator: ", ")
        if counts.count > 3 { parts += " and \(counts.count - 3) more" }
        let head = serious.count == list.count ? "Look at these first" : "\(serious.count) of these \(list.count) \(serious.count == 1 ? "needs" : "need") a closer look"
        return "\(head): \(parts)."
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
