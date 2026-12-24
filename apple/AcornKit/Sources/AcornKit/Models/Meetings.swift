import Foundation

// Calls that Acorn recorded, joins or will join (docs/PROTOCOL.md, Meetings).

/// How a call got into Acorn.
public enum MeetingSource: String, OpenEnum {
    case bot, mac, room, file, cal
    public static var unknownValue: Self { .bot }
}

public enum MeetingPlatform: String, OpenEnum, CaseIterable {
    case meet, teams, zoom, webex, cal, other
    case none = ""
    public static var unknownValue: Self { .none }

    /// The name of the service, "" when there is none.
    public var title: String {
        switch self {
        case .meet: "Google Meet"
        case .teams: "Teams"
        case .zoom: "Zoom"
        case .webex: "Webex"
        case .cal: "Cal.com"
        case .other: "Call"
        case .none: ""
        }
    }
}

public enum MeetingState: String, OpenEnum, CaseIterable {
    case scheduled, joining, waiting, live, paused, processing, done, failed, cancelled
    public static var unknownValue: Self { .done }

    /// Something still happens to it by itself.
    public var isOpen: Bool {
        switch self {
        case .scheduled, .joining, .waiting, .live, .paused, .processing: true
        case .done, .failed, .cancelled: false
        }
    }
    /// The call is going on, or the bot is on its way in.
    public var isNow: Bool {
        switch self {
        case .joining, .waiting, .live, .paused: true
        default: false
        }
    }
    /// The call itself: people speak.
    public var isLive: Bool { self == .live || self == .paused }
}

/// Why a step did not work, in the server's words.
public struct MeetingProblem: Codable, Hashable, Sendable {
    @Lenient public var code: String
    @Lenient public var message: String
    @Lenient public var hint: String
    @Lenient public var canRetry: Bool

    public init(code: String, message: String, hint: String = "", canRetry: Bool = true) {
        self.code = code
        self.message = message
        self.hint = hint
        self.canRetry = canRetry
    }

    public var error: AcornError { AcornError(code: code, message: message, hint: hint.isEmpty ? nil : hint) }
}

public struct MeetingSpeaker: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    @Lenient public var name: String
    @Lenient public var isMe: Bool
    /// In the call right now.
    @Lenient public var here: Bool

    public init(id: String, name: String, isMe: Bool = false, here: Bool = false) {
        self.id = id
        self.name = name
        self.isMe = isMe
        self.here = here
    }
}

public struct MeetingAudio: Codable, Hashable, Sendable {
    @Lenient public var bytes: Int
    @Lenient public var contentType: String
    public init(bytes: Int, contentType: String) {
        self.bytes = bytes
        self.contentType = contentType
    }
}

public struct MeetingTranscript: Codable, Hashable, Sendable, HasDefaultValue {
    public enum State: String, OpenEnum {
        case none, live, working, final, failed
        public static var unknownValue: Self { .none }
    }
    /// Who wrote it: ElevenLabs Scribe, the call's captions, this device, Cal.com.
    public enum Source: String, OpenEnum {
        case none = ""
        case scribe, captions, device, cal
        public static var unknownValue: Self { .none }
    }
    @Lenient public var state: State
    @Lenient public var source: Source
    @Lenient public var language: String
    @Lenient public var segments: Int
    public var problem: MeetingProblem?

    public init(state: State = .none, source: Source = .none, language: String = "", segments: Int = 0, problem: MeetingProblem? = nil) {
        self.state = state
        self.source = source
        self.language = language
        self.segments = segments
        self.problem = problem
    }
    public static var defaultValue: Self { Self() }
}

/// Something agreed in a call. The user ticks it off or gives it to a bot.
public struct MeetingAction: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    @Lenient public var text: String
    @Lenient public var owner: String
    @Lenient public var due: String
    @Lenient public var done: Bool
    /// It went to a bot ("Give to").
    @Lenient public var given: Bool
    /// The user does it.
    @Lenient public var mine: Bool

    public init(id: String, text: String, owner: String = "", due: String = "", done: Bool = false, given: Bool = false, mine: Bool = false) {
        self.id = id
        self.text = text
        self.owner = owner
        self.due = due
        self.done = done
        self.given = given
        self.mine = mine
    }

    /// Who does it, as the user reads it.
    public var shownOwner: String { mine ? "You" : owner }
}

