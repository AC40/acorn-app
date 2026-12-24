import Foundation

/// How the user arranged the list of bots and groups. The server keeps it,
/// so every device shows the same list. A chat is a bot or a group, by id.
public struct ChatList: Codable, Hashable, Sendable {
    /// Pinned chats, top first.
    @Lenient public var pins: [String]
    @Lenient public var sections: [ChatSection]
    /// Only chats that differ from the default have an entry.
    @Lenient public var chats: [String: ChatPlace]

    public init(pins: [String] = [], sections: [ChatSection] = [], chats: [String: ChatPlace] = [:]) {
        self.pins = pins
        self.sections = sections
        self.chats = chats
    }

    public func place(_ id: String) -> ChatPlace { chats[id] ?? ChatPlace() }
    public func isPinned(_ id: String) -> Bool { pins.contains(id) }
}

/// A named part of the list that folds.
public struct ChatSection: Codable, Hashable, Identifiable, Sendable {
    public var id: String
    public var name: String
    @Lenient public var folded: Bool

    public init(id: String, name: String, folded: Bool = false) {
        self.id = id
        self.name = name
        self.folded = folded
    }
}

/// The list state of one chat.
public struct ChatPlace: Codable, Hashable, Sendable {
    public var sectionId: String?
    @Lenient public var hidden: Bool
    @Lenient public var muted: Bool
    /// Quiet and out of the way until then; approvals still show.
    public var snoozedUntil: Date?
    /// When the last snooze ended: the chat is listed as if it had news then.
    public var returnedAt: Date?

    public init(sectionId: String? = nil, hidden: Bool = false, muted: Bool = false, snoozedUntil: Date? = nil, returnedAt: Date? = nil) {
        self.sectionId = sectionId
        self.hidden = hidden
        self.muted = muted
        self.snoozedUntil = snoozedUntil
        self.returnedAt = returnedAt
    }

    public func isSnoozed(at now: Date = Date()) -> Bool { snoozedUntil.map { $0 > now } ?? false }
}

/// `PATCH /api/chat-list/chats/{id}`: nil fields stay as they are.
/// `.some(nil)` takes a chat out of its section or ends its snooze.
public struct ChatPlacePatch: Encodable, Hashable, Sendable {
    public var pinned: Bool?
    public var sectionId: String??
    public var hidden: Bool?
    public var muted: Bool?
    public var snoozedUntil: Date??

    public init(pinned: Bool? = nil, sectionId: String?? = nil, hidden: Bool? = nil, muted: Bool? = nil, snoozedUntil: Date?? = nil) {
        self.pinned = pinned
        self.sectionId = sectionId
        self.hidden = hidden
        self.muted = muted
        self.snoozedUntil = snoozedUntil
    }

    enum CodingKeys: String, CodingKey { case pinned, sectionId, hidden, muted, snoozedUntil }

    public func encode(to encoder: any Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encodeIfPresent(pinned, forKey: .pinned)
        try c.encodeIfPresent(hidden, forKey: .hidden)
        try c.encodeIfPresent(muted, forKey: .muted)
        if let sectionId { try c.encode(sectionId, forKey: .sectionId) }
        if let snoozedUntil { try c.encode(snoozedUntil, forKey: .snoozedUntil) }
    }

    /// The list as it will be, shown at once while the server answers.
    func applied(to list: ChatList, id: String) -> ChatList {
        var l = list
        var p = l.place(id)
        if let sectionId {
            p.sectionId = sectionId
            if sectionId != nil { l.pins.removeAll { $0 == id } }
        }
        if let hidden { p.hidden = hidden }
        if let muted { p.muted = muted }
        if let snoozedUntil {
            p.snoozedUntil = snoozedUntil
        }
        if let pinned {
            l.pins.removeAll { $0 == id }
            if pinned {
                l.pins.append(id)
                p.hidden = false
            }
        }
        l.chats[id] = p
        return l
    }
}

/// `{"until": …}`, with an explicit null to end a snooze.
struct SnoozeBody: Encodable {
    var until: Date?
    enum CodingKeys: String, CodingKey { case until }
    func encode(to encoder: any Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(until, forKey: .until)
    }
}

// MARK: - Deleted things

public enum DeletedKind: String, OpenEnum {
    case bot, group, routine, memory, rule, secret
    case notification, meeting
    case unknown
    public static var unknownValue: Self { .unknown }
}

/// Something that was deleted and can still come back.
public struct DeletedThing: Codable, Hashable, Identifiable, Sendable {
    public var kind: DeletedKind
    public var id: String
    @Lenient public var name: String
    /// A bot's handle, or the bot a routine or memory belongs to.
    @Lenient public var detail: String
    public var avatar: Avatar?
    public var deletedAt: Date
    /// When it is gone for good; nil: it stays until the user removes it.
    public var purgeAt: Date?

    public init(kind: DeletedKind, id: String, name: String, detail: String = "", avatar: Avatar? = nil, deletedAt: Date, purgeAt: Date? = nil) {
        self.kind = kind
        self.id = id
        self.name = name
        self.detail = detail
        self.avatar = avatar
        self.deletedAt = deletedAt
        self.purgeAt = purgeAt
    }
}

/// The answer to a restore. `note` says what is different from before.
public struct RestoreResult: Codable, Hashable, Sendable {
    public var kind: DeletedKind
    public var id: String
    @Lenient public var name: String
    @Lenient public var note: String
}

// MARK: - Snooze times

/// The offered ends of a snooze.
public enum SnoozeChoice: String, CaseIterable, Identifiable, Sendable {
    case hour, tonight, tomorrow, monday
    public var id: String { rawValue }

