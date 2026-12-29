import Foundation

public enum ItemKind: String, OpenEnum {
    case userMessage = "user_message"
    case assistantMessage = "assistant_message"
    case thinking
    case toolCall = "tool_call"
    case approval
    case plan
    case botMessage = "bot_message"
    case routineRun = "routine_run"
    case handoff
    case compaction
    case system
    case error
    case turnSummary = "turn_summary"
    case files
    case page
    case signIn = "sign_in"
    case routineNotice = "routine_notice"
    case routineSuggestion = "routine_suggestion"
    case tasks
    case taskResults = "task_results"
    case meeting
    case unknown
    public static var unknownValue: Self { .unknown }
}

public enum ItemStatus: String, OpenEnum {
    case queued, streaming, done, error, cancelled
    public static var unknownValue: Self { .done }
}

public enum AuthorType: String, OpenEnum {
    case user, bot, system, routine
    public static var unknownValue: Self { .system }
}

public struct Author: Codable, Hashable, Sendable {
    public var type: AuthorType
    public var id: String?
    public var name: String?

    public init(type: AuthorType, id: String? = nil, name: String? = nil) {
        self.type = type
        self.id = id
        self.name = name
    }
}

public struct AttachmentRef: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    @Lenient public var mimeType: String
    @Lenient public var size: Int
    @Lenient public var url: String

    public init(id: String, name: String, mimeType: String, size: Int, url: String) {
        self.id = id
        self.name = name
        self.mimeType = mimeType
        self.size = size
        self.url = url
    }

    public var isImage: Bool { mimeType.hasPrefix("image/") }
}

public struct Item: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var threadId: String
    public var seq: Int
    public var turnId: String?
    public var kind: ItemKind
    public var author: Author
    public var createdAt: Date
    public var updatedAt: Date
    public var status: ItemStatus
    public var text: String?
    public var data: JSONValue? {
        didSet { payload = ItemPayload(kind: kind, data: data) }
    }
    public var reactions: [Reaction] = []

    public private(set) var payload: ItemPayload

    public init(id: String, threadId: String, seq: Int, turnId: String? = nil, kind: ItemKind, author: Author, createdAt: Date, updatedAt: Date? = nil,
                status: ItemStatus, text: String? = nil, data: JSONValue? = nil, reactions: [Reaction] = []) {
        self.id = id
        self.threadId = threadId
        self.seq = seq
        self.turnId = turnId
        self.kind = kind
        self.author = author
        self.createdAt = createdAt
        self.updatedAt = updatedAt ?? createdAt
        self.status = status
        self.text = text
        self.data = data
        self.reactions = reactions
        self.payload = ItemPayload(kind: kind, data: data)
    }

    public var isLocal: Bool { id.hasPrefix(Self.localPrefix) }
    public var idKeptWhenSent: String { clientId ?? id }
    static func localId(_ clientId: String) -> String { localPrefix + clientId }
    private static let localPrefix = "local-"

    enum CodingKeys: String, CodingKey { case id, threadId, seq, turnId, kind, author, createdAt, updatedAt, status, text, data, reactions }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        threadId = try c.decode(String.self, forKey: .threadId)
        seq = try c.decode(Int.self, forKey: .seq)
        turnId = try c.decodeIfPresent(String.self, forKey: .turnId)
        kind = try c.decode(ItemKind.self, forKey: .kind)
        author = try c.decode(Lenient<Author?>.self, forKey: .author).wrappedValue ?? Author(type: .system)
        createdAt = try c.decode(Date.self, forKey: .createdAt)
        updatedAt = try c.decodeIfPresent(Date.self, forKey: .updatedAt) ?? createdAt
        status = try c.decodeIfPresent(ItemStatus.self, forKey: .status) ?? .done
        text = try c.decodeIfPresent(String.self, forKey: .text)
        data = try c.decodeIfPresent(JSONValue.self, forKey: .data)
        reactions = try c.decode(Lenient<[Reaction]>.self, forKey: .reactions).wrappedValue
        payload = ItemPayload(kind: kind, data: data)
    }

    public func encode(to encoder: any Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(id, forKey: .id)
        try c.encode(threadId, forKey: .threadId)
        try c.encode(seq, forKey: .seq)
        try c.encode(turnId, forKey: .turnId)
        try c.encode(kind, forKey: .kind)
        try c.encode(author, forKey: .author)
        try c.encode(createdAt, forKey: .createdAt)
        try c.encode(updatedAt, forKey: .updatedAt)
        try c.encode(status, forKey: .status)
        try c.encode(text, forKey: .text)
        try c.encode(data, forKey: .data)
        if !reactions.isEmpty { try c.encode(reactions, forKey: .reactions) }
    }

    public var isActive: Bool { status == .streaming || status == .queued }
}

