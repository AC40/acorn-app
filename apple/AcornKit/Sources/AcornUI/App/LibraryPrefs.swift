import Foundation

/// The Library: what you and your bots make and do. What bots may use, and how
/// Acorn works, is in Settings. This is the part of it in the Mac sidebar:
/// which pages are pinned, and the two folds. Pinned pages show under
/// "Library", the others under "More", at the end. Kept on the device, like
/// the folds of the bot list.
public struct LibraryPrefs: Equatable, Sendable {
    /// The pins of an install from before Connections and Secrets went to Settings.
    private static let oldPins: Set<LibraryPage> = [.routines, .meetings, .tasks, .files, .pages]

    /// A new install pins all of it. Who wants less moves a page to "More".
    public var pins = Set(LibraryPage.allCases)
    /// The whole Library is folded to its title.
    public var folded = false
    /// Pages of features that are turned off (not kept: the server knows it).
    var hidden: Set<LibraryPage> = []
    /// "More" is open.
    public var showsMore = false

    /// Every page that is there now.
    var shown: [LibraryPage] { LibraryPage.allCases.filter { !hidden.contains($0) } }
    /// Pinned pages, in the Library's own order.
    public var pinned: [LibraryPage] { LibraryPage.allCases.filter { pins.contains($0) && !hidden.contains($0) } }
    /// The rest, for "More".
    public var more: [LibraryPage] { LibraryPage.allCases.filter { !pins.contains($0) && !hidden.contains($0) } }

    /// The rows on screen, top to bottom: the order the arrow keys follow.
    public var visible: [LibraryPage] {
        guard !folded else { return [] }
        return pinned + (showsMore ? more : [])
    }

    public mutating func setPinned(_ page: LibraryPage, _ on: Bool) {
        if on { pins.insert(page) } else { pins.remove(page) }
    }

    static let pinsKey = "library.pins", foldedKey = "library.folded", moreKey = "library.more", slimKey = "library.slim", knownKey = "library.known"

    static func load(_ d: UserDefaults = .standard) -> LibraryPrefs {
        var p = LibraryPrefs(folded: d.bool(forKey: foldedKey), showsMore: d.bool(forKey: moreKey))
        if let names = d.stringArray(forKey: pinsKey) {
            // A page that came with an update is pinned as on a new install.
            let known = d.stringArray(forKey: knownKey) ?? LibraryPage.allCases.map(\.rawValue)
            p.pins = Set(LibraryPage.allCases.filter { names.contains($0.rawValue) || !known.contains($0.rawValue) })
            // Nobody had chosen those: now there is room for the others too.
            if !d.bool(forKey: slimKey), p.pins == oldPins { p.pins = Set(LibraryPage.allCases) }
        }
        return p
    }

    func save(_ d: UserDefaults = .standard) {
        d.set(LibraryPage.allCases.filter(pins.contains).map(\.rawValue), forKey: Self.pinsKey)
        d.set(LibraryPage.allCases.map(\.rawValue), forKey: Self.knownKey)
        d.set(true, forKey: Self.slimKey)
        d.set(folded, forKey: Self.foldedKey)
        d.set(showsMore, forKey: Self.moreKey)
    }
}
