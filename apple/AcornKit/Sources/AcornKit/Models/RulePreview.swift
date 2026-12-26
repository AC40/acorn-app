import Foundation

/// What a rule would have matched in the last days (`POST /api/approval-rules/preview`).
public struct RulePreview: Codable, Hashable, Sendable {
    @Lenient public var days: Int
    @Lenient public var matched: Int
    /// The newest of them.
    @Lenient public var requests: [PastRequest]
    /// Requests that were too long to be kept in full: nobody can say.
    @Lenient public var unclear: Int
    /// The rule also covers reading or searching, which Acorn does not list.
    @Lenient public var unlisted: Bool

    public var headline: String {
        switch matched {
        case 0: String(localized: "Would have matched nothing in the last \(days) days")
        case 1: String(localized: "Would have matched 1 request in the last \(days) days")
        default: String(localized: "Would have matched \(matched) requests in the last \(days) days")
        }
    }

    /// What the number leaves out; nil when it leaves out nothing.
    public var gaps: String? {
        var parts: [String] = []
        if unclear > 0 {
            parts.append(unclear == 1 ? String(localized: "1 long request was not kept in full, so Acorn can't tell if the rule matches it.") : String(localized: "\(unclear) long requests were not kept in full, so Acorn can't tell if the rule matches them."))
        }
        if unlisted { parts.append(String(localized: "Reading and searching don't count here: Acorn keeps no list of them.")) }
        return parts.isEmpty ? nil : parts.joined(separator: " ")
    }
}

public struct PastRequest: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var at: Date
    @Lenient public var botId: String
    @Lenient public var kind: String
    @Lenient public var title: String
    @Lenient public var summary: String
    public var preview: String?
    @Lenient public var state: ApprovalState
    /// There was a card for it.
    @Lenient public var asked: Bool

    /// The command, the address or the file; else the sentence.
    public var what: String { preview?.nonEmptyLine ?? (summary.isEmpty ? title : summary) }
    public var isCommand: Bool { kind == "execute" && preview?.nonEmptyLine != nil }

    /// "Asked you · allowed".
    public var outcome: String {
        let end: String = switch state {
        case .allowed: String(localized: "allowed")
        case .denied: String(localized: "denied")
        case .expired: String(localized: "no answer")
        case .cancelled: String(localized: "canceled")
        case .pending: String(localized: "still open")
        }
        return (asked ? String(localized: "Asked you") : String(localized: "Did not ask")) + " · " + end
    }
}

private extension String {
    var nonEmptyLine: String? {
        split(whereSeparator: \.isNewline).lazy.map { $0.trimmingCharacters(in: .whitespaces) }.first { !$0.isEmpty }
    }
}