public enum ItemPayload: Hashable, Sendable {
    case userMessage(UserMessageData)
    case assistantMessage
    case thinking
    case toolCall(ToolCallData)
    case approval(ApprovalRequest)
    case plan(PlanData)
    case botMessage(BotMessageData)
    case routineRun(RoutineRunData)
    case handoff(HandoffData)
    case compaction(CompactionData)
    case system(SystemData)
    case error(ErrorData)
    case turnSummary(TurnSummaryData)
    case files(FilesData)
    case page(PageCardData)
    case signIn(SignInCardData)
    case routineNotice(RoutineNoticeData)
    case routineSuggestion(RoutineSuggestionData)
    case tasks(TasksCardData)
    case taskResults(TaskResultsData)
    case meeting(MeetingCardData)
    case unknown

    public init(kind: ItemKind, data: JSONValue?) {
        let d = data ?? .object([:])
        func dec<T: Decodable>(_ t: T.Type) -> T? {
            do { return try d.decode(T.self) } catch {
                UnreadParts.note(error, reading: T.self)
                return nil
            }
        }
        switch kind {
        case .userMessage: self = .userMessage(dec(UserMessageData.self) ?? UserMessageData())
        case .assistantMessage: self = .assistantMessage
        case .thinking: self = .thinking
        case .toolCall: self = dec(ToolCallData.self).map(ItemPayload.toolCall) ?? .unknown
        case .approval: self = dec(ApprovalRequest.self).map(ItemPayload.approval) ?? .unknown
        case .plan: self = .plan(dec(PlanData.self) ?? PlanData(entries: []))
        case .botMessage: self = dec(BotMessageData.self).map(ItemPayload.botMessage) ?? .unknown
        case .routineRun: self = dec(RoutineRunData.self).map(ItemPayload.routineRun) ?? .unknown
        case .handoff: self = dec(HandoffData.self).map(ItemPayload.handoff) ?? .unknown
        case .compaction: self = .compaction(dec(CompactionData.self) ?? CompactionData(reason: .unknown))
        case .system: self = .system(dec(SystemData.self) ?? SystemData(level: .info, code: nil))
        case .error: self = .error(dec(ErrorData.self) ?? ErrorData(code: nil, hint: nil))
        case .turnSummary: self = dec(TurnSummaryData.self).map(ItemPayload.turnSummary) ?? .unknown
        case .files: self = dec(FilesData.self).map(ItemPayload.files) ?? .unknown
        case .page: self = dec(PageCardData.self).map(ItemPayload.page) ?? .unknown
        case .signIn: self = dec(SignInCardData.self).map(ItemPayload.signIn) ?? .unknown
        case .routineNotice: self = dec(RoutineNoticeData.self).map(ItemPayload.routineNotice) ?? .unknown
        case .routineSuggestion: self = dec(RoutineSuggestionData.self).map(ItemPayload.routineSuggestion) ?? .unknown
        case .tasks: self = dec(TasksCardData.self).map(ItemPayload.tasks) ?? .unknown
        case .taskResults: self = dec(TaskResultsData.self).map(ItemPayload.taskResults) ?? .unknown
        case .meeting: self = dec(MeetingCardData.self).map(ItemPayload.meeting) ?? .unknown
        case .unknown: self = .unknown
        }
    }
}

