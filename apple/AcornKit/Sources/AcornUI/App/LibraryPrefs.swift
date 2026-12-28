import Foundation

public struct LibraryPrefs: Equatable, Sendable {
    private static let oldPins: Set<LibraryPage> = [.routines, .meetings, .tasks, .files, .pages]

    public var pins = Set(LibraryPage.allCases)
    public var folded = false
    var hidden: Set<LibraryPage> = []
    public var showsMore = false

    var shown: [LibraryPage] { LibraryPage.allCases.filter { !hidden.contains($0) } }
    public var pinned: [LibraryPage] { LibraryPage.allCases.filter { pins.contains($0) && !hidden.contains($0) } }
    public var more: [LibraryPage] { LibraryPage.allCases.filter { !pins.contains($0) && !hidden.contains($0) } }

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
            let known = d.stringArray(forKey: knownKey) ?? LibraryPage.allCases.map(\.rawValue)
            p.pins = Set(LibraryPage.allCases.filter { names.contains($0.rawValue) || !known.contains($0.rawValue) })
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
