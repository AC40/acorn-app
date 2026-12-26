import AcornWire
import Foundation

/// A name or term the user taught Acorn.
public struct SpokenTerm: Equatable, Sendable {
    public var term: String
    /// Spelled as it sounds ("" = as written).
    public var say: String
    /// What recognition writes instead.
    public var heard: [String]

    public init(term: String, say: String = "", heard: [String] = []) {
        self.term = term
        self.say = say
        self.heard = heard
    }
}

/// Turns a written answer into words to say.
public enum SpeechText {
    /// Markdown as plain sentences: no signs, no code, no tables, no
    /// addresses. What is left out is named, so the listener knows.
    public static func plain(_ markdown: String) -> String {
        var out: [String] = []
        var fence: CodeFence?
        var inTable = false
        for raw in markdown.replacingOccurrences(of: "\r\n", with: "\n").components(separatedBy: "\n") {
            let line = raw.trimmingCharacters(in: .whitespaces)
            if let open = fence {
                if open.closes(line) { fence = nil }
                continue
            }
            fence = CodeFence(line)
            if fence != nil {
                out.append(String(localized: "There is code here, on your screen."))
                continue
            }
            if line.hasPrefix("|") || (inTable && line.contains("|")) {
                if !inTable { out.append(String(localized: "There is a table here, on your screen.")) }
                inTable = true
                continue
            }
            inTable = false
            if line.isEmpty { out.append(""); continue }
            if line.wholeMatch(of: /([-*_]\s*){3,}/) != nil { continue }
            var text = line
            text.replace(/^(>\s*)+/, with: "")
            text.replace(/^#{1,6}\s+/, with: "")
            text.replace(/^[-*+•]\s+(\[[ xX]\]\s+)?/, with: "")
            text = inline(text)
            if !text.isEmpty { out.append(sentence(text)) }
        }
        // An unfinished fence hides nothing but the code.
        return out.reduce(into: "") { all, line in
            if line.isEmpty { if !all.isEmpty, !all.hasSuffix("\n") { all += "\n" } } else { all += (all.isEmpty || all.hasSuffix("\n") ? "" : " ") + line }
        }
        .trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private static func inline(_ line: String) -> String {
        var t = line
        t.replace(/!\[([^\]]*)\]\([^)]*\)/) { $0.output.1.isEmpty ? "" : String(localized: "Picture: \($0.output.1).") }
        t.replace(/\[([^\]]+)\]\([^)]*\)/) { String($0.output.1) }
        t.replace(/<?https?:\/\/(?:www\.)?([^\/\s>)]+)[^\s>)]*>?/) { String($0.output.1) }
        t.replace(/`+([^`]*)`+/) { String($0.output.1) }
        t.replace(/(\*\*|__|~~)(.+?)\1/) { String($0.output.2) }
        t.replace(/(^|[^\w*])[*_]([^*_\s](?:[^*_]*[^*_\s])?)[*_](?![\w*])/) { $0.output.1 + $0.output.2 }
        t.replace(/<\/?[a-zA-Z][^>]*>/, with: "")
        t.replace(/\\([\\`*_{}\[\]()#+\-.!|>~])/) { String($0.output.1) }
        t = String(t.unicodeScalars.filter { s in !(s.properties.isEmojiPresentation || s.value == 0xFE0F || s.value == 0x200D || (0x1F3FB...0x1F3FF).contains(s.value)) }.map(Character.init))
        t.replace(/\s+/, with: " ")
        return t.trimmingCharacters(in: .whitespaces)
    }

    /// A line without an end gets one, so that the voice makes a pause.
    private static func sentence(_ s: String) -> String {
        guard let last = s.last else { return s }
        if ".!?:;…,".contains(last) { return s }
        if "\"”’')".contains(last), let before = s.dropLast().last, ".!?".contains(before) { return s }
        return s + "."
    }

    /// Cuts a text into pieces of whole sentences. The first is short, so
    /// that the voice starts soon.
    public static func pieces(_ text: String, first: Int = 160, most: Int = 600) -> [String] {
        var out: [String] = []
        var cur = ""
        func flush() {
            let t = cur.trimmingCharacters(in: .whitespacesAndNewlines)
            if !t.isEmpty { out.append(t) }
            cur = ""
        }
        for paragraph in text.components(separatedBy: "\n") {
            paragraph.enumerateSubstrings(in: paragraph.startIndex..., options: .bySentences) { s, _, _, _ in
                for part in split(s ?? "", most: most) {
                    let limit = out.isEmpty ? first : most
                    if !cur.isEmpty, cur.count + part.count > limit { flush() }
                    cur += (cur.isEmpty || cur.hasSuffix(" ") ? "" : " ") + part
                }
            }
        }
        flush()
        return out
    }

    /// A sentence that is longer than a piece is cut between words.
    private static func split(_ s: String, most: Int) -> [String] {
        guard s.count > most else { return [s] }
        var out: [String] = [], cur = ""
        for word in s.split(separator: " ") {
            if !cur.isEmpty, cur.count + word.count + 1 > most { out.append(cur); cur = "" }
            cur += (cur.isEmpty ? "" : " ") + word.prefix(most)
        }
        if !cur.isEmpty { out.append(cur) }
        return out
    }

    /// Spells the terms the way they sound.
    public static func pronounce(_ text: String, _ terms: [SpokenTerm]) -> String {
        replaceWords(text, Dictionary(terms.filter { !$0.say.isEmpty }.map { ($0.term, $0.say) }, uniquingKeysWith: { a, _ in a }))
    }

    /// Writes the terms the way the user does, after recognition.
    public static func correct(_ text: String, _ terms: [SpokenTerm]) -> String {
        replaceWords(text, Dictionary(terms.flatMap { t in t.heard.map { ($0, t.term) } }, uniquingKeysWith: { a, _ in a }))
    }

    /// The twin of `replaceWords` in server/internal/voice/terms.go: whole
    /// words, whatever their case, the longest first, in one pass.
    static func replaceWords(_ text: String, _ pairs: [String: String]) -> String {
        let to = Dictionary(pairs.filter { !$0.key.isEmpty }.map { ($0.key.lowercased(), $0.value) }, uniquingKeysWith: { a, _ in a })
        guard !to.isEmpty, !text.isEmpty else { return text }
        let keys = to.keys.sorted { ($0.count, $1) > ($1.count, $0) }.map(NSRegularExpression.escapedPattern)
        guard let re = try? NSRegularExpression(pattern: keys.joined(separator: "|"), options: .caseInsensitive) else { return text }
        var out = "", last = text.startIndex
        for m in re.matches(in: text, range: NSRange(text.startIndex..., in: text)) {
            guard let r = Range(m.range, in: text), isEdge(text, r.lowerBound), isEdge(text, r.upperBound) else { continue }
            out += text[last..<r.lowerBound] + (to[text[r].lowercased()] ?? String(text[r]))
            last = r.upperBound
        }
        return out + text[last...]
    }

    private static func isEdge(_ s: String, _ i: String.Index) -> Bool {
        guard i > s.startIndex, i < s.endIndex else { return true }
        func word(_ c: Character) -> Bool { c.isLetter || c.isNumber || c == "_" }
        return !(word(s[s.index(before: i)]) && word(s[i]))
    }
}