public struct UserMessageData: Codable, Hashable, Sendable {
    @Lenient public var attachments: [AttachmentRef]
    @Lenient public var voice: Bool
    @Lenient public var mentions: [Mention]
    public var clientId: String?
    public var replyTo: ReplyRef?
    @Lenient public var quotes: [MessageQuote]
    public var source: MessageSource?
    @Lenient public var steered: Bool
    public var editedAt: Date?
    public var side: String?
    public var local: LocalSend?
    public init(attachments: [AttachmentRef] = [], voice: Bool = false, mentions: [Mention] = [], clientId: String? = nil,
                replyTo: ReplyRef? = nil, quotes: [MessageQuote] = [], source: MessageSource? = nil, steered: Bool = false, editedAt: Date? = nil,
                local: LocalSend? = nil) {
        self.attachments = attachments
        self.voice = voice
        self.mentions = mentions
        self.clientId = clientId
        self.replyTo = replyTo
        self.source = source
        self.steered = steered
        self.editedAt = editedAt
        self.quotes = quotes
        self.local = local
    }
}

extension Item {
    public var clientId: String? {
        guard kind == .userMessage, case .userMessage(let d) = payload else { return nil }
        return d.clientId
    }
}

public enum ToolKind: String, OpenEnum {
    case read, edit, delete, move, search, execute, think, fetch, mcp, acorn, computer, other
    public static var unknownValue: Self { .other }
}

public enum ToolCallStatus: String, OpenEnum {
    case pending
    case inProgress = "in_progress"
    case completed, failed
    public static var unknownValue: Self { .pending }
}

public struct ToolLocation: Codable, Hashable, Sendable {
    public var path: String
    public var line: Int?
}

public struct FileDiff: Codable, Hashable, Sendable {
    public var path: String
    public var oldText: String?
    @Lenient public var newText: String
}

public struct ToolCallData: Codable, Hashable, Sendable {
    @Lenient public var title: String
    public var kind: ToolKind
    public var status: ToolCallStatus
    public var input: JSONValue?
    public var output: String?
    @Lenient public var locations: [ToolLocation]
    public var server: String?
    public var tool: String?
    public var diff: FileDiff?
    public var agent: Subagent?
    public var startedAt: Date?
    public var endedAt: Date?
    public var canStop: Bool?
    public var stopped: Bool?
    public var checked: String?
}

public struct Subagent: Codable, Hashable, Sendable {
    public enum State: String, OpenEnum {
        case running, done, failed, stopped
        case detached
        public static var unknownValue: Self { .running }
    }

    public struct Step: Codable, Hashable, Sendable, Identifiable {
        public var id: String
        @Lenient public var title: String
        public var kind: ToolKind
        public var status: ToolCallStatus
    }

    public var id: String
    @Lenient public var name: String
    public var type: String?
    public var state: State
    public var prompt: String?
    public var result: String?
    @Lenient public var steps: [Step]
    @Lenient public var stepCount: Int
}

public enum PlanEntryStatus: String, OpenEnum {
    case pending
    case inProgress = "in_progress"
    case completed
    public static var unknownValue: Self { .pending }
}

public struct PlanEntry: Codable, Hashable, Sendable {
    public var content: String
    public var status: PlanEntryStatus
    public var priority: String?
}

public struct PlanData: Codable, Hashable, Sendable {
    @Lenient public var entries: [PlanEntry]
    public init(entries: [PlanEntry]) { self.entries = entries }
}

public enum MessageDirection: String, OpenEnum {
    case `in`, out
    public static var unknownValue: Self { .in }
}

public struct BotMessageData: Codable, Hashable, Sendable {
    public var fromBotId: String
    public var toBotId: String
    public var direction: MessageDirection
    @Lenient public var expectsReply: Bool
}

public struct RoutineRunData: Codable, Hashable, Sendable {
    public var routineId: String
    @Lenient public var routineName: String
    public var scheduledFor: Date?
    public var runId: String?
    public var trigger: RunTrigger?
    public var detail: String?
    public var context: String?
    @Lenient public var beside: Bool
}

