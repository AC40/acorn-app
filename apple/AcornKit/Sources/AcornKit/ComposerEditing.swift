import Foundation

/// One change to the message field: put `text` in place of `range`, then
/// select `selection`. Ranges count UTF-16 units, as text views do.
public struct ComposerEdit: Equatable, Sendable {
    public var range: NSRange
    public var text: String
    public var selection: NSRange

    public init(range: NSRange, text: String, selection: NSRange) {
        self.range = range
        self.text = text
        self.selection = selection
    }

    public func applied(to s: String) -> String {
        (s as NSString).replacingCharacters(in: range, with: text)
    }

    /// The smallest edit that turns `old` into `new`, so that a text view
    /// changes (and undoes) only the part that differs.
    public static func between(_ old: String, _ new: String, selection: NSRange) -> ComposerEdit {
        let a = Array(old.utf16), b = Array(new.utf16)
        var prefix = 0
        while prefix < a.count, prefix < b.count, a[prefix] == b[prefix] { prefix += 1 }
        // Never split a surrogate pair.
        if prefix > 0, prefix < a.count, UTF16.isTrailSurrogate(a[prefix]) { prefix -= 1 }
        var suffix = 0
        while suffix < a.count - prefix, suffix < b.count - prefix, a[a.count - 1 - suffix] == b[b.count - 1 - suffix] { suffix += 1 }
        if suffix > 0, suffix < a.count - prefix, UTF16.isTrailSurrogate(a[a.count - suffix]) { suffix -= 1 }
        let range = NSRange(location: prefix, length: a.count - prefix - suffix)
        let text = String(decoding: b[prefix..<(b.count - suffix)], as: UTF16.self)
        return ComposerEdit(range: range, text: text, selection: selection)
    }
}

/// Text editing in the message field, after the editors people know
/// (T3 Code, GitHub, Slack): lists that continue on a new line, Tab to
/// nest a list item, Markdown wrapping for bold, italic and code, and a
/// link made from a pasted address.
public enum ComposerEditing {

    // MARK: Lists

    /// A Markdown list item at the start of a line.
    struct ListItem: Equatable {
        enum Kind: Equatable {
            case bullet(Character)
            case ordered(Int, Character)
        }
        var indent: String
        var kind: Kind
        /// `- [ ] ` and `- [x] `: a task.
        var task: Bool
        /// UTF-16 length of the indent, marker, task box and spaces.
        var prefixLength: Int

        var indentWidth: Int { ComposerEditing.width(indent) }
        /// The marker without the indent: "- ", "2. ", "- [ ] ".
        var marker: String {
            let base: String
            switch kind {
            case .bullet(let c): base = "\(c) "
            case .ordered(let n, let d): base = "\(n)\(d) "
            }
            return task ? base + "[ ] " : base
        }
        /// The marker the next item gets.
        var next: ListItem {
            var n = self
            if case .ordered(let i, let d) = kind { n.kind = .ordered(i + 1, d) }
            return n
        }
        var isOrdered: Bool { if case .ordered = kind { true } else { false } }
        /// Columns from the indent to the content: where a nested item starts.
        var markerWidth: Int {
            switch kind {
            case .bullet: 2
            case .ordered(let n, _): String(n).count + 2
            }
        }
    }

    static func width(_ indent: some StringProtocol) -> Int {
        indent.reduce(0) { $0 + ($1 == "\t" ? 4 : 1) }
    }

    /// The list item a line starts with, if any. A marker needs a space after it.
    static func listItem(_ line: some StringProtocol) -> ListItem? {
        let chars = Array(line)
        var i = 0
        while i < chars.count, chars[i] == " " || chars[i] == "\t" { i += 1 }
        let indent = String(chars[..<i])
        var kind: ListItem.Kind
        if i < chars.count, "-*+".contains(chars[i]) {
            kind = .bullet(chars[i])
            i += 1
        } else {
            var j = i
            while j < chars.count, chars[j].isASCII, chars[j].isNumber, j - i < 9 { j += 1 }
            guard j > i, j < chars.count, chars[j] == "." || chars[j] == ")", let n = Int(String(chars[i..<j])) else { return nil }
            kind = .ordered(n, chars[j])
            i = j + 1
        }
        guard i < chars.count, chars[i] == " " else { return nil }
        i += 1
        var task = false
        if i + 2 < chars.count, chars[i] == "[", " xX".contains(chars[i + 1]), chars[i + 2] == "]",
           i + 3 == chars.count || chars[i + 3] == " " {
            task = true
            i = min(i + 4, chars.count)
        }
        let prefix = String(chars[..<i]).utf16.count
        return ListItem(indent: indent, kind: kind, task: task, prefixLength: prefix)
    }

