import Foundation

public enum TaskState: String, OpenEnum {
    /// Waits for a free place.
    case queued
    case running
    /// Needs the user: an approval or a question.
    case waiting
    case done, failed, stopped
    public static var unknownValue: Self { .running }

    public var isOpen: Bool { self == .queued || self == .running || self == .waiting }

    /// One word for a row.
    public var label: String {
        switch self {
        case .queued: return "Waiting for a free place"
        case .running: return "Working"
        case .waiting: return "Needs you"
        case .done: return "Done"
        case .failed: return "Failed"
        case .stopped: return "Stopped"
        }
    }
}

public enum TaskKind: String, OpenEnum {
    /// A brain works on a prompt.
    case agent
    /// A shell command runs.
    case command
    public static var unknownValue: Self { .agent }
}

/// One background job of a bot, with a thread of its own. (Named `BotTask`:
/// `Task` is Swift's own.)
public struct BotTask: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    @Lenient public var batchId: String
    /// The bot whose chat the task belongs to.
    public var botId: String
    /// The bot that does the work.
    @Lenient public var workerId: String
    public var groupId: String?
    public var threadId: String
    @Lenient public var cardItemId: String
    public var kind: TaskKind
    @Lenient public var title: String
    /// What it was asked, or the command.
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
    /// What it does now, or did last.
    public var activity: String?
    @Lenient public var steps: Int
    public var approvalId: String?
    public var canSteer: Bool?
    /// Only on a single read (`GET /api/tasks/{id}`).
    public var usage: TaskUsage?

    public var startedByUser: Bool { startedBy == "user" }

    /// The one line under the title: what it does now, or how it ended.
    public var line: String {
        switch state {
        case .queued: return state.label
        case .waiting: return "Needs your answer"
        case .running: return Self.firstLine(activity) ?? "Starting…"
        // A command says how it went in its last line, an answer in its first.
        case .done: return (kind == .command ? Self.lastLine(result) : Self.firstLine(result)?.replacingOccurrences(of: "`", with: "")) ?? "Done"
        case .failed: return Self.firstLine(error) ?? (exitCode.map { "Ended with code \($0)" } ?? "Failed")
        case .stopped: return stoppedBy == "bot" ? "Stopped by the bot" : "Stopped by you"
        }
    }

    /// How long it has worked, or worked in all. Nil before it starts.
    public func duration(now: Date = Date()) -> TimeInterval? {
        startedAt.map { max(0, (finishedAt ?? now).timeIntervalSince($0)) }
    }

    /// The last line with words, as it was printed.
    static func lastLine(_ text: String?) -> String? {
        text?.split(whereSeparator: \.isNewline).last { $0.contains { $0.isLetter || $0.isNumber } }?.trimmingCharacters(in: .whitespaces)
    }

    /// The first line with words, without Markdown marks at its start.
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

/// `data` of a `tasks` item: the card of a batch.
public struct TasksCardData: Codable, Hashable, Sendable {
    public var batchId: String
    @Lenient public var taskIds: [String]
    @Lenient public var startedBy: String
}

/// `data` of a `task_results` item: the bot reads the results.
public struct TaskResultsData: Codable, Hashable, Sendable {
    @Lenient public var batchId: String
    @Lenient public var taskIds: [String]
    @Lenient public var done: Int
    @Lenient public var failed: Int
    @Lenient public var stopped: Int
    /// The routine run the results belong to.
    public var routine: TaskRoutine?
}

public struct TaskRoutine: Codable, Hashable, Sendable {
    @Lenient public var id: String
    @Lenient public var name: String
    @Lenient public var runId: String
    /// The run has its own session beside the chat.
    @Lenient public var beside: Bool
}

/// `POST /api/tasks`: the user starts a task.
public struct TaskInput: Encodable, Sendable {
    public var botId: String
    public var prompt: String
    public var title: String?
    /// Gives the task the recent chat (the server's default: true).
    public var withChat: Bool?
    public var attachments: [AttachmentRef]?
    public var mentions: [Mention]?
    public init(botId: String, prompt: String, title: String? = nil, withChat: Bool? = nil,
                attachments: [AttachmentRef] = [], mentions: [Mention] = []) {
        self.attachments = attachments.isEmpty ? nil : attachments
        let known = mentions.filter { $0.kind != .unknown }
        self.mentions = known.isEmpty ? nil : known
        self.botId = botId
        self.prompt = prompt
        self.title = title
        self.withChat = withChat
    }
}
