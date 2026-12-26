import Foundation

/// What differs between two texts, line by line; in a line that was changed,
/// word by word. For the history of a bot's instructions.
nonisolated struct TextChanges: Equatable, Sendable {
    /// A piece of a line; `changed` when the other text does not have it.
    nonisolated struct Piece: Equatable, Sendable {
        var text: String
        var changed: Bool
    }
    nonisolated enum Row: Equatable, Sendable {
        case same(String)
        case removed([Piece])
        case added([Piece])
        /// Lines that are the same in both and are not shown.
        case skipped(Int)
    }
    var rows: [Row]
    var added = 0
    var removed = 0
    /// Lines that are still there with other words.
    var changed = 0

    /// Same lines around a change that are shown.
    static let context = 2

    init(from old: String, to new: String) {
        let a = Self.lines(old), b = Self.lines(new)
        let diff = b.difference(from: a)
        var gone = Set<Int>(), came = Set<Int>()
        for change in diff {
            switch change {
            case .remove(let i, _, _): gone.insert(i)
            case .insert(let i, _, _): came.insert(i)
            }
        }
        removed = gone.count
        added = came.count
        var all: [Row] = []
        var i = 0, j = 0
        while i < a.count || j < b.count {
            var out: [String] = [], into: [String] = []
            while i < a.count, gone.contains(i) { out.append(a[i]); i += 1 }
            while j < b.count, came.contains(j) { into.append(b[j]); j += 1 }
            if out.isEmpty, into.isEmpty {
                all.append(.same(a[i]))
                i += 1
                j += 1
                continue
            }
            // Lines that stand for each other are compared by their words.
            let pairs = zip(out, into).map { Self.words(from: $0, to: $1) }
            changed += pairs.count
            all += out.enumerated().map { n, line in .removed(n < pairs.count ? pairs[n].0 : [Piece(text: line, changed: true)]) }
            all += into.enumerated().map { n, line in .added(n < pairs.count ? pairs[n].1 : [Piece(text: line, changed: true)]) }
        }
        added -= changed
        removed -= changed
        rows = Self.fold(all)
    }

    var isEmpty: Bool { added == 0 && removed == 0 && changed == 0 }

    /// "2 lines changed, 1 added".
    var summary: String {
        var parts: [String] = []
        if changed > 0 { parts.append(changed == 1 ? String(localized: "1 line changed") : String(localized: "\(changed) lines changed")) }
        if added > 0 { parts.append(!parts.isEmpty ? String(localized: "\(added) added") : added == 1 ? String(localized: "1 line added") : String(localized: "\(added) lines added")) }
        if removed > 0 { parts.append(!parts.isEmpty ? String(localized: "\(removed) removed") : removed == 1 ? String(localized: "1 line removed") : String(localized: "\(removed) lines removed")) }
        return parts.isEmpty ? String(localized: "No difference") : parts.joined(separator: ", ")
    }

    private static func lines(_ text: String) -> [String] {
        text.isEmpty ? [] : text.split(separator: "\n", omittingEmptySubsequences: false).map(String.init)
    }

    /// Long runs of same lines become one row; not for a single line.
    private static func fold(_ rows: [Row]) -> [Row] {
        var out: [Row] = []
        var i = 0
        while i < rows.count {
            guard case .same = rows[i] else { out.append(rows[i]); i += 1; continue }
            var end = i
            while end < rows.count, case .same = rows[end] { end += 1 }
            let head = i == 0 ? 0 : context, tail = end == rows.count ? 0 : context
            let hidden = end - i - head - tail
            if hidden > 1 {
                out += rows[i..<(i + head)]
                out.append(.skipped(hidden))
                out += rows[(end - tail)..<end]
            } else {
                out += rows[i..<end]
            }
            i = end
        }
        return out
    }

    /// The words of two lines, marked where they differ. Lines with little in
    /// common are marked whole: single words in common would only confuse.
    static func words(from old: String, to new: String) -> ([Piece], [Piece]) {
        let a = tokens(old), b = tokens(new)
        var gone = Set<Int>(), came = Set<Int>()
        for change in b.difference(from: a) {
            switch change {
            case .remove(let i, _, _): gone.insert(i)
            case .insert(let i, _, _): came.insert(i)
            }
        }
        let same = a.indices.filter { !gone.contains($0) && !a[$0].allSatisfy(\.isWhitespace) }.count
        let most = max(a.filter { !$0.allSatisfy(\.isWhitespace) }.count, b.filter { !$0.allSatisfy(\.isWhitespace) }.count)
        guard same * 3 >= most else { return ([Piece(text: old, changed: true)], [Piece(text: new, changed: true)]) }
        return (pieces(a, gone), pieces(b, came))
    }

    private static func tokens(_ line: String) -> [String] {
        var out: [String] = []
        for c in line {
            if let last = out.last?.last, last.isLetter || last.isNumber, c.isLetter || c.isNumber { out[out.count - 1].append(c) } else { out.append(String(c)) }
        }
        return out
    }

    private static func pieces(_ tokens: [String], _ marked: Set<Int>) -> [Piece] {
        var out: [Piece] = []
        for (i, t) in tokens.enumerated() {
            let changed = marked.contains(i)
            if out.last?.changed == changed { out[out.count - 1].text += t } else { out.append(Piece(text: t, changed: changed)) }
        }
        return out
    }
}