    /// The lines of a text and where each starts (UTF-16).
    struct Lines {
        var lines: [String]
        var starts: [Int]
        init(_ text: String) {
            lines = text.components(separatedBy: "\n")
            starts = []
            var at = 0
            for l in lines {
                starts.append(at)
                at += l.utf16.count + 1
            }
        }
        /// The line holding a UTF-16 offset.
        func index(of offset: Int) -> Int {
            var i = 0
            while i + 1 < starts.count, starts[i + 1] <= offset { i += 1 }
            return i
        }
        var text: String { lines.joined(separator: "\n") }
    }

    /// Shift-Return (or Return where it makes a new line) in a list item:
    /// the new line gets the next marker ("1." → "2.", "- [x]" → "- [ ]").
    /// In an empty item it ends the list instead, or lifts a nested item
    /// one level. Nil when the cursor is not in a list item.
    public static func newLine(in text: String, selection: NSRange) -> ComposerEdit? {
        guard selection.length == 0 else { return nil }
        var doc = Lines(text)
        let li = doc.index(of: selection.location)
        let line = doc.lines[li]
        guard let item = listItem(line) else { return nil }
        let col = selection.location - doc.starts[li]
        guard col >= item.prefixLength else { return nil }
        let ns = line as NSString
        let content = ns.substring(from: item.prefixLength)

        if content.trimmingCharacters(in: .whitespaces).isEmpty {
            // An empty item: lift a nested one, else end the list.
            if let parent = parentIndex(doc, of: li) {
                let p = listItem(doc.lines[parent])!
                doc.lines[li] = p.indent + p.next.marker
                renumber(&doc, around: li)
            } else {
                doc.lines[li] = ""
            }
            let caret = doc.starts[li] + doc.lines[li].utf16.count
            let new = doc.text
            return .between(text, new, selection: NSRange(location: caret, length: 0))
        }

        let before = ns.substring(to: col)
        let after = ns.substring(from: col)
        let next = item.indent + item.next.marker
        doc.lines[li] = before
        doc.lines.insert(next + after, at: li + 1)
        doc = Lines(doc.text)
        renumber(&doc, around: li + 1)
        let caret = doc.starts[li + 1] + next.utf16.count
        return .between(text, doc.text, selection: NSRange(location: caret, length: 0))
    }

    /// Tab on list items: each selected item nests under the one above.
    /// Nil when the cursor's line is not a list item.
    public static func indent(in text: String, selection: NSRange) -> ComposerEdit? {
        shiftItems(in: text, selection: selection, deeper: true)
    }

    /// Shift-Tab on list items: each selected nested item moves up a level.
    public static func outdent(in text: String, selection: NSRange) -> ComposerEdit? {
        shiftItems(in: text, selection: selection, deeper: false)
    }

