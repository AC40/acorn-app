import Foundation

public enum Risk: String, OpenEnum {
    case low, medium, high
    public static var unknownValue: Self { .medium }
}

public enum ApprovalState: String, OpenEnum {
    case pending, allowed, denied, expired, cancelled
    public static var unknownValue: Self { .pending }
}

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

public enum ApprovalKind: String, OpenEnum {
    case question
    case secretRequest = "secret_request"
    case execute, apple, mail
    case mcp
    case edit, read, delete, move, search, fetch
    case site
    case other
    public static var unknownValue: Self { .other }
}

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
    public var answer: String?

    public var expiresAt: Date?
    public var summary: String?
    public var reason: String?
    public var because: ApprovalBecause?
    @Lenient public var warnings: [ApprovalWarning]
    @Lenient public var changes: [ApprovalChange]
    public var shownInFull: Bool?
    @Lenient public var ruleChoices: [RuleChoice]
    @Lenient public var endChoices: [RuleEndChoice]
    public var ruleEnd: String?
    public var suggestion: RuleSuggestion?
    @Lenient public var questions: [AskedQuestion]
    public var secretRequest: SecretAsk?
    @Lenient public var editable: ApprovalEditable
    @Lenient public var edits: [ApprovalChange]
    @Lenient public var attachments: [AttachmentRef]
    public var askedAgainAt: Date?
    public var review: ApprovalReview?
    @Lenient public var outside: [String]
    public var overruledBy: String?

    public var isQuestion: Bool { kind == .question }
}

public enum ApprovalDecision: String, Codable, Hashable, Sendable {
    case allowOnce = "allow_once"
    case allowAlways = "allow_always"
    case deny
    case denyAlways = "deny_always"
    case answer
}

public struct ApprovalDecisionRequest: Codable, Hashable, Sendable {
    public var decision: String
    public var note: String?
    public var scope: RuleScope?
    public var email: EmailEdit?
    public var answers: [QuestionAnswer]?
    public var attachments: [AttachmentRef]?

    public init(decision: String, note: String? = nil) {
        self.decision = decision
        self.note = note
    }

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
    public var end: String?
    public init(botId: String?, match: RuleMatch, action: RuleAction, description: String, end: String? = nil) {
        self.end = end
        self.botId = botId
        self.match = match
        self.action = action
        self.description = description
    }
}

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

public struct ApprovalWarning: Codable, Hashable, Sendable {
    public enum Kind: String, OpenEnum {
        case irreversible, sends, costs, leaves, secret, admin, other
        public static var unknownValue: Self { .other }
        public var isSerious: Bool { self != .leaves && self != .other }
    }
    public var kind: Kind
    public var text: String
}

public struct ApprovalChange: Codable, Hashable, Sendable {
    public var label: String
    @Lenient public var before: String
    @Lenient public var after: String
}

public struct RuleChoice: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var title: String
    public var detail: String?
    public var match: RuleMatch
    @Lenient public var wide: Bool
    @Lenient public var allBots: Bool
}

public struct RuleScope: Codable, Hashable, Sendable {
    public var choice: String
    public var allBots: Bool
    public var end: String?
    public init(choice: String, allBots: Bool = false, end: String? = nil) {
        self.choice = choice
        self.allBots = allBots
        self.end = end
    }
}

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

public struct SecretAsk: Codable, Hashable, Sendable {
    public var name: String
    public var label: String?
    public var url: String?
    @Lenient public var replaces: Bool
}

public struct EmailEdit: Codable, Hashable, Sendable {
    public var to: [String]
    public var cc: [String]
    public var bcc: [String]
    public var subject: String
    public var text: String
    public var files: [String]
    public init(to: [String], cc: [String] = [], bcc: [String] = [], subject: String, text: String, files: [String] = []) {
        self.to = to
        self.cc = cc
        self.bcc = bcc
        self.files = files
        self.subject = subject
        self.text = text
    }

    public static func addresses(_ field: String) -> [String] {
        field.split { $0 == "," || $0 == ";" || $0.isNewline }.map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
    }
}

public struct ApprovalSettings: Codable, Hashable, Sendable {
    public var waitSeconds: Int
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

public protocol BotAction {
    var kind: ApprovalKind { get }
    var server: String? { get }
    var tool: String? { get }
    var title: String { get }
    var summary: String? { get }
    var preview: String? { get }
}

extension BotAction {
    public var wish: String {
        if let summary, !summary.isEmpty { return summary }
        return ToolTitle.approvalTitle(title, server: server, tool: tool).afterOtherWords
    }

    public var extraPreview: String? {
        guard let p = preview?.trimmingCharacters(in: .whitespacesAndNewlines), !p.isEmpty else { return nil }
        guard isCommand || !(wish.contains(p) || wish.contains(ToolTitle.shortPath(p))) else { return nil }
        return p
    }

    public var isCommand: Bool { kind == .execute || tool == "computer_shell" || tool == "computer_applescript" }
}

extension ApprovalRequest: BotAction {
    public var isSecretRequest: Bool { kind == .secretRequest }
    static let toolsWithALastingYes: Set<String> = ["routine_watch_command", "routine_event"]

    public var lasts: Bool {
        kind == .site || server == "acorn" && Self.toolsWithALastingYes.contains(tool ?? "")
    }
    public var isPermission: Bool { !isQuestion && !isSecretRequest }