public struct MeetingChapter: Codable, Hashable, Sendable {
    @Lenient public var atMs: Int
    @Lenient public var title: String
    public init(atMs: Int, title: String) {
        self.atMs = atMs
        self.title = title
    }
}

extension [MeetingAction] {
    /// What the user still has to do comes first; the rest keeps its order.
    public var ownFirst: [MeetingAction] { filter { $0.mine && !$0.done } + filter { !$0.mine || $0.done } }
}

public struct MeetingNotes: Codable, Hashable, Sendable, HasDefaultValue {
    public enum State: String, OpenEnum {
        case none, writing, ready, failed
        public static var unknownValue: Self { .none }
    }
    @Lenient public var state: State
    @Lenient public var summary: String
    /// "" in lists and events; `GET /api/meetings/{id}` has it.
    @Lenient public var markdown: String
    @Lenient public var actions: [MeetingAction]
    @Lenient public var chapters: [MeetingChapter]
    @Lenient public var edited: Bool
    public var problem: MeetingProblem?
    public var updatedAt: Date?

    public init(state: State = .none, summary: String = "", markdown: String = "", actions: [MeetingAction] = [], chapters: [MeetingChapter] = [],
                edited: Bool = false, problem: MeetingProblem? = nil, updatedAt: Date? = nil) {
        self.state = state
        self.summary = summary
        self.markdown = markdown
        self.actions = actions
        self.chapters = chapters
        self.edited = edited
        self.problem = problem
        self.updatedAt = updatedAt
    }
    public static var defaultValue: Self { Self() }
}

public struct Meeting: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    @Lenient public var botId: String
    @Lenient public var title: String
    @Lenient public var source: MeetingSource
    @Lenient public var platform: MeetingPlatform
    /// The app whose sound was recorded on the Mac ("Slack").
    public var app: String?
    public var url: String?
    @Lenient public var state: MeetingState
    /// One line for people: "Waiting to be let in".
    @Lenient public var detail: String
    public var problem: MeetingProblem?
    public var joinAt: Date?
    public var eventId: String?
    public var startedAt: Date?
    public var endedAt: Date?
    @Lenient public var durationMs: Int
    /// How long the recording rested so far.
    public var pausedMs: Int?
    @Lenient public var speakers: [MeetingSpeaker]
    public var audio: MeetingAudio?
    @Lenient public var transcript: MeetingTranscript
    @Lenient public var notes: MeetingNotes
    public var cardItemId: String?
    public var createdAt: Date
    public var updatedAt: Date

    public init(id: String, botId: String = "", title: String, source: MeetingSource = .bot, platform: MeetingPlatform = .none, app: String? = nil, url: String? = nil,
                state: MeetingState = .done, detail: String = "", problem: MeetingProblem? = nil, joinAt: Date? = nil, eventId: String? = nil,
                startedAt: Date? = nil, endedAt: Date? = nil, durationMs: Int = 0, speakers: [MeetingSpeaker] = [], audio: MeetingAudio? = nil,
                transcript: MeetingTranscript = MeetingTranscript(), notes: MeetingNotes = MeetingNotes(), cardItemId: String? = nil,
                createdAt: Date, updatedAt: Date? = nil) {
        self.id = id
        self.botId = botId
        self.title = title
        self.source = source
        self.platform = platform
        self.app = app
        self.url = url
        self.state = state
        self.detail = detail
        self.problem = problem
        self.joinAt = joinAt
        self.eventId = eventId
        self.startedAt = startedAt
        self.endedAt = endedAt
        self.durationMs = durationMs
        self.speakers = speakers
        self.audio = audio
        self.transcript = transcript
        self.notes = notes
        self.cardItemId = cardItemId
        self.createdAt = createdAt
        self.updatedAt = updatedAt ?? createdAt
    }

    /// When it took place, or will.
    public var date: Date {
        // A planned call that will not be is in the past.
        if startedAt == nil, state == .cancelled, let joinAt, let endedAt { return min(joinAt, endedAt) }
        return startedAt ?? joinAt ?? createdAt
    }

    /// Whether the user can stop it here: the bot is in, or on its way.
    public var canLeave: Bool { source == .bot && (state.isNow || state == .scheduled) }

    /// A recording some device makes now (or began and never ended).
    public var isRecordingNow: Bool { (source == .mac || source == .room) && state.isLive }

    public func speaker(_ id: String) -> MeetingSpeaker? { speakers.first { $0.id == id } }

    /// How long the call has gone on, without pauses. The time of a running call counts from its start.
    public func elapsed(at now: Date = Date()) -> TimeInterval {
        if state == .live, let startedAt { return max(0, now.timeIntervalSince(startedAt) - Double(pausedMs ?? 0) / 1000) }
        return Double(durationMs) / 1000
    }

    public var openActions: Int { notes.actions.count { !$0.done } }
}