    private static func shiftItems(in text: String, selection: NSRange, deeper: Bool) -> ComposerEdit? {
        var doc = Lines(text)
        let first = doc.index(of: selection.location)
        let endOffset = selection.location + selection.length
        var last = doc.index(of: endOffset)
        // A selection that ends at the start of a line leaves that line out.
        if selection.length > 0, last > first, endOffset == doc.starts[last] { last -= 1 }
        guard (first...last).contains(where: { listItem(doc.lines[$0]) != nil }) else { return nil }
        let caretFromEnd = doc.starts[first] + doc.lines[first].utf16.count - selection.location
        for li in first...last {
            guard let item = listItem(doc.lines[li]) else { continue }
            let newIndent: String
            if deeper {
                // Under the item above at the same level; the first item stays.
                guard let sibling = previousSibling(doc, of: li), let s = listItem(doc.lines[sibling]) else { continue }
                newIndent = s.indent + String(repeating: " ", count: s.markerWidth)
            } else {
                guard let parent = parentIndex(doc, of: li), let p = listItem(doc.lines[parent]) else { continue }
                newIndent = p.indent
            }
            var moved = item
            moved.indent = newIndent
            // A nested numbered list starts at 1; renumbering fixes the rest.
            if case .ordered(_, let d) = item.kind { moved.kind = .ordered(1, d) }
            doc.lines[li] = newIndent + moved.marker + (doc.lines[li] as NSString).substring(from: item.prefixLength)
        }
        doc = Lines(doc.text)
        renumber(&doc, around: first)
        renumber(&doc, around: last)
        let new = doc.text
        if new == text { return ComposerEdit(range: NSRange(location: selection.location, length: 0), text: "", selection: selection) }
        let lineStart = doc.starts[first]
        if selection.length == 0 {
            // The cursor stays on the same character, never inside the marker.
            let lineEnd = lineStart + doc.lines[first].utf16.count
            let content = lineStart + (listItem(doc.lines[first])?.prefixLength ?? 0)
            let caret = min(max(lineEnd - caretFromEnd, content), lineEnd)
            return .between(text, new, selection: NSRange(location: caret, length: 0))
        }
        let end = doc.starts[last] + doc.lines[last].utf16.count
        return .between(text, new, selection: NSRange(location: lineStart, length: end - lineStart))
    }

    /// The item above at the same level, without leaving the list.
    static func previousSibling(_ doc: Lines, of li: Int) -> Int? {
        guard let item = listItem(doc.lines[li]) else { return nil }
        var i = li - 1
        while i >= 0 {
            let line = doc.lines[i]
            if line.trimmingCharacters(in: .whitespaces).isEmpty { return nil }
            if let other = listItem(line) {
                if other.indentWidth == item.indentWidth { return i }
                if other.indentWidth < item.indentWidth { return nil }
            } else if width(line.prefix { $0 == " " || $0 == "\t" }) <= item.indentWidth {
                return nil
            }
            i -= 1
        }
        return nil
    }

    /// The item a nested item belongs to.
    static func parentIndex(_ doc: Lines, of li: Int) -> Int? {
        guard let item = listItem(doc.lines[li]), item.indentWidth > 0 else { return nil }
        var i = li - 1
        while i >= 0 {
            let line = doc.lines[i]
            if line.trimmingCharacters(in: .whitespaces).isEmpty { return nil }
            if let other = listItem(line), other.indentWidth < item.indentWidth { return i }
            i -= 1
        }
        return nil
    }

    /// Numbers each level of the list around a line in order: an item
    /// after a numbered sibling gets that number plus one. The first item
    /// of a level keeps the number it has.
    static func renumber(_ doc: inout Lines, around li: Int) {
        guard doc.lines.indices.contains(li) else { return }
        let blank: (String) -> Bool = { $0.trimmingCharacters(in: .whitespaces).isEmpty }
        var start = li, end = li
        while start > 0, !blank(doc.lines[start - 1]) { start -= 1 }
        while end + 1 < doc.lines.count, !blank(doc.lines[end + 1]) { end += 1 }
        // Open levels: indent width and the last number there (nil after a bullet).
        var levels: [(width: Int, number: Int?)] = []
        var changed = false
        for i in start...end {
            guard var item = listItem(doc.lines[i]) else { continue }
            let w = item.indentWidth
            while let top = levels.last, top.width > w { levels.removeLast() }
            if case .ordered(let n, let d) = item.kind {
                var number = n
                if let top = levels.last, top.width == w, let last = top.number { number = last + 1 }
                if number != n {
                    let rest = (doc.lines[i] as NSString).substring(from: item.prefixLength)
                    item.kind = .ordered(number, d)
                    doc.lines[i] = item.indent + item.marker + rest
                    changed = true
                }
                if let top = levels.last, top.width == w { levels[levels.count - 1].number = number } else { levels.append((w, number)) }
            } else {
                if let top = levels.last, top.width == w { levels[levels.count - 1].number = nil } else { levels.append((w, nil)) }
            }
        }
        if changed { doc = Lines(doc.text) }
    }

