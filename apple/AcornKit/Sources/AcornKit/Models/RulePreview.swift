import Foundation

public struct RulePreview: Codable, Hashable, Sendable {
    @Lenient public var days: Int
    @Lenient public var matched: Int
    @Lenient public var requests: [PastRequest]
    @Lenient public var unclear: Int
    @Lenient public var unlisted: Bool

    public var headline: String {
        switch matched {
        case 0: String(localized: "Would have matched nothing in the last \(days) days")
        case 1: String(localized: "Would have matched 1 request in the last \(days) days")
        default: String(localized: "Would have matched \(matched) requests in the last \(days) days")
        }
    }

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
    @Lenient public var asked: Bool

    public var what: String { preview?.nonEmptyLine ?? (summary.isEmpty ? title : summary) }
    public var isCommand: Bool { kind == "execute" && preview?.nonEmptyLine != nil }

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