/// One line of a transcript. Times count from the start of the audio.
public struct MeetingSegment: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    @Lenient public var speakerId: String
    @Lenient public var startMs: Int
    @Lenient public var endMs: Int
    @Lenient public var text: String
    /// False while the words can still change.
    @Lenient public var final: Bool
    public var edited: Bool?

    public init(id: String, speakerId: String, startMs: Int, endMs: Int, text: String, final: Bool = true, edited: Bool? = nil) {
        self.id = id
        self.speakerId = speakerId
        self.startMs = startMs
        self.endMs = endMs
        self.text = text
        self.final = final
        self.edited = edited
    }
}

// MARK: - Answers

/// `GET /api/meetings`.
public struct MeetingPage: Decodable, Sendable {
    public var meetings: [Meeting]
    public var more: Bool
    enum CodingKeys: String, CodingKey { case meetings, more }
    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        meetings = (try? c.decodeIfPresent(LossyArray<Meeting>.self, forKey: .meetings))?.items ?? []
        more = (try? c.decodeIfPresent(Bool.self, forKey: .more)) ?? false
    }
}

/// Where a search found something. Matches in `snippet` are in `[[ ]]`.
public struct MeetingHit: Decodable, Hashable, Identifiable, Sendable {
    public enum Field: String, OpenEnum {
        case title, notes, transcript
        public static var unknownValue: Self { .title }
    }
    public var meeting: Meeting
    @Lenient public var field: Field
    @Lenient public var snippet: String
    public var atMs: Int?
    public var id: String { "\(meeting.id)|\(field.rawValue)|\(atMs ?? -1)|\(snippet)" }

    public init(meeting: Meeting, field: Field, snippet: String, atMs: Int? = nil) {
        self.meeting = meeting
        self.field = field
        self.snippet = snippet
        self.atMs = atMs
    }

    /// The snippet in pieces, with whether each was searched for.
    public var parts: [(text: String, isMatch: Bool)] {
        var out: [(String, Bool)] = []
        var rest = Substring(snippet)
        while let open = rest.range(of: "[["), let close = rest[open.upperBound...].range(of: "]]") {
            if open.lowerBound > rest.startIndex { out.append((String(rest[..<open.lowerBound]), false)) }
            out.append((String(rest[open.upperBound..<close.lowerBound]), true))
            rest = rest[close.upperBound...]
        }
        if !rest.isEmpty { out.append((String(rest), false)) }
        return out
    }
}

public struct MeetingHits: Decodable, Sendable {
    public var hits: [MeetingHit]
    public var more: Bool
    enum CodingKeys: String, CodingKey { case hits, more }
    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        hits = (try? c.decodeIfPresent(LossyArray<MeetingHit>.self, forKey: .hits))?.items ?? []
        more = (try? c.decodeIfPresent(Bool.self, forKey: .more)) ?? false
    }
}