    public var sendsText: Bool { editable == .email || (kind == .apple && tool?.hasSuffix("_send") == true) }

    public var showsEverything: Bool { shownInFull ?? isCommand }

    private var changesAcorn: Bool { server == "acorn" && kind == .other && tool?.hasPrefix("computer_") != true }

    public var canBeAllowedOutsideTheApp: Bool {
        isPermission && state == .pending && risk != .high && !lasts && !sendsText && changes.isEmpty && !changesAcorn && showsEverything
            && review?.decision != .deny && !options.contains { $0.kind == .answer || $0.kind == .other }
    }

    public var canStack: Bool { isPermission && state == .pending && !sendsText }

    public var canAskAgain: Bool { (state == .expired || state == .cancelled) && askedAgainAt == nil }

    public var allQuestions: [AskedQuestion] {
        questions.isEmpty ? [AskedQuestion(id: "", text: title, options: options.filter { $0.id != "reply" }, multiple: false)] : questions
    }

    public func answerBody(chosen: [String: Set<String>], texts: [String: String], files: [AttachmentRef]) -> ApprovalDecisionRequest {
        let given = allQuestions.compactMap { q -> QuestionAnswer? in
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

    public var editableEmail: EmailEdit? {
        guard editable == .email, let input else { return nil }
        func list(_ key: String) -> [String] { input[key]?.arrayValue?.compactMap(\.stringValue) ?? [] }
        return EmailEdit(to: list("to"), cc: list("cc"), bcc: list("bcc"), subject: input["subject"]?.stringValue ?? "", text: input["text"]?.stringValue ?? "",
                         files: emailFiles.map(\.id))
    }

    public var emailFiles: [AttachmentRef] {
        guard editable == .email, let files = input?["files"]?.arrayValue else { return [] }
        return files.compactMap { file in
            guard let id = file["id"]?.stringValue else { return nil }
            return AttachmentRef(id: id, name: file["name"]?.stringValue ?? "", mimeType: file["mimeType"]?.stringValue ?? "",
                                 size: Int(file["size"]?.doubleValue ?? 0), url: file["url"]?.stringValue ?? "")
        }
    }

    public var emailFrom: String? { editable == .email ? input?["from"]?.stringValue : nil }

    public var emailReplyTo: String? { editable == .email ? input?["replyTo"]?.stringValue : nil }

    public var isSerious: Bool { risk == .high || warnings.contains { $0.kind.isSerious } }
}

public enum ApprovalExpiry {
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

    public static func isClose(_ expires: Date?, now: Date = .now) -> Bool {
        expires.map { $0.timeIntervalSince(now) < 300 } ?? false
    }
}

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

    public static func groups(_ list: [ApprovalRequest], apart: Set<String> = []) -> [ApprovalGroup] {
        var byKey: [String: [ApprovalRequest]] = [:]
        for a in list where a.canStack && !apart.contains(a.id) { byKey[key(a), default: []].append(a) }
        var done: Set<String> = []
        return list.compactMap { a in
            guard a.canStack, !apart.contains(a.id), let same = byKey[key(a)], same.count > 1 else { return .one(a) }
            guard done.insert(key(a)).inserted else { return nil }
            return .stack(same.sorted { ($0.createdAt, $0.id) < ($1.createdAt, $1.id) })
        }
    }

    private static func key(_ a: ApprovalRequest) -> String { a.botId + "/" + a.threadId }
}

public enum ApprovalMix {
    public static func warning(_ list: [ApprovalRequest]) -> String? {
        let serious = list.filter(\.isSerious)
        guard !serious.isEmpty else {
            return Set(list.map(\.risk)).count > 1 ? String(localized: "These requests do not carry the same risk.") : nil
        }
        var counts: [(text: String, rank: Int, n: Int)] = []
        for a in serious {
            let found = a.warnings.filter(\.kind.isSerious).map { ($0.text, [.irreversible, .costs, .admin].contains($0.kind) ? 0 : 1) }
            for (text, rank) in found.isEmpty ? [(String(localized: "High risk"), 0)] : found {
                if let i = counts.firstIndex(where: { $0.text == text }) { counts[i].n += 1 } else { counts.append((text, rank, 1)) }
            }
        }
        counts.sort { ($0.rank, $0.n, $0.text) < ($1.rank, $1.n, $1.text) }
        var parts = counts.prefix(3).map { "\($0.n)× \($0.text)" }.joined(separator: ", ")
        if counts.count > 3 { parts = String(localized: "\(parts) and \(counts.count - 3) more") }
        if serious.count == list.count { return String(localized: "Look at these first: \(parts).") }
        return serious.count == 1 ? String(localized: "1 of these \(list.count) needs a closer look: \(parts).")
            : String(localized: "\(serious.count) of these \(list.count) need a closer look: \(parts).")
    }
}

public enum TextDiff {
    public enum Line: Hashable, Sendable {
        case same(String), removed(String), added(String)
        case gap(Int)
    }

    static let limit = 600

    public static func lines(_ before: String, _ after: String, context: Int = 2) -> [Line] {
        var a = before.isEmpty ? [] : before.components(separatedBy: "\n")
        var b = after.isEmpty ? [] : after.components(separatedBy: "\n")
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
