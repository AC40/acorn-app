import Foundation

public enum TaskState: String, OpenEnum {
    case queued
    case running
    case waiting
    case done, failed, stopped
    public static var unknownValue: Self { .running }

    public var isOpen: Bool { self == .queued || self == .running || self == .waiting }

    public var label: String {
        switch self {
        case .queued: return String(localized: "Waiting for a free place")
        case .running: return String(localized: "Working")
        case .waiting: return String(localized: "Needs you")
        case .done: return String(localized: "Done")
        case .failed: return String(localized: "Failed")
        case .stopped: return String(localized: "Stopped")
        }
    }
}

public enum TaskKind: String, OpenEnum {
    case agent
    case command
    public static var unknownValue: Self { .agent }
}

public struct BotTask: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    @Lenient public var batchId: String
    public var botId: String
    @Lenient public var workerId: String
    public var groupId: String?
    public var threadId: String
    @Lenient public var cardItemId: String
    public var kind: TaskKind
    @Lenient public var title: String
    @Lenient public var prompt: String
    public var brain: Brain?
    @Lenient public var startedBy: String
    public var state: TaskState
    public var result: String?
    public var error: String?
    public var exitCode: Int?
    public var stoppedBy: String?
    public var createdAt: Date
    public var updatedAt: Date
    public var startedAt: Date?
    public var finishedAt: Date?
    public var activity: String?
    @Lenient public var steps: Int
    public var approvalId: String?
    public var canSteer: Bool?
    public var usage: TaskUsage?

    public var startedByUser: Bool { startedBy == "user" }

    public var line: String {
        switch state {
        case .queued: return state.label
        case .waiting: return String(localized: "Needs your answer")
        case .running: return Self.firstLine(activity) ?? String(localized: "Starting…")
        case .done: return (kind == .command ? Self.lastLine(result) : Self.firstLine(result)?.replacingOccurrences(of: "`", with: "")) ?? String(localized: "Done")
        case .failed: return Self.firstLine(error) ?? (exitCode.map { String(localized: "Ended with code \($0)") } ?? String(localized: "Failed"))
        case .stopped: return stoppedBy == "bot" ? String(localized: "Stopped by the bot") : String(localized: "Stopped by you")
        }
    }

    public func duration(now: Date = Date()) -> TimeInterval? {
        startedAt.map { max(0, (finishedAt ?? now).timeIntervalSince($0)) }
    }

    static func lastLine(_ text: String?) -> String? {
        text?.split(whereSeparator: \.isNewline).last { $0.contains { $0.isLetter || $0.isNumber } }?.trimmingCharacters(in: .whitespaces)
    }

    static func firstLine(_ text: String?) -> String? {
        guard let text else { return nil }
        for raw in text.split(whereSeparator: \.isNewline) {
            let line = raw.drop { "#>*-| `".contains($0) }.replacingOccurrences(of: "**", with: "").trimmingCharacters(in: .whitespaces)
            if line.contains(where: { $0.isLetter || $0.isNumber }) { return line }
        }
        return nil
    }
}

public struct TaskUsage: Codable, Hashable, Sendable {
    @Lenient public var inputTokens: Int
    @Lenient public var outputTokens: Int
    @Lenient public var costUsd: Double
}

public struct TasksCardData: Codable, Hashable, Sendable {
    public var batchId: String
    @Lenient public var taskIds: [String]
}

public struct TaskResultsData: Codable, Hashable, Sendable {
    @Lenient public var batchId: String
    @Lenient public var taskIds: [String]
    @Lenient public var done: Int
    @Lenient public var failed: Int
    @Lenient public var stopped: Int
    public var routine: TaskRoutine?
}

public struct TaskRoutine: Codable, Hashable, Sendable {
    @Lenient public var id: String
    @Lenient public var name: String
    @Lenient public var runId: String
    @Lenient public var beside: Bool
}
