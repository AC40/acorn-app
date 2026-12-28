import Foundation

public struct DictationDraft: Equatable, Sendable {
    public private(set) var original: String
    public private(set) var prefix: String
    public private(set) var suffix: String
    public private(set) var words = ""
    public private(set) var isFrozen = false

    public init(text: String, cursor: Int?) {
        original = text
        let u = text.utf16
        let at = cursor.flatMap { u.index(u.startIndex, offsetBy: $0, limitedBy: u.endIndex) }.flatMap { String.Index($0, within: text) } ?? text.endIndex
        prefix = String(text[..<at])
        suffix = String(text[at...])
    }

    public var text: String { words.isEmpty ? prefix + suffix : head + tail }

    public var cursor: Int { words.isEmpty ? prefix.utf16.count : head.utf16.count }

    public var count: Int { words.split(whereSeparator: \.isWhitespace).count }

    private var head: String {
        let glue = prefix.isEmpty || prefix.last!.isWhitespace || "(\"“„[/".contains(prefix.last!) ? "" : " "
        return prefix + glue + words
    }

    private var tail: String {
        guard let first = suffix.first, first.isLetter || first.isNumber else { return suffix }
        return " " + suffix
    }

    public mutating func say(_ all: String) {
        if !isFrozen { words = all }
    }

    public mutating func edited(to new: String) -> Bool {
        guard !isFrozen, new != text else { return isFrozen }
        if new.hasSuffix(tail), words.isEmpty || new.dropLast(tail.count).hasSuffix(words) {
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