public enum HandoffMode: String, OpenEnum {
    case native, summary, transcript
    case fallback
    case fallbackEnd = "fallback_end"
    public static var unknownValue: Self { .summary }
}

public struct HandoffData: Codable, Hashable, Sendable {
    public var fromBrain: Brain
    public var toBrain: Brain
    public var mode: HandoffMode
    public var cause: RecoveryCause?
    public var until: Date?
    public var paid: Bool?

    public init(fromBrain: Brain, toBrain: Brain, mode: HandoffMode, cause: RecoveryCause? = nil, until: Date? = nil, paid: Bool? = nil) {
        self.fromBrain = fromBrain
        self.toBrain = toBrain
        self.mode = mode
        self.cause = cause
        self.until = until
        self.paid = paid
    }
}

public enum CompactionReason: String, OpenEnum {
    case `switch`
    case contextLimit = "context_limit"
    case manual
    case unknown
    public static var unknownValue: Self { .unknown }
}

public struct CompactionData: Codable, Hashable, Sendable {
    public var reason: CompactionReason
    public var before: Int?
    public var after: Int?
    public var error: String?
}

public enum SystemLevel: String, OpenEnum {
    case info, warning, error
    public static var unknownValue: Self { .info }
}

public struct SystemData: Codable, Hashable, Sendable {
    public var level: SystemLevel
    public var code: String?
}

public struct ErrorData: Codable, Hashable, Sendable {
    public var code: String?
    public var hint: String?
    @Lenient public var recovery: Recovery?

    public init(code: String? = nil, hint: String? = nil, recovery: Recovery? = nil) {
        self.code = code
        self.hint = hint
        self.recovery = recovery
    }
}

public struct TokenUsage: Codable, Hashable, Sendable {
    @Lenient public var inputTokens: Int
    @Lenient public var outputTokens: Int

    public init(inputTokens: Int, outputTokens: Int) {
        self.inputTokens = inputTokens
        self.outputTokens = outputTokens
    }
}

public struct TurnSummaryData: Codable, Hashable, Sendable {
    @Lenient public var durationMs: Int
    @Lenient public var toolCalls: Int
    public var brain: Brain?
    public var usage: TokenUsage?

    public init(durationMs: Int, toolCalls: Int, brain: Brain? = nil, usage: TokenUsage? = nil) {
        self.durationMs = durationMs
        self.toolCalls = toolCalls
        self.brain = brain
        self.usage = usage
    }
}

public struct ItemPage: Codable, Hashable, Sendable {
    public var items: [Item]
    @Lenient public var hasMore: Bool
}

public struct SendMessageRequest: Codable, Hashable, Sendable {
    public var text: String
    public var attachments: [AttachmentRef]?
    public var voice: Bool?
    public var clientId: String?
    public var mentions: [Mention]?
    public var replyTo: ReplyTarget?
    public var quotes: [QuoteInput]?
    public var deliver: String?
    public var pageId: String?
    public init(text: String, attachments: [AttachmentRef]? = nil, voice: Bool? = nil, clientId: String? = nil, mentions: [Mention]? = nil,
                replyTo: ReplyTarget? = nil, quotes: [QuoteInput]? = nil, deliver: String? = nil, pageId: String? = nil) {
        self.text = text
        self.attachments = attachments
        self.voice = voice
        self.clientId = clientId
        self.mentions = mentions
        self.replyTo = replyTo
        self.quotes = quotes
        self.deliver = deliver
        self.pageId = pageId
    }
}

public struct SteerAnswer: Codable, Hashable, Sendable {
    public var outcome: String
    public var item: Item
    public var steered: Bool { outcome == "steered" }
}

public struct ReplyTarget: Codable, Hashable, Sendable {
    public var itemId: String
    public var quote: String?
    public init(itemId: String, quote: String? = nil) {
        self.itemId = itemId
        self.quote = quote
    }
    public init(_ ref: ReplyRef) { self.init(itemId: ref.itemId, quote: ref.quote) }
}