/// `GET …/transcript` and the event `meeting.segments`.
public struct MeetingSegments: Decodable, Hashable, Sendable {
    /// Only in the event.
    public var meetingId: String?
    public var segments: [MeetingSegment]
    public var removed: [String]
    public var rev: Int
    enum CodingKeys: String, CodingKey { case meetingId, segments, removed, rev }

    public init(meetingId: String? = nil, segments: [MeetingSegment], removed: [String] = [], rev: Int) {
        self.meetingId = meetingId
        self.segments = segments
        self.removed = removed
        self.rev = rev
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        meetingId = try c.decodeIfPresent(String.self, forKey: .meetingId)
        segments = (try? c.decodeIfPresent(LossyArray<MeetingSegment>.self, forKey: .segments))?.items ?? []
        removed = (try? c.decodeIfPresent([String].self, forKey: .removed)) ?? []
        rev = (try? c.decodeIfPresent(Int.self, forKey: .rev)) ?? 0
    }
}

// MARK: - Coming up

public enum MeetingPlan: String, OpenEnum {
    case send, skip
    /// Not decided: the switch in Settings says what happens.
    case none = ""
    public static var unknownValue: Self { .none }
}

/// A call in the user's calendar in the next 7 days.
public struct UpcomingMeeting: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    @Lenient public var title: String
    public var start: Date
    public var end: Date
    @Lenient public var platform: MeetingPlatform
    @Lenient public var url: String
    @Lenient public var calendar: String
    @Lenient public var people: [String]
    @Lenient public var plan: MeetingPlan
    /// The switch would send the bot.
    @Lenient public var auto: Bool
    @Lenient public var botId: String
    public var meetingId: String?
    @Lenient public var canJoin: Bool
    /// Why a bot cannot join.
    public var why: String?

    public init(id: String, title: String, start: Date, end: Date, platform: MeetingPlatform, url: String = "", calendar: String = "", people: [String] = [],
                plan: MeetingPlan = .none, auto: Bool = false, botId: String = "", meetingId: String? = nil, canJoin: Bool = true, why: String? = nil) {
        self.id = id
        self.title = title
        self.start = start
        self.end = end
        self.platform = platform
        self.url = url
        self.calendar = calendar
        self.people = people
        self.plan = plan
        self.auto = auto
        self.botId = botId
        self.meetingId = meetingId
        self.canJoin = canJoin
        self.why = why
    }

    /// A bot will go there.
    public var willJoin: Bool { canJoin && (plan == .send || (plan == .none && auto)) }
}

public struct MeetingCalendar: Codable, Hashable, Identifiable, Sendable {
    public enum Kind: String, OpenEnum {
        case device, feed
        public static var unknownValue: Self { .feed }
    }
    public var id: String
    @Lenient public var kind: Kind
    @Lenient public var name: String
    public var readAt: Date?
    public var problem: String?

    public init(id: String, kind: Kind, name: String, readAt: Date? = nil, problem: String? = nil) {
        self.id = id
        self.kind = kind
        self.name = name
        self.readAt = readAt
        self.problem = problem
    }

    /// The calendar of a device is always in the list. Before its first read nobody has set it up.
    public var isConnected: Bool { kind != .device || readAt != nil }
    /// Worth a warning. A Mac that sleeps for some hours is not: the last copy is still good.
    public var isBroken: Bool { isConnected && problem != nil && (readAt.map { $0.timeIntervalSinceNow < -12 * 3600 } ?? true) }

    enum CodingKeys: String, CodingKey { case id, kind, name, readAt, problem }
    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        kind = (try? c.decode(Kind.self, forKey: .kind)) ?? .feed
        name = (try? c.decode(String.self, forKey: .name)) ?? ""
        readAt = try? c.decodeIfPresent(Date.self, forKey: .readAt)
        problem = MeetingWords.problem(c, .problem)
    }
}

