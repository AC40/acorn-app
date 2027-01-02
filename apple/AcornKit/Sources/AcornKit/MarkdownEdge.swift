import Foundation

public enum MarkdownEdge {
    public static let longestLink = 400
    static let longestOpenName = 60

    public static func whole(_ text: Substring) -> Substring {
        let start = text.lastIndex(where: \.isNewline).map(text.index(after:)) ?? text.startIndex
        if isMarkerAlone(text[start...]) { return text[..<start] }
        let line = text[start...].suffix(longestLink)
        var open: Substring.Index?, closed = false, inAddress = false, depth = 0, nameLength = 0, inCode = false
        var i = line.startIndex
        while i < line.endIndex {
            let c = line[i], next = line.index(after: i)
            if c == "\\", next < line.endIndex { i = line.index(after: next); closed = false; continue }
            if c == "`", !inAddress { inCode.toggle() }
            if inAddress {
                if c == "(" { depth += 1 }
                if c == ")" {
                    depth -= 1
                    if depth == 0 { (open, closed, inAddress) = (nil, false, false) }
                }
            } else if !inCode {
                if closed {
                    if c == "(" { (inAddress, depth) = (true, 1) } else { (open, closed) = (nil, false) }
                }
                if c == "[", open == nil || (!closed && nameLength > longestOpenName) {
                    (open, nameLength) = (i, 0)
                } else if c == "]", open != nil, !inAddress {
                    closed = true
                } else {
                    nameLength += 1
                }
            }
            i = next
        }
        guard let open, closed || nameLength <= longestOpenName else { return text }
        let isPicture = open > line.startIndex && line[line.index(before: open)] == "!"
        return text[..<(isPicture ? line.index(before: open) : open)]
    }

    private static func isMarkerAlone(_ line: Substring) -> Bool {
        let marker = line.trimmingCharacters(in: .whitespaces)
        guard let first = marker.first, marker.utf8.count < 8 else { return false }
        if marker.allSatisfy({ $0 == "#" }) || marker.allSatisfy({ $0 == ">" }) { return true }
        if marker.count == 1 { return "-*+".contains(first) }
        return first.isNumber && ".)".contains(marker.last!) && marker.dropLast().allSatisfy(\.isNumber)
    }
}

extension Character {
    var standsAlone: Bool { unicodeScalars.first.map { (0x2E80...0xD7FF).contains($0.value) || (0xF900...0xFAFF).contains($0.value) || $0.value >= 0x20000 } ?? false }
}
