import Foundation

/// The Library part of the Mac sidebar: which pages are pinned, and the two
/// folds. Pinned pages show under "Library"; the others under "More", at the
/// end. Kept on the device, like the folds of the bot list.
public struct LibraryPrefs: Equatable, Sendable {
    /// Every page of the Library, in the order they are shown.
    public static let all: [SidebarItem] = [.routines, .meetings, .tasks, .files, .pages, .connections, .secrets, .skills, .usage]
    /// What a new install pins: the pages used every day. Setup pages wait under "More".
    public static let defaultPins: [SidebarItem] = [.routines, .meetings, .tasks, .files, .pages]

    public var pins: Set<SidebarItem> = Set(Self.defaultPins)
    /// The whole Library is folded to its title.
    public var folded = false
    /// "More" is open.
    public var showsMore = false

    /// Pinned pages, in the Library's own order.
    public var pinned: [SidebarItem] { Self.all.filter { pins.contains($0) } }
    /// The rest, for "More".
    public var more: [SidebarItem] { Self.all.filter { !pins.contains($0) } }

    /// The rows on screen, top to bottom: the order the arrow keys follow.
    public var visible: [SidebarItem] {
        guard !folded else { return [] }
        return pinned + (showsMore ? more : [])
    }

    public mutating func setPinned(_ item: SidebarItem, _ on: Bool) {
        guard Self.all.contains(item) else { return }
        if on { pins.insert(item) } else { pins.remove(item) }
    }

    static let pinsKey = "library.pins", foldedKey = "library.folded", moreKey = "library.more", knownKey = "library.known"
    /// The pages there were before `knownKey` was kept.
    private static let firstPages = ["routines", "tasks", "files", "pages", "connections", "secrets", "skills", "usage"]

    static func load(_ d: UserDefaults = .standard) -> LibraryPrefs {
        var p = LibraryPrefs(folded: d.bool(forKey: foldedKey), showsMore: d.bool(forKey: moreKey))
        if let names = d.stringArray(forKey: pinsKey) {
            // A page that came with an update is pinned as on a new install.
            let known = d.stringArray(forKey: knownKey) ?? firstPages
            p.pins = Set(Self.all.filter { names.contains($0.libraryKey) || (!known.contains($0.libraryKey) && defaultPins.contains($0)) })
        }
        return p
    }

    func save(_ d: UserDefaults = .standard) {
        d.set(pinned.map(\.libraryKey), forKey: Self.pinsKey)
        d.set(Self.all.map(\.libraryKey), forKey: Self.knownKey)
        d.set(folded, forKey: Self.foldedKey)
        d.set(showsMore, forKey: Self.moreKey)
    }
}

extension SidebarItem {
    /// The name a Library page is saved under.
    public var libraryKey: String {
        switch self {
        case .routines: "routines"
        case .meetings: "meetings"
        case .tasks: "tasks"
        case .files: "files"
        case .pages: "pages"
        case .connections: "connections"
        case .secrets: "secrets"
        case .skills: "skills"
        case .usage: "usage"
        case .inbox, .bot, .group, .page, .meeting: ""
        }
    }
}
