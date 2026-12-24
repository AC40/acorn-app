import Foundation

extension String {
    /// The first letter belongs to a script that runs from right to left.
    public var startsRightToLeft: Bool {
        guard let first = unicodeScalars.first(where: { $0.properties.isAlphabetic }) else { return false }
        return first.isRightToLeft
    }

    /// For a name inside a line of English words. Without this an Arabic name
    /// turns the order of the words and signs around it.
    public var isolated: String { unicodeScalars.contains(where: \.isRightToLeft) ? "\u{2068}\(self)\u{2069}" : self }

    /// A file name that keeps its ending at the end: "عقد.pdf" showed as "pdf.عقد".
    public var isolatedFileName: String {
        guard unicodeScalars.contains(where: \.isRightToLeft) else { return self }
        let ns = self as NSString, ending = ns.pathExtension
        return "\u{200E}" + ns.deletingPathExtension.isolated + (ending.isEmpty ? "" : "." + ending)
    }

    /// What a program answered, not a sentence for people: an address, JSON, a path of a stack.
    public var isRawError: Bool { contains("://") || contains("{\"") || hasPrefix("{") || hasPrefix("[") || hasPrefix("<") }
}

extension Unicode.Scalar {
    var isRightToLeft: Bool {
        switch value {
        case 0x0590...0x08FF, 0xFB1D...0xFDFF, 0xFE70...0xFEFC, 0x10800...0x10FFF, 0x1E800...0x1EFFF: true
        default: false
        }
    }
}

extension Int {
    /// "1 step", "1,284 steps".
    public func counted(_ one: String, _ many: String? = nil) -> String { "\(formatted()) \(self == 1 ? one : many ?? one + "s")" }
}

/// How long something took: "3.2s", "42s", "3m", "3m 5s", "2h 5m", "53d 12h".
public enum DurationWords {
    public static func short(_ seconds: Double) -> String {
        let s = Int(seconds)
        if s < 60 { return seconds < 10 && seconds != seconds.rounded() ? String(format: "%.1fs", seconds) : "\(s)s" }
        if s < 3600 { return pair(s / 60, "m", s % 60, "s") }
        if s < 86400 { return pair(s / 3600, "h", s % 3600 / 60, "m") }
        return pair(s / 86400, "d", s % 86400 / 3600, "h")
    }

    private static func pair(_ big: Int, _ a: String, _ small: Int, _ b: String) -> String {
        small == 0 ? "\(big)\(a)" : "\(big)\(a) \(small)\(b)"
    }
}
