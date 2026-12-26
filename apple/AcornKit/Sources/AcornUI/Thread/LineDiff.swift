import Foundation

/// What an edit changed in a file, line by line, with the unchanged lines
/// around each change.
struct LineDiff: Equatable {
    enum Line: Equatable {
        case same(String), added(String), removed(String)
        /// So many unchanged lines are left out here.
        case unchanged(Int)
    }

    private(set) var lines: [Line] = []
    private(set) var added = 0
    private(set) var removed = 0

    /// Above this many lines between the first and the last change, the whole
    /// part counts as replaced: the search for the shortest list of changes
    /// takes time and memory with the square of it.
    private static let most = 4_000
    private static let context = 3

    /// The edits of the calls on screen. The row and the opened call both ask,
    /// each time they are drawn.
    @MainActor private static var known: [FileDiff: LineDiff] = [:]

    @MainActor static func of(_ diff: FileDiff) -> LineDiff {
        if let hit = known[diff] { return hit }
        let new = LineDiff(old: diff.oldText ?? "", new: diff.newText)
        if known.count > 100 { known.removeAll() }
        known[diff] = new
        return new
    }

    init(old: String, new: String) {
        let old = Self.split(old), new = Self.split(new)
        let head = zip(old, new).prefix { $0 == $1 }.count
        let tail = zip(old.dropFirst(head).reversed(), new.dropFirst(head).reversed()).prefix { $0 == $1 }.count
        let a = old[head..<(old.count - tail)], b = new[head..<(new.count - tail)]

        var all = old[..<head].map(Line.same)
        if a.count + b.count > Self.most {
            all += a.map(Line.removed) + b.map(Line.added)
        } else {
            all += Self.changes(Array(a), Array(b))
        }
        all += old[(old.count - tail)...].map(Line.same)

        for line in all {
            switch line {
            case .added: added += 1
            case .removed: removed += 1
            case .same, .unchanged: break
            }
        }
        lines = Self.withoutLongRuns(all)
    }

    /// An empty text has no line at all.
    private static func split(_ text: String) -> [String] { text.isEmpty ? [] : text.components(separatedBy: "\n") }

    private static func changes(_ old: [String], _ new: [String]) -> [Line] {
        var gone: Set<Int> = [], come: Set<Int> = []
        for change in new.difference(from: old) {
            switch change {
            case .remove(let i, _, _): gone.insert(i)
            case .insert(let i, _, _): come.insert(i)
            }
        }
        var out: [Line] = [], i = 0, j = 0
        while i < old.count || j < new.count {
            if gone.contains(i) {
                out.append(.removed(old[i]))
                i += 1
            } else if come.contains(j) {
                out.append(.added(new[j]))
                j += 1
            } else {
                out.append(.same(old[i]))
                i += 1
                j += 1
            }
        }
        return out
    }

    /// Of a long unchanged stretch only the lines next to a change stay.
    private static func withoutLongRuns(_ all: [Line]) -> [Line] {
        var out: [Line] = [], i = 0
        while i < all.count {
            guard case .same = all[i] else {
                out.append(all[i])
                i += 1
                continue
            }
            let end = all[i...].firstIndex { if case .same = $0 { false } else { true } } ?? all.count
            if end - i > 2 * context + 1 {
                let before = i == 0 ? 0 : context, after = end == all.count ? 0 : context
                out += all[i..<(i + before)]
                out.append(.unchanged(end - i - before - after))
                out += all[(end - after)..<end]
            } else {
                out += all[i..<end]
            }
            i = end
        }
        return out
    }
}