/// `problem` of a calendar is a sentence or an object with words, whichever the server has.
enum MeetingWords {
    static func problem<K: CodingKey>(_ c: KeyedDecodingContainer<K>, _ key: K) -> String? {
        if let s = try? c.decodeIfPresent(String.self, forKey: key) { return s.isEmpty ? nil : s }
        guard let p = try? c.decodeIfPresent(MeetingProblem.self, forKey: key), !p.message.isEmpty else { return nil }
        return p.hint.isEmpty ? p.message : p.message + " " + p.hint
    }
}

/// `GET /api/meetings/upcoming`.
public struct UpcomingMeetings: Codable, Sendable {
    public var events: [UpcomingMeeting]
    public var sources: [MeetingCalendar]
    public init(events: [UpcomingMeeting] = [], sources: [MeetingCalendar] = []) {
        self.events = events
        self.sources = sources
    }
    enum CodingKeys: String, CodingKey { case events, sources }
    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        events = (try? c.decodeIfPresent(LossyArray<UpcomingMeeting>.self, forKey: .events))?.items ?? []
        sources = (try? c.decodeIfPresent(LossyArray<MeetingCalendar>.self, forKey: .sources))?.items ?? []
    }
}

// MARK: - Settings

public struct MeetingSettings: Codable, Hashable, Sendable, HasDefaultValue {
    public enum JoinOnly: String, OpenEnum {
        case all
        case withOthers = "with_others"
        public static var unknownValue: Self { .withOthers }
    }
    @Lenient public var botId: String
    /// "" is "<Bot> · notetaker".
    @Lenient public var joinName: String
    @Lenient public var autoJoin: Bool
    @Lenient public var autoJoinOnly: JoinOnly
    @Lenient public var writeNotes: Bool
    /// The user's own words on how notes should look.
    @Lenient public var notesStyle: String
    @Lenient public var language: String
    /// A chat message the bot sends when it is in; "" for none.
    @Lenient public var announce: String
    @Lenient public var waitMinutes: Int
    @Lenient public var backUpAudio: Bool
    @Lenient public var offerOnMac: Bool
    /// Every bot may read all meetings; off, a bot reads only its own.
    @Lenient public var allBotsRead: Bool

    public init(botId: String = "", joinName: String = "", autoJoin: Bool = false, autoJoinOnly: JoinOnly = .withOthers, writeNotes: Bool = true,
                notesStyle: String = "", language: String = "", announce: String = "", waitMinutes: Int = 10, backUpAudio: Bool = false, offerOnMac: Bool = true,
                allBotsRead: Bool = false) {
        self.botId = botId
        self.joinName = joinName
        self.autoJoin = autoJoin
        self.autoJoinOnly = autoJoinOnly
        self.writeNotes = writeNotes
        self.notesStyle = notesStyle
        self.language = language
        self.announce = announce
        self.waitMinutes = waitMinutes
        self.backUpAudio = backUpAudio
        self.offerOnMac = offerOnMac
        self.allBotsRead = allBotsRead
    }
    public static var defaultValue: Self { Self() }
}

/// `PATCH /api/meetings/settings`: only what changed.
public struct MeetingSettingsPatch: Encodable, Hashable, Sendable {
    public var botId: String?
    public var joinName: String?
    public var autoJoin: Bool?
    public var autoJoinOnly: MeetingSettings.JoinOnly?
    public var writeNotes: Bool?
    public var notesStyle: String?
    public var language: String?
    public var announce: String?
    public var waitMinutes: Int?
    public var backUpAudio: Bool?
    public var offerOnMac: Bool?
    public var allBotsRead: Bool?

    public init(botId: String? = nil, joinName: String? = nil, autoJoin: Bool? = nil, autoJoinOnly: MeetingSettings.JoinOnly? = nil, writeNotes: Bool? = nil,
                notesStyle: String? = nil, language: String? = nil, announce: String? = nil, waitMinutes: Int? = nil, backUpAudio: Bool? = nil, offerOnMac: Bool? = nil,
                allBotsRead: Bool? = nil) {
        self.botId = botId
        self.joinName = joinName
        self.autoJoin = autoJoin
        self.autoJoinOnly = autoJoinOnly
        self.writeNotes = writeNotes
        self.notesStyle = notesStyle
        self.language = language
        self.announce = announce
        self.waitMinutes = waitMinutes
        self.backUpAudio = backUpAudio
        self.offerOnMac = offerOnMac
        self.allBotsRead = allBotsRead
    }

