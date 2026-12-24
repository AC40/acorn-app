import Foundation

/// A long text pasted into the message field becomes a file, so that the
/// field stays readable.
public enum LongPaste {
    public static let characters = 4000
    public static let lines = 80

    public static func isLong(_ text: String) -> Bool {
        if text.utf16.count >= characters { return true }
        var n = 1
        for b in text.utf8 where b == 10 {
            n += 1
            if n >= lines { return true }
        }
        return false
    }

    /// The part a field gained in one change, when it is a long paste. For
    /// fields that say only what they hold (iPhone).
    public static func inserted(_ old: String, _ new: String) -> ComposerEdit? {
        guard new.utf16.count > old.utf16.count + lines else { return nil }
        let edit = ComposerEdit.between(old, new, selection: NSRange())
        return isLong(edit.text) ? edit : nil
    }

    /// "Pasted Text.txt", then "Pasted Text 2.txt" and so on.
    public static func name(taken: [String]) -> String {
        var n = 1
        while true {
            let name = n == 1 ? "Pasted Text.txt" : "Pasted Text \(n).txt"
            if !taken.contains(name) { return name }
            n += 1
        }
    }
}
