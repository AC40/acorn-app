import Foundation

/// LaTeX inside running text: `\( … \)`, `$ … $` and `$$ … $$`. Prices are not math.
public enum MathText {
    /// Stands for one formula in the text given to the Markdown parser.
    public static let mark: Character = "\u{F0F0}"

    public struct Formula: Hashable, Sendable {
        public var tex: String
        /// As it was written, with its signs.
        public var source: String
        public init(tex: String, source: String) { self.tex = tex; self.source = source }
    }

    /// A quick no, for text without any.
    public static func mayContain(_ s: String) -> Bool { s.utf8.contains(UInt8(ascii: "$")) || s.contains("\\(") || s.contains("\\[") }

    /// The text with `mark` for each formula, and the formulas in order.
    public static func split(_ s: String) -> (text: String, formulas: [Formula]) {
        guard mayContain(s) else { return (s, []) }
        let c = Array(s)
        var out = "", found: [Formula] = [], i = 0
        func take(_ from: Int, _ to: Int, _ end: Int) {
            found.append(Formula(tex: String(c[from..<to]).trimmingCharacters(in: .whitespacesAndNewlines), source: String(c[i..<end])))
            out.append(mark)
            i = end
        }
        /// Where the two characters stand next, before `limit`.
        func find(_ a: Character, _ b: Character, from: Int) -> Int? {
            var j = from
            while j + 1 < c.count {
                if c[j] == a, c[j + 1] == b { return j }
                j += c[j] == "\\" ? 2 : 1
            }
            return nil
        }
        scan: while i < c.count {
            switch c[i] {
            case "`":
                // Code keeps its signs.
                var n = 0
                while i + n < c.count, c[i + n] == "`" { n += 1 }
                var j = i + n
                while j < c.count {
                    guard c[j] == "`" else { j += 1; continue }
                    var m = 0
                    while j + m < c.count, c[j + m] == "`" { m += 1 }
                    if m == n { out += String(c[i..<(j + m)]); i = j + m; continue scan }
                    j += m
                }
                out += String(c[i..<(i + n)])
                i += n
            case "\\":
                if i + 1 < c.count, c[i + 1] == "(" || c[i + 1] == "[", let j = find("\\", c[i + 1] == "(" ? ")" : "]", from: i + 2), j > i + 2 {
                    take(i + 2, j, j + 2)
                } else {
                    out.append(c[i])
                    if i + 1 < c.count { out.append(c[i + 1]) }
                    i += 2
                }
            case "$":
                if i + 1 < c.count, c[i + 1] == "$" {
                    if let j = find("$", "$", from: i + 2), j > i + 2 { take(i + 2, j, j + 2) } else { out += "$$"; i += 2 }
                } else if let j = dollarEnd(c, i) {
                    take(i + 1, j, j + 1)
                } else {
                    out.append("$")
                    i += 1
                }
            default:
                out.append(c[i])
                i += 1
            }
        }
        return (out, found)
    }

    /// The closing `$` for the one at `i`, by the rules of GitHub and Pandoc:
    /// no space inside the signs, no digit after the second one.
    private static func dollarEnd(_ c: [Character], _ i: Int) -> Int? {
        guard i + 2 < c.count, !c[i + 1].isWhitespace, i == 0 || !(c[i - 1].isLetter || c[i - 1].isNumber) else { return nil }
        var j = i + 1
        while j < c.count, c[j] != "$" {
            if c[j] == "\n" || c[j] == "`" { return nil }
            j += c[j] == "\\" ? 2 : 1
        }
        guard j < c.count, !c[j - 1].isWhitespace, j + 1 >= c.count || !(c[j + 1].isNumber || c[j + 1].isLetter) else { return nil }
        let inside = c[(i + 1)..<j]
        // "$HOME/$USER" and "$5 (or $" are not math; "$x$" and "$a_1 = 2$" are.
        guard inside.count == 1 || inside.contains(where: { "\\^_=+-*/<>{}|()'".contains($0) }) || inside.allSatisfy({ $0.isLetter }) && inside.count < 4 else { return nil }
        if inside.first?.isNumber == true, inside.contains(" "), !inside.contains(where: { "\\^_=".contains($0) }) { return nil }
        return j
    }