    public func applied(to s: MeetingSettings) -> MeetingSettings {
        var s = s
        if let botId { s.botId = botId }
        if let joinName { s.joinName = joinName }
        if let autoJoin { s.autoJoin = autoJoin }
        if let autoJoinOnly { s.autoJoinOnly = autoJoinOnly }
        if let writeNotes { s.writeNotes = writeNotes }
        if let notesStyle { s.notesStyle = notesStyle }
        if let language { s.language = language }
        if let announce { s.announce = announce }
        if let waitMinutes { s.waitMinutes = waitMinutes }
        if let backUpAudio { s.backUpAudio = backUpAudio }
        if let offerOnMac { s.offerOnMac = offerOnMac }
        if let allBotsRead { s.allBotsRead = allBotsRead }
        return s
    }
}

/// The service that puts a bot into a call (Attendee).
public struct MeetingJoiner: Codable, Hashable, Sendable, HasDefaultValue {
    public enum State: String, OpenEnum {
        case notSetUp = "not_set_up"
        case installing, ready, unreachable, error
        public static var unknownValue: Self { .notSetUp }
    }
    public struct Seats: Codable, Hashable, Sendable, HasDefaultValue {
        @Lenient public var total: Int
        @Lenient public var busy: Int
        public init(total: Int = 0, busy: Int = 0) {
            self.total = total
            self.busy = busy
        }
        public static var defaultValue: Self { Self() }
    }
    public struct Platforms: Codable, Hashable, Sendable, HasDefaultValue {
        @Lenient public var meet: Bool
        @Lenient public var teams: Bool
        @Lenient public var zoom: Bool
        @Lenient public var webex: Bool
        public init(meet: Bool = false, teams: Bool = false, zoom: Bool = false, webex: Bool = false) {
            self.meet = meet
            self.teams = teams
            self.zoom = zoom
            self.webex = webex
        }
        public static var defaultValue: Self { Self() }
    }
    @Lenient public var state: State
    /// Acorn runs it itself.
    @Lenient public var own: Bool
    public var url: String?
    public var version: String?
    @Lenient public var message: String
    @Lenient public var hint: String
    /// What the installation does now, in words.
    public var step: String?
    /// 0 to 1.
    public var progress: Double?
    @Lenient public var canInstall: Bool
    /// For the server's terminal, when the app cannot install it.
    @Lenient public var command: String
    @Lenient public var seats: Seats
    @Lenient public var platforms: Platforms

    public init(state: State = .notSetUp, own: Bool = false, url: String? = nil, version: String? = nil, message: String = "", hint: String = "",
                step: String? = nil, progress: Double? = nil, canInstall: Bool = false, command: String = "", seats: Seats = Seats(), platforms: Platforms = Platforms()) {
        self.state = state
        self.own = own
        self.url = url
        self.version = version
        self.message = message
        self.hint = hint
        self.step = step
        self.progress = progress
        self.canInstall = canInstall
        self.command = command
        self.seats = seats
        self.platforms = platforms
    }
    public static var defaultValue: Self { Self() }
}

