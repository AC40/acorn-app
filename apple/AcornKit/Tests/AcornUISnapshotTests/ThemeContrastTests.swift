import SwiftUI
import Testing
@testable import AcornUI

/// The contrast of the palette by calculation, WCAG 2.2 level AA: 4.5 to 1
/// for text, 3 to 1 for signs and edges that say something. What does not
/// reach it is on the list `known`, with the least it must keep. The list may
/// only get shorter: an entry that is no longer needed fails, too.
///
/// With Increase Contrast all of it reaches 5.5 and more (`ContrastTests`).
@MainActor
@Suite("Contrast of the themes")
struct ThemeContrastTests {
    struct Known {
        /// The start of the pair's name.
        var pair: String
        var least: Double
        var why: String
    }

    static let known: [Known] = [
        Known(pair: "text inkTertiary", least: 3.0,
              why: "The quietest of three steps (times, section names, hints). At 4.5 it would be the second step, and rows would lose their order. Increase Contrast sets it to 7."),
        Known(pair: "text amber", least: 3.3, why: "Yellow at 4.5 on white is brown. Amber stands beside a sign or words that say the same."),
        Known(pair: "badge amber", least: 3.5, why: "The count of what waits: bold, and VoiceOver reads it. See amber."),
        Known(pair: "tag ", least: 3.1, why: "Colored words on their own soft tint. To pass, every tint would have to be a tenth darker."),
    ]

    struct Pair {
        var name: String
        var ratio: Double
        var least: Double
    }

    private static let tints: [(String, Color)] = [("accent", AcornColor.accent), ("moss", AcornColor.moss), ("amber", AcornColor.amber),
                                                    ("rust", AcornColor.rust), ("sky", AcornColor.sky), ("plum", AcornColor.plum)]

    /// Every pair of a look. Glass is laid over what `GlassStandIn` shows.
    private static func pairs(_ theme: AcornTheme, dark: Bool) -> [Pair] {
        func lay(_ c: Color, _ ground: ColorReading, _ strength: Double = 1) -> ColorReading {
            var top = ColorReading(c, dark: dark)
            top.alpha *= strength
            return top.over(ground)
        }
        let base = ColorReading(dark ? .rgb(0x1B1D22) : .rgb(0xE9ECF1))
        let page = lay(AcornColor.canvas, base), card = lay(AcornColor.surface, page)
        let main = [("page", page), ("card", card), ("raised", lay(AcornColor.raised, page))], pane = ("pane", lay(AcornColor.pane, base))
        let wells = [("control", lay(AcornColor.control, page)), ("control on a card", lay(AcornColor.control, card)),
                     ("sunken", lay(AcornColor.sunken, page)), ("bubble", lay(AcornColor.userBubble, page))]
        // The accent of Glass is the one its reader chose for the whole system.
        let tints = Self.tints.filter { theme != .glass || $0.0 != "accent" }

        var out: [Pair] = []
        func add(_ name: String, _ front: Color, _ ground: ColorReading, _ least: Double) {
            out.append(Pair(name: name, ratio: lay(front, ground).contrast(to: ground), least: least))
        }
        for (place, ground) in main + [pane] + wells {
            add("text ink on \(place)", AcornColor.ink, ground, 4.5)
            add("text inkSecondary on \(place)", AcornColor.inkSecondary, ground, 4.5)
        }
        for (place, ground) in main + [pane] {
            add("text inkTertiary on \(place)", AcornColor.inkTertiary, ground, 4.5)
            add("sign inkTertiary on \(place)", AcornColor.inkTertiary, ground, 3)
            for (name, tint) in tints { add("sign \(name) on \(place)", tint, ground, 3) }
        }
        for (name, tint) in tints {
            for (place, ground) in main { add("text \(name) on \(place)", tint, ground, 4.5) }
            add("badge \(name)", name == "accent" ? AcornColor.onAccent : AcornColor.onTint, lay(tint, page), 4.5)
            // As in `Tag` and `RiskBadge`, and in `SymbolTile`.
            add("tag \(name) on a card", tint, lay(tint, card, 0.12), 4.5)
            add("sign \(name) on its tile", tint, lay(tint, card, 0.13), 3)
        }
        add("text onInk", AcornColor.onInk, lay(AcornColor.ink, page), 4.5)
        return out
    }

    @Test func textAndSignsCanBeRead() {
        let before = AcornTheme.current
        AcornContrast.forced = false
        defer { AcornContrast.forced = nil; AcornTheme.current = before }
        var used: Set<String> = []
        for theme in AcornTheme.allCases {
            AcornTheme.current = theme
            for dark in [false, true] {
                // Two digits, as the ratios are written everywhere.
                for p in Self.pairs(theme, dark: dark) where (p.ratio * 100).rounded() / 100 < p.least {
                    let ratio = String(format: "%.2f", p.ratio), look = "\(theme.rawValue) \(dark ? "dark" : "light")"
                    guard let k = Self.known.first(where: { p.name.hasPrefix($0.pair) }) else {
                        Issue.record("\(look): \(p.name) is \(ratio), it needs \(p.least)")
                        continue
                    }
                    used.insert(k.pair)
                    #expect((p.ratio * 100).rounded() / 100 >= k.least, "\(look): \(p.name) got worse: \(ratio), it had at least \(k.least)")
                }
            }
        }
        for k in Self.known where !used.contains(k.pair) { Issue.record("“\(k.pair)” is good now. Take it off the list `known`.") }
    }
}
