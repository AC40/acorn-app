import SwiftUI

public struct ThreadDisplay: Equatable, Sendable {
    public enum ToolCalls: String, CaseIterable, Identifiable, Sendable {
        case steps
        case line
        case hidden

        public var id: String { rawValue }
        public var title: String {
            switch self {
            case .steps: return String(localized: "Every step")
            case .line: return String(localized: "One line")
            case .hidden: return String(localized: "Hidden")
            }
        }
    }

    public var toolCalls: ToolCalls = .steps
    public var showsThinking = true
    public var summaryTime = true
    public var summaryTools = true
    public var summaryModel = true
    public var summaryTokens = true

    public init() {}

    public var showsSummary: Bool { summaryTime || summaryTools || summaryModel || summaryTokens }

    public static let key = "threadDisplay"
}

extension ThreadDisplay: RawRepresentable {
    public init?(rawValue: String) {
        self.init()
        for part in rawValue.split(separator: ";") {
            let pair = part.split(separator: "=", maxSplits: 1).map(String.init)
            guard pair.count == 2 else { continue }
            let on = pair[1] == "1"
            switch pair[0] {
            case "tools": toolCalls = ToolCalls(rawValue: pair[1]) ?? .steps
            case "thinking": showsThinking = on
            case "time": summaryTime = on
            case "count": summaryTools = on
            case "model": summaryModel = on
            case "tokens": summaryTokens = on
            default: break
            }
        }
    }

    public var rawValue: String {
        func bit(_ on: Bool) -> String { on ? "1" : "0" }
        return "tools=\(toolCalls.rawValue);thinking=\(bit(showsThinking));time=\(bit(summaryTime));count=\(bit(summaryTools));model=\(bit(summaryModel));tokens=\(bit(summaryTokens))"
    }
}
