import Foundation

public struct ChatList: Codable, Hashable, Sendable {
    @Lenient public var pins: [String]
    @Lenient public var sections: [ChatSection]
    @Lenient public var chats: [String: ChatPlace]

    public init(pins: [String] = [], sections: [ChatSection] = [], chats: [String: ChatPlace] = [:]) {
        self.pins = pins
        self.sections = sections
        self.chats = chats
    }

    public func place(_ id: String) -> ChatPlace { chats[id] ?? ChatPlace() }
    public func isPinned(_ id: String) -> Bool { pins.contains(id) }
}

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

public struct ChatPlace: Codable, Hashable, Sendable {
    public var sectionId: String?
    @Lenient public var hidden: Bool
    @Lenient public var muted: Bool

    public init(sectionId: String? = nil, hidden: Bool = false, muted: Bool = false) {
        self.sectionId = sectionId
        self.hidden = hidden
        self.muted = muted
    }
}

public struct ChatPlacePatch: Encodable, Hashable, Sendable {
    public var pinned: Bool?
    public var sectionId: String??
    public var hidden: Bool?
    public var muted: Bool?

    public init(pinned: Bool? = nil, sectionId: String?? = nil, hidden: Bool? = nil, muted: Bool? = nil) {
        self.pinned = pinned
        self.sectionId = sectionId
        self.hidden = hidden
        self.muted = muted
    }

    enum CodingKeys: String, CodingKey { case pinned, sectionId, hidden, muted }

    public func encode(to encoder: any Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encodeIfPresent(pinned, forKey: .pinned)
        try c.encodeIfPresent(hidden, forKey: .hidden)
        try c.encodeIfPresent(muted, forKey: .muted)
        if let sectionId { try c.encode(sectionId, forKey: .sectionId) }
    }

    func applied(to list: ChatList, id: String) -> ChatList {
        var l = list
        var p = l.place(id)
        if let sectionId {
            p.sectionId = sectionId
            if sectionId != nil { l.pins.removeAll { $0 == id } }
        }
        if let hidden { p.hidden = hidden }
        if let muted { p.muted = muted }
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

struct SnoozeBody: Encodable {
    var until: Date?
    enum CodingKeys: String, CodingKey { case until }
    func encode(to encoder: any Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(until, forKey: .until)
    }
}

public enum DeletedKind: String, OpenEnum {
    case bot, group, routine, rule, secret
    case notification, meeting
    case unknown
    public static var unknownValue: Self { .unknown }
}

public struct DeletedThing: Codable, Hashable, Identifiable, Sendable {
    public var kind: DeletedKind
    public var id: String
    @Lenient public var name: String
    @Lenient public var detail: String
    public var avatar: Avatar?
    public var deletedAt: Date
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

public struct RestoreResult: Codable, Hashable, Sendable {
    public var kind: DeletedKind
    public var id: String
    @Lenient public var name: String
    @Lenient public var note: String
}

public enum SnoozeChoice: String, CaseIterable, Identifiable, Sendable {
    case hour, tonight, tomorrow, monday
    public var id: String { rawValue }

    public var title: String {
        switch self {
        case .hour: String(localized: "For 1 Hour")
        case .tonight: String(localized: "Until Tonight")
        case .tomorrow: String(localized: "Until Tomorrow")
        case .monday: String(localized: "Until Monday")
        }
    }

    public func date(from now: Date = Date(), calendar: Calendar = .current) -> Date? {
        func at(_ hour: Int, plusDays days: Int) -> Date? {
            calendar.date(byAdding: .day, value: days, to: now).flatMap { calendar.date(bySettingHour: hour, minute: 0, second: 0, of: $0) }
        }
        switch self {
        case .hour: return now.addingTimeInterval(3600)
        case .tonight: return calendar.component(.hour, from: now) < 17 ? at(18, plusDays: 0) : nil
        case .tomorrow: return at(9, plusDays: 1)
        case .monday:
            let days = (9 - calendar.component(.weekday, from: now)) % 7
            return days == 1 ? nil : at(9, plusDays: days == 0 ? 7 : days)
        }
    }

    public static func offered(at now: Date = Date(), calendar: Calendar = .current) -> [(choice: SnoozeChoice, date: Date)] {
        allCases.compactMap { c in c.date(from: now, calendar: calendar).map { (c, $0) } }
    }
}

public struct ChatLayout: Equatable, Sendable {
    public enum Kind: Hashable, Sendable {
        case pinned, section(String), rest, hidden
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

    public var visible: [ChatEntry] { parts.flatMap(\.visible) }

    public func others(than id: String) -> [ChatEntry] {
        parts.filter { $0.kind != .hidden }.flatMap(\.entries).filter { $0.id != id }
    }

    public init() {}

    public init(chats: [ChatEntry], list: ChatList, needsUser: Set<String> = [], unreadOnly: Bool = false,
                keep: Set<String> = [], showsHidden: Bool = false) {
        var byPart: [Kind: [ChatEntry]] = [:]
        let sectionIds = Set(list.sections.map(\.id))
        for entry in chats {
            let place = list.place(entry.id)
            let waits = needsUser.contains(entry.id)
            if unreadOnly, entry.unreadCount == 0, !waits, !keep.contains(entry.id) { continue }
            let kind: Kind
            if place.hidden, !(unreadOnly && waits) {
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
            parts.append(Part(kind: .pinned, title: String(localized: "Pinned"), folded: false, entries: pinned.sorted { (order[$0.id] ?? 0) < (order[$1.id] ?? 0) }))
        }
        for s in list.sections {
            let entries = byPart[.section(s.id)] ?? []
            if entries.isEmpty, unreadOnly { continue }
            parts.append(Part(kind: .section(s.id), title: s.name, folded: s.folded && !unreadOnly, entries: entries))
        }
        parts.append(Part(kind: .rest, title: String(localized: "Bots"), folded: false, entries: byPart[.rest] ?? []))
        if let hidden = byPart[.hidden] {
            parts.append(Part(kind: .hidden, title: String(localized: "Hidden"), folded: !showsHidden, entries: hidden))
        }
    }

    public func ordered(like other: ChatLayout) -> ChatLayout {
        let position = Dictionary(other.parts.flatMap(\.entries).enumerated().map { ($1.id, $0) }, uniquingKeysWith: { a, _ in a })
        var out = self
        for i in out.parts.indices where out.parts[i].kind != .pinned {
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