    // MARK: Markdown wrapping

    /// ⌘B, ⌘I, ⌘E: wraps the selection in `marker` ("**", "_", "`"), or
    /// takes the markers away when they are there. Without a selection it
    /// puts the cursor between a new pair.
    public static func toggleWrap(in text: String, selection: NSRange, marker: String) -> ComposerEdit {
        let ns = text as NSString
        let m = marker.utf16.count
        let sel = selection
        let selected = ns.substring(with: sel)
        // The markers are part of the selection: "**bold**".
        if sel.length >= 2 * m, selected.hasPrefix(marker), selected.hasSuffix(marker) {
            let inner = (selected as NSString).substring(with: NSRange(location: m, length: sel.length - 2 * m))
            return ComposerEdit(range: sel, text: inner, selection: NSRange(location: sel.location, length: inner.utf16.count))
        }
        // The markers sit just outside the selection (or around the cursor).
        if sel.location >= m, sel.location + sel.length + m <= ns.length,
           ns.substring(with: NSRange(location: sel.location - m, length: m)) == marker,
           ns.substring(with: NSRange(location: sel.location + sel.length, length: m)) == marker,
           !(marker == "*" && sel.location >= 2 && ns.substring(with: NSRange(location: sel.location - 2, length: 2)) == "**") {
            return ComposerEdit(range: NSRange(location: sel.location - m, length: sel.length + 2 * m), text: selected,
                                selection: NSRange(location: sel.location - m, length: sel.length))
        }
        // Spaces at the ends stay outside: "**word** " not "**word **".
        let lead = selected.prefix { $0 == " " }.utf16.count
        let trail = sel.length > lead ? selected.reversed().prefix { $0 == " " }.count : 0
        let core = (selected as NSString).substring(with: NSRange(location: lead, length: sel.length - lead - trail))
        let wrapped = String(repeating: " ", count: lead) + marker + core + marker + String(repeating: " ", count: trail)
        return ComposerEdit(range: sel, text: wrapped, selection: NSRange(location: sel.location + lead + m, length: core.utf16.count))
    }

    /// The closing character for a character typed over a selection, which
    /// then wraps the selection (as in code editors and GitHub).
    public static func pairs(_ typed: String) -> String? {
        switch typed {
        case "`": "`"
        case "*": "*"
        case "_": "_"
        case "~": "~"
        case "\"": "\""
        case "(": ")"
        case "[": "]"
        case "{": "}"
        default: nil
        }
    }

    /// Typing an opening character over a selection wraps it. Nil when
    /// nothing is selected or the character does not wrap.
    public static func wrapSelection(in text: String, selection: NSRange, typed: String) -> ComposerEdit? {
        guard selection.length > 0, let close = pairs(typed) else { return nil }
        let selected = (text as NSString).substring(with: selection)
        let open = typed.utf16.count
        return ComposerEdit(range: selection, text: typed + selected + close,
                            selection: NSRange(location: selection.location + open, length: selection.length))
    }

    // MARK: Paste

    /// A web address pasted over selected words makes a Markdown link,
    /// `[words](address)`. Nil when that does not apply.
    public static func pasteLink(in text: String, selection: NSRange, pasted: String) -> ComposerEdit? {
        guard selection.length > 0 else { return nil }
        let address = pasted.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !address.contains(where: \.isWhitespace), let url = URL(string: address),
              let scheme = url.scheme?.lowercased(), scheme == "http" || scheme == "https", url.host?.isEmpty == false else { return nil }
        let words = (text as NSString).substring(with: selection)
        guard !words.contains("\n"), !words.trimmingCharacters(in: .whitespaces).isEmpty,
              URL(string: words.trimmingCharacters(in: .whitespaces))?.scheme == nil else { return nil }
        let link = "[\(words)](\(address))"
        return ComposerEdit(range: selection, text: link, selection: NSRange(location: selection.location + link.utf16.count, length: 0))
    }
}
