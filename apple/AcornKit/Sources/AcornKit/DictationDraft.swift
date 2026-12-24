import Foundation

/// The message field while the user dictates into it: what stood before and
/// after the cursor, and the words between, which change until they are final.
public struct DictationDraft: Equatable, Sendable {
    /// The field before the first word, to go back to.
    public private(set) var original: String
    public private(set) var prefix: String
    public private(set) var suffix: String
    public private(set) var words = ""
    /// The user changed the words themselves: they stay as they are now.
    public private(set) var isFrozen = false

    /// `cursor` counts UTF-16 units; nil is the end.
    public init(text: String, cursor: Int?) {
        original = text
        let u = text.utf16
        let at = cursor.flatMap { u.index(u.startIndex, offsetBy: $0, limitedBy: u.endIndex) }.flatMap { String.Index($0, within: text) } ?? text.endIndex
        prefix = String(text[..<at])
        suffix = String(text[at...])
    }

    /// The whole field.
    public var text: String { words.isEmpty ? prefix + suffix : head + tail }

    /// Where the cursor belongs: after the last word (UTF-16).
    public var cursor: Int { words.isEmpty ? prefix.utf16.count : head.utf16.count }

    /// How many words were added.
    public var count: Int { words.split(whereSeparator: \.isWhitespace).count }

    private var head: String {
        let glue = prefix.isEmpty || prefix.last!.isWhitespace || "(\"“„[/".contains(prefix.last!) ? "" : " "
        return prefix + glue + words
    }

    private var tail: String {
        guard let first = suffix.first, first.isLetter || first.isNumber else { return suffix }
        return " " + suffix
    }

    /// Takes all words so far.
    public mutating func say(_ all: String) {
        if !isFrozen { words = all }
    }

    /// The user typed while the words came in. An edit before or after the
    /// words moves them; an edit in them freezes them. True when frozen now.
    public mutating func edited(to new: String) -> Bool {
        guard !isFrozen, new != text else { return isFrozen }
        if new.hasSuffix(tail), words.isEmpty || new.dropLast(tail.count).hasSuffix(words) {
            // Before the words. (An empty field grows here, too.)
            let head = new.dropLast(tail.count)
            prefix = String(words.isEmpty ? head : head.dropLast(words.count))
            original = prefix + suffix
        } else if new.hasPrefix(head) {
            suffix = String(new.dropFirst(head.count))
            original = prefix + suffix
        } else {
            isFrozen = true
        }
        return isFrozen
    }
}
