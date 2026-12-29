import SwiftUI

struct WrappingName: View {
    var name: String
    var reservesTwoLines = false
    @Environment(\.multilineTextAlignment) private var side

    init(_ name: String, reservesTwoLines: Bool = false) {
        self.name = name
        self.reservesTwoLines = reservesTwoLines
    }

    static let smallest: CGFloat = 0.8

    struct Try: Identifiable, Equatable {
        var id: Int
        var lines: [String]
        var shrinks = true
    }

    static func oneLine(_ name: String) -> String { name.split(whereSeparator: \.isWhitespace).joined(separator: " ") }

    static func lines(of name: String) -> [String] {
        let whole = oneLine(name)
        return mostEven(betweenWords(whole)) ?? [whole]
    }

    static func hyphenated(_ name: String, locale: Locale = .current) -> [String]? {
        let whole = oneLine(name), between = betweenWords(whole)
        guard let lines = mostEven(between + atSyllables(whole, locale: locale)), !between.contains(lines) else { return nil }
        return lines
    }

    static func tries(for name: String, locale: Locale = .current) -> [Try] {
        let whole = oneLine(name), lines = lines(of: name), cut = hyphenated(name, locale: locale)
        let last = lines.count > 1 ? lines : cut ?? lines
        let all = [[whole], lines] + (cut.map { [$0] } ?? []) + [last]
        return all.enumerated().map { Try(id: $0.offset, lines: $0.element, shrinks: $0.offset > 0) }
    }

    private static func mostEven(_ cuts: [[String]]) -> [String]? {
        cuts.min { a, b in
            let first = longest(a), second = longest(b)
            return first == second ? a[0].count > b[0].count : first < second
        }
    }

    private static func longest(_ lines: [String]) -> Int { lines.map(\.count).max() ?? 0 }

    private static func betweenWords(_ whole: String) -> [[String]] {
        let letters = Array(whole)
        return letters.indices.dropFirst().compactMap { i -> [String]? in
            if letters[i] == " " { return [String(letters[..<i]), String(letters[(i + 1)...])] }
            let afterHyphen = letters[i - 1] == "-" && i > 1 && letters[i - 2] != " "
            return afterHyphen ? [String(letters[..<i]), String(letters[i...])] : nil
        }
    }

    private static func atSyllables(_ whole: String, locale: Locale) -> [[String]] {
        let known = CFStringIsHyphenationAvailableForLocale(locale as CFLocale) ? locale : Locale(identifier: "en_US")
        let text = whole as NSString
        var cuts: [[String]] = []
        text.enumerateSubstrings(in: NSRange(location: 0, length: text.length), options: [.byWords, .substringNotRequired]) { _, word, _, _ in
            var at = word.upperBound
            while true {
                at = CFStringGetHyphenationLocationBeforeIndex(text, at, CFRange(location: word.location, length: word.length), 0, known as CFLocale, nil)
                guard at != kCFNotFound, at > word.location else { break }
                cuts.append([text.substring(to: at) + "-", text.substring(from: at)])
            }
        }
        return cuts
    }

    var body: some View {
        ZStack(alignment: Alignment(horizontal: edge, vertical: .top)) {
            if reservesTwoLines { Text(verbatim: " ").lineLimit(2, reservesSpace: true).hidden() }
            ViewThatFits(in: .horizontal) {
                ForEach(Self.tries(for: name)) { one in
                    EvenLines(edge: edge, smallest: one.shrinks ? Self.smallest : 1) {
                        ForEach(Array(one.lines.enumerated()), id: \.offset) { Text(verbatim: $0.element).lineLimit(1).minimumScaleFactor(one.shrinks ? Self.smallest : 1) }
                    }
                }
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text(verbatim: name))
        .accessibilityAddTraits(.isStaticText)
    }

    private var edge: HorizontalAlignment {
        switch side {
        case .leading: .leading
        case .center: .center
        case .trailing: .trailing
        }
    }
}

private struct EvenLines: Layout {
    var edge: HorizontalAlignment
    var smallest: CGFloat
    private static let spare: CGFloat = 0.02
    private static let slack: CGFloat = 1

    private var least: CGFloat { smallest < 1 ? smallest + Self.spare : 1 }

    private func whole(_ lines: Subviews) -> [CGSize] { lines.map { $0.sizeThatFits(.unspecified) } }

    private func fitted(_ lines: Subviews, in width: CGFloat) -> [CGSize] {
        let whole = whole(lines), widest = whole.map(\.width).max() ?? 0
        let part = widest > 0 ? min(1, max(least, width / widest)) : 1
        return zip(lines, whole).map { line, size in line.sizeThatFits(ProposedViewSize(width: min(width, size.width * part + Self.slack), height: nil)) }
    }

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        guard let width = proposal.width else {
            let whole = whole(subviews)
            return CGSize(width: (whole.map(\.width).max() ?? 0) * least, height: whole.reduce(0) { $0 + $1.height })
        }
        let lines = fitted(subviews, in: width)
        return CGSize(width: min(width, lines.map(\.width).max() ?? 0), height: lines.reduce(0) { $0 + $1.height })
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let free: CGFloat = edge == .leading ? 0 : edge == .trailing ? 1 : 0.5
        var top = bounds.minY
        for (line, size) in zip(subviews, fitted(subviews, in: bounds.width)) {
            line.place(at: CGPoint(x: bounds.minX + (bounds.width - size.width) * free, y: top), proposal: ProposedViewSize(size))
            top += size.height
        }
    }
}