/// `GET /api/meetings/setup`.
public struct MeetingSetup: Codable, Hashable, Sendable {
    public struct Transcriber: Codable, Hashable, Sendable, HasDefaultValue {
        public enum State: String, OpenEnum {
            case ready
            case needsKey = "needs_key"
            case off
            public static var unknownValue: Self { .off }
        }
        @Lenient public var state: State
        @Lenient public var message: String
        public init(state: State = .off, message: String = "") {
            self.state = state
            self.message = message
        }
        public static var defaultValue: Self { Self() }
    }
    public struct Cal: Codable, Hashable, Sendable, HasDefaultValue {
        public var connected: Bool
        public var problem: String?
        public init(connected: Bool = false, problem: String? = nil) {
            self.connected = connected
            self.problem = problem
        }
        enum CodingKeys: String, CodingKey { case connected, problem }
        public init(from decoder: any Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            connected = (try? c.decode(Bool.self, forKey: .connected)) ?? false
            problem = MeetingWords.problem(c, .problem)
        }
        public static var defaultValue: Self { Self() }
    }
    public struct Storage: Codable, Hashable, Sendable, HasDefaultValue {
        @Lenient public var bytes: Int
        @Lenient public var meetings: Int
        public init(bytes: Int = 0, meetings: Int = 0) {
            self.bytes = bytes
            self.meetings = meetings
        }
        public static var defaultValue: Self { Self() }
    }
    @Lenient public var settings: MeetingSettings
    @Lenient public var joiner: MeetingJoiner
    @Lenient public var transcriber: Transcriber
    @Lenient public var cal: Cal
    @Lenient public var feeds: [MeetingCalendar]
    @Lenient public var storage: Storage

    public init(settings: MeetingSettings = MeetingSettings(), joiner: MeetingJoiner = MeetingJoiner(), transcriber: Transcriber = Transcriber(),
                cal: Cal = Cal(), feeds: [MeetingCalendar] = [], storage: Storage = Storage()) {
        self.settings = settings
        self.joiner = joiner
        self.transcriber = transcriber
        self.cal = cal
        self.feeds = feeds
        self.storage = storage
    }
}

// MARK: - The card in a chat

/// `data` of a `meeting` item.
public struct MeetingCardData: Codable, Hashable, Sendable {
    public var meetingId: String
    @Lenient public var title: String
    @Lenient public var platform: MeetingPlatform
    @Lenient public var source: MeetingSource
    @Lenient public var state: MeetingState
    @Lenient public var detail: String
    public var startedAt: Date?
    @Lenient public var durationMs: Int
    public var pausedMs: Int?
    public var summary: String?
    public var actions: Int?
    public var problem: MeetingProblem?

    enum CodingKeys: String, CodingKey { case meetingId, title, platform, source, state, detail, startedAt, durationMs, pausedMs, summary, actions, problem }

    public init(meetingId: String, title: String, platform: MeetingPlatform = .none, source: MeetingSource = .bot, state: MeetingState, detail: String = "",
                startedAt: Date? = nil, durationMs: Int = 0, summary: String? = nil, actions: Int? = nil, problem: MeetingProblem? = nil) {
        self.meetingId = meetingId
        self.title = title
        self.platform = platform
        self.source = source
        self.state = state
        self.detail = detail
        self.startedAt = startedAt
        self.durationMs = durationMs
        self.summary = summary
        self.actions = actions
        self.problem = problem
    }

    public init(from decoder: any Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        meetingId = try c.decode(String.self, forKey: .meetingId)
        _title = try c.decode(Lenient<String>.self, forKey: .title)
        _platform = try c.decode(Lenient<MeetingPlatform>.self, forKey: .platform)
        _source = try c.decode(Lenient<MeetingSource>.self, forKey: .source)
        _state = try c.decode(Lenient<MeetingState>.self, forKey: .state)
        _detail = try c.decode(Lenient<String>.self, forKey: .detail)
        startedAt = try? c.decodeIfPresent(Date.self, forKey: .startedAt)
        _durationMs = try c.decode(Lenient<Int>.self, forKey: .durationMs)
        pausedMs = try? c.decodeIfPresent(Int.self, forKey: .pausedMs)
        summary = try? c.decodeIfPresent(String.self, forKey: .summary)
        actions = try? c.decodeIfPresent(Int.self, forKey: .actions)
        if let p = try? c.decodeIfPresent(MeetingProblem.self, forKey: .problem) { problem = p }
        else if let s = try? c.decodeIfPresent(String.self, forKey: .problem), !s.isEmpty { problem = MeetingProblem(code: "", message: s) }
    }

