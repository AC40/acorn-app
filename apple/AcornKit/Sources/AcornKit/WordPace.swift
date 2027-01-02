import Foundation

public struct WordPace: Sendable {
    public static let beat = Duration.milliseconds(40)
    static let beatsPerBacklog = 10
    public static let mostWordsAtStart = 40

    public private(set) var shown = ""
    private var text = ""
    private var place = 0
    private var wordsPerBeat = 1
    private var isFinished = false

    public init() {}

    public var hasMore: Bool { text.utf8.index(text.startIndex, offsetBy: place) < nextPlace(after: 1) }

    public mutating func showAll(_ text: String, isFinished: Bool) {
        self.text = text
        self.isFinished = isFinished
        place = text.utf8.count
        shown = ""
        show()
    }

    public mutating func take(_ text: String, isFinished: Bool) {
        guard text.utf8.count >= place, text.utf8.starts(with: self.text.utf8.prefix(place)) else { return showAll(text, isFinished: isFinished) }
        self.text = text
        self.isFinished = isFinished
        let waiting = Self.words(in: text[text.utf8.index(text.startIndex, offsetBy: place)...])
        wordsPerBeat = max(waiting > 0 && hasMore ? wordsPerBeat : 1, (waiting + Self.beatsPerBacklog - 1) / Self.beatsPerBacklog)
        if !hasMore { show() }
    }

    public mutating func step() {
        place = text.utf8.distance(from: text.startIndex, to: nextPlace(after: wordsPerBeat))
        show()
        if !hasMore { wordsPerBeat = 1 }
    }

    private mutating func show() {
        let end = text.utf8.index(text.startIndex, offsetBy: place)
        let next = end == text.endIndex && isFinished ? text : String(MarkdownEdge.whole(text[..<end]))
        if next.utf8.count >= shown.utf8.count { shown = next }
    }

    private func nextPlace(after words: Int) -> String.Index {
        var i = text.utf8.index(text.startIndex, offsetBy: place), end = i, left = words, inWord = false
        while i < text.endIndex {
            let c = text[i], next = text.index(after: i)
            if c.isWhitespace {
                if inWord {
                    left -= 1
                    inWord = false
                }
                end = i
                if left == 0 { return i }
            } else if c.standsAlone {
                if inWord { left -= 1 }
                if left == 0 { return i }
                left -= 1
                inWord = false
                end = next
                if left == 0 { return next }
            } else {
                inWord = true
            }
            i = next
        }
        return isFinished ? text.endIndex : end
    }

    static func words(in text: Substring) -> Int {
        var count = 0, inWord = false
        for c in text {
            if c.isWhitespace { inWord = false } else if c.standsAlone { count += 1; inWord = false } else if !inWord { count += 1; inWord = true }
        }
        return count
    }

    public static func isShortStart(_ text: String) -> Bool { text.utf8.count < 2000 && words(in: text[...]) <= mostWordsAtStart }
}