    public var title: String {
        switch self {
        case .hour: "For 1 Hour"
        case .tonight: "Until Tonight"
        case .tomorrow: "Until Tomorrow"
        case .monday: "Until Monday"
        }
    }

    /// Evening is 18:00, morning is 9:00. Nil when the choice makes no
    /// sense now: "tonight" from 17:00 on (one hour does that), and
    /// "Monday" on a Sunday (that is tomorrow).
    public func date(from now: Date = Date(), calendar: Calendar = .current) -> Date? {
        func at(_ hour: Int, plusDays days: Int) -> Date? {
            calendar.date(byAdding: .day, value: days, to: now).flatMap { calendar.date(bySettingHour: hour, minute: 0, second: 0, of: $0) }
        }
        switch self {
        case .hour: return now.addingTimeInterval(3600)
        case .tonight: return calendar.component(.hour, from: now) < 17 ? at(18, plusDays: 0) : nil
        case .tomorrow: return at(9, plusDays: 1)
        case .monday:
            let days = (9 - calendar.component(.weekday, from: now)) % 7   // Sunday is 1, Monday 2
            return days == 1 ? nil : at(9, plusDays: days == 0 ? 7 : days)
        }
    }

    public static func offered(at now: Date = Date(), calendar: Calendar = .current) -> [(choice: SnoozeChoice, date: Date)] {
        allCases.compactMap { c in c.date(from: now, calendar: calendar).map { (c, $0) } }
    }
}

// MARK: - The list on screen

/// The bot list as it is drawn: pins, the user's sections, the rest, and
/// at the end the snoozed and the hidden chats. The rows on screen, the
/// ⌘ numbers, the arrow keys and "next bot" all read this one order.
public struct ChatLayout: Equatable, Sendable {
    public enum Kind: Hashable, Sendable {
        case pinned, section(String), rest, snoozed, hidden
    }

    public struct Part: Equatable, Identifiable, Sendable {
        public var kind: Kind
        public var title: String
        public var folded: Bool
        public var entries: [ChatEntry]
        public var id: Kind { kind }
        public var visible: [ChatEntry] { folded ? [] : entries }
    }

    public var parts: [Part] = []

    /// The rows on screen, top to bottom.
    public var visible: [ChatEntry] { parts.flatMap(\.visible) }

    public init() {}

    /// - needsUser: chats with a pending approval. A snoozed one shows in its normal place.
    /// - unreadOnly: leaves out chats without news, except those in `keep` (the open one) and `needsUser`.
    public init(chats: [ChatEntry], list: ChatList, now: Date = Date(), needsUser: Set<String> = [], unreadOnly: Bool = false,
                keep: Set<String> = [], showsSnoozed: Bool = false, showsHidden: Bool = false) {
        var byPart: [Kind: [ChatEntry]] = [:]
        let sectionIds = Set(list.sections.map(\.id))
        for entry in chats {
            let place = list.place(entry.id)
            let waits = needsUser.contains(entry.id)
            if unreadOnly, entry.unreadCount == 0, !waits, !keep.contains(entry.id) { continue }
            let kind: Kind
            if place.isSnoozed(at: now), !waits {
                if unreadOnly { continue }
                kind = .snoozed
            } else if place.hidden, !(unreadOnly && waits) {
                if unreadOnly { continue }
                kind = .hidden
            } else if list.isPinned(entry.id) {
                kind = .pinned
            } else if let s = place.sectionId, sectionIds.contains(s) {
                kind = .section(s)
            } else {
                kind = .rest
            }
            byPart[kind, default: []].append(entry)
        }
        let order = Dictionary(list.pins.enumerated().map { ($1, $0) }, uniquingKeysWith: { a, _ in a })
        if let pinned = byPart[.pinned] {
            parts.append(Part(kind: .pinned, title: "Pinned", folded: false, entries: pinned.sorted { (order[$0.id] ?? 0) < (order[$1.id] ?? 0) }))
        }
        for s in list.sections {
            let entries = byPart[.section(s.id)] ?? []
            // An empty section stays, so that it can be filled; a filter hides it.
            if entries.isEmpty, unreadOnly { continue }
            parts.append(Part(kind: .section(s.id), title: s.name, folded: s.folded && !unreadOnly, entries: entries))
        }
        parts.append(Part(kind: .rest, title: "Bots", folded: false, entries: byPart[.rest] ?? []))
        if let snoozed = byPart[.snoozed] {
            let byEnd = snoozed.sorted { (list.place($0.id).snoozedUntil ?? now) < (list.place($1.id).snoozedUntil ?? now) }
            parts.append(Part(kind: .snoozed, title: "Snoozed", folded: !showsSnoozed, entries: byEnd))
        }
        if let hidden = byPart[.hidden] {
            parts.append(Part(kind: .hidden, title: "Hidden", folded: !showsHidden, entries: hidden))
        }
    }

    /// The same rows in the order of `other`, so that nothing moves while
    /// the reader looks for a number. Rows that are new come last in their part.
    public func ordered(like other: ChatLayout) -> ChatLayout {
        let position = Dictionary(other.parts.flatMap(\.entries).enumerated().map { ($1.id, $0) }, uniquingKeysWith: { a, _ in a })
        var out = self
        for i in out.parts.indices {
            out.parts[i].entries = out.parts[i].entries.enumerated().sorted { a, b in
                (position[a.element.id] ?? .max, a.offset) < (position[b.element.id] ?? .max, b.offset)
            }.map(\.element)
        }
        return out
    }
}

extension ChatEntry {
    public var unreadCount: Int {
        switch self {
        case .bot(let b): b.unreadCount
        case .group(let g): g.unreadCount
        }
    }

    public var threadId: String {
        switch self {
        case .bot(let b): b.threadId
        case .group(let g): g.threadId
        }
    }
}