    /// The card as a meeting, for the views that show either.
    public func meeting(botId: String, createdAt: Date) -> Meeting {
        var m = Meeting(id: meetingId, botId: botId, title: title, source: source, platform: platform, state: state, detail: detail, problem: problem,
                startedAt: startedAt, durationMs: durationMs, notes: MeetingNotes(state: summary?.isEmpty == false ? .ready : .none, summary: summary ?? ""),
                createdAt: createdAt)
        m.pausedMs = pausedMs
        return m
    }
}

// MARK: - Times

public enum MeetingTime {
    /// "4:07", "1:04:07": a place in the sound.
    public static func clock(ms: Int) -> String { clock(Double(ms) / 1000) }

    public static func clock(_ seconds: TimeInterval) -> String {
        let s = max(0, Int(seconds))
        return s < 3600 ? String(format: "%d:%02d", s / 60, s % 60) : String(format: "%d:%02d:%02d", s / 3600, s % 3600 / 60, s % 60)
    }

    /// "42 min", "1 h 5 min", "30 s": how long it was.
    public static func length(ms: Int) -> String {
        let s = ms / 1000
        if s < 60 { return "\(max(s, 0)) s" }
        let m = Int((Double(s) / 60).rounded())
        if m < 60 { return "\(m) min" }
        return m % 60 == 0 ? "\(m / 60) h" : "\(m / 60) h \(m % 60) min"
    }

    /// "4 minutes 7 seconds", for VoiceOver.
    public static func spoken(ms: Int) -> String {
        let s = max(0, ms / 1000)
        func part(_ n: Int, _ word: String) -> String? { n == 0 ? nil : "\(n) \(word)\(n == 1 ? "" : "s")" }
        let parts = [part(s / 3600, "hour"), part(s % 3600 / 60, "minute"), part(s % 60, "second")].compactMap { $0 }
        return parts.isEmpty ? "0 seconds" : parts.joined(separator: " ")
    }
}

// MARK: - Links to calls

public enum MeetingLink {
    /// The service of a link the user pasted; `.none` when it is no call Acorn knows.
    /// Only for a hint while typing: the server decides.
    public static func platform(of text: String) -> MeetingPlatform {
        guard let url = url(in: text).map(unwrapped), let host = url.host?.lowercased() else { return .none }
        func on(_ domain: String) -> Bool { host == domain || host.hasSuffix("." + domain) }
        if on("meet.google.com") { return .meet }
        if on("teams.microsoft.com") || on("teams.live.com") || on("teams.microsoft.us") || on("teams.cloud.microsoft") { return .teams }
        if on("zoom.us") || on("zoom.com") || on("zoomgov.com") { return .zoom }
        if on("webex.com") { return .webex }
        if on("app.cal.com") || on("cal.com") || on("cal.video") { return .cal }
        return .none
    }

    /// A whole address of another page: no bot gets in there.
    public static func isOther(_ text: String) -> Bool {
        guard let url = url(in: text), url.path.count > 1 else { return false }
        return platform(of: text) == .none
    }

    /// The address inside a "safe link" of a mail filter, as the server reads it.
    private static func unwrapped(_ url: URL) -> URL {
        let host = url.host?.lowercased() ?? ""
        let key = host.hasSuffix(".safelinks.protection.outlook.com") ? "url" : host.hasSuffix("google.com") && url.path == "/url" ? "q" : nil
        guard let key, let inner = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems?.first(where: { $0.name == key })?.value else { return url }
        return URL(string: inner) ?? url
    }

    /// The first link in a text ("Join here: https://meet.google.com/abc-defg-hij").
    public static func url(in text: String) -> URL? {
        for word in text.split(whereSeparator: { $0.isWhitespace || "<>\"".contains($0) }) {
            var s = String(word)
            while let last = s.last, ".,;)".contains(last) { s.removeLast() }
            if s.lowercased().hasPrefix("https://") || s.lowercased().hasPrefix("http://") {
                if let u = URL(string: s), u.host != nil { return u }
            } else if s.contains("."), s.contains("/"), !s.hasPrefix("/"), !s.contains("@"), let u = URL(string: "https://" + s), let host = u.host, host.contains(".") {
                return u
            }
        }
        return nil
    }
}