    /// The text with its formulas as plain characters, for one line in a list.
    public static func readable(_ s: String) -> String {
        guard mayContain(s) else { return s }
        let (text, formulas) = split(s)
        var out = "", n = 0
        for c in text {
            if c == mark, n < formulas.count { out += plain(formulas[n].tex); n += 1 } else { out.append(c) }
        }
        return out
    }

    /// One formula as plain characters, until its picture is there.
    public static func readable(_ f: Formula) -> String { plain(f.tex) }

    private static let signs: [String: String] = [
        "times": "×", "cdot": "·", "pm": "±", "div": "÷", "le": "≤", "leq": "≤", "ge": "≥", "geq": "≥", "ne": "≠", "neq": "≠", "approx": "≈",
        "infty": "∞", "sum": "∑", "prod": "∏", "int": "∫", "partial": "∂", "to": "→", "rightarrow": "→", "Rightarrow": "⇒", "in": "∈", "sqrt": "√",
        "alpha": "α", "beta": "β", "gamma": "γ", "delta": "δ", "Delta": "Δ", "epsilon": "ε", "theta": "θ", "lambda": "λ", "mu": "μ", "pi": "π",
        "rho": "ρ", "sigma": "σ", "Sigma": "Σ", "tau": "τ", "phi": "φ", "omega": "ω", "Omega": "Ω", "ldots": "…", "dots": "…", "cdots": "…",
    ]
    private static let raised: [Character: String] = ["0": "⁰", "1": "¹", "2": "²", "3": "³", "4": "⁴", "5": "⁵", "6": "⁶", "7": "⁷", "8": "⁸", "9": "⁹", "n": "ⁿ"]

    private static func plain(_ tex: String) -> String {
        func side(_ s: Substring) -> String { s.contains(where: { "+- ".contains($0) }) ? "(\(s))" : String(s) }
        var s = tex.replacing(/\\[dt]?frac\{([^{}]*)\}\{([^{}]*)\}/) { "\(side($0.1))/\(side($0.2))" }
        s = s.replacing(/\\([A-Za-z]+) ?/) { signs[String($0.1)] ?? (["left", "right", "text", "mathrm", "mathbf", "begin", "end", "quad"].contains($0.1) ? "" : String($0.1) + " ") }
        s = s.replacing(/\^(?:\{([0-9n]+)\}|([0-9n]))/) { m in (m.1 ?? m.2 ?? "").compactMap { raised[$0] }.joined() }
        s = s.replacing(/\\[,;:! ]/, with: " ").replacing("\\\\", with: " ")
        return s.filter { !"{}&\\".contains($0) }.replacing(/\s+/, with: " ").trimmingCharacters(in: .whitespaces)
    }

    /// A block of math that starts at a line; `next` is the line after it.
    public static func block(_ lines: ArraySlice<String>, from i: Int) -> (tex: String, next: Int)? {
        let first = lines[i].trimmingCharacters(in: .whitespaces)
        let (open, close) = first.hasPrefix("$$") ? ("$$", "$$") : ("\\[", "\\]")
        guard first.hasPrefix(open) else { return nil }
        var body: [String] = []
        var j = i
        var line = String(first.dropFirst(2))
        while true {
            if let r = line.range(of: close) {
                // Words after it: the formula stands in a sentence.
                guard line[r.upperBound...].allSatisfy({ $0.isWhitespace || ".,;".contains($0) }) else { return nil }
                body.append(String(line[..<r.lowerBound]))
                let tex = body.joined(separator: "\n").trimmingCharacters(in: .whitespacesAndNewlines)
                return tex.isEmpty ? nil : (tex, j + 1)
            }
            body.append(line)
            j += 1
            guard j < lines.endIndex, body.count < 200 else { return nil }
            line = lines[j]
            if line.trimmingCharacters(in: .whitespaces).isEmpty { return nil }
        }
    }
}
