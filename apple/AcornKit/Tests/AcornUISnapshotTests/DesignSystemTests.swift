import Foundation
import Testing

/// Keeps screens on the shared components: a screen that draws its own box,
/// border, shadow or blur fails here, with the component to use instead.
@Suite("Design system", .readsTheSource)
struct DesignSystemTests {
    /// Drawings that are not surfaces. Add a file only for artwork (a slider's
    /// knob, a camera frame, a colour ring), never for a box, bar or menu.
    static let artwork: [String: Int] = [
        "Thread/BrainPicker.swift": 3,       // slider knob and its shadow, badge ring
        "Settings/AppearanceSettings.swift": 1, // the picture of a theme
        "Onboarding/QRScanner.swift": 1,     // camera frame
    ]

    static let banned: [(pattern: String, use: String)] = [
        (#"\.strokeBorder\("#, ".acornSurface, .acornPill, .acornClipped or .acornOutline"),
        (#"\.shadow\("#, ".acornFloating (it has its shadow)"),
        (#"\.glassEffect\("#, ".acornFloating"),
        (#"\.(ultraThin|thin|regular|thick|ultraThick|bar)Material\b"#, ".acornFloating"),
        (#"\.background\(AcornColor\.raised"#, ".acornFloating"),
        (#"\.textFieldStyle\(\.roundedBorder\)"#, "SearchField, or .plain in .acornSurface"),
        // Bars of 1 to 3 points are not boxes.
        (#"[rR]adius: ([4-9]|1[0-24-9]|2\d)\b(?!\.)"#, "Radius.xs, s, m, l, panel or xl"),
        (#"\.opacity\(0\.1\d?\), in: RoundedRectangle\(cornerRadius: (?!Radius\.xs)"#, "SymbolTile"),
        (#"chevron\.up\.chevron\.down"#, "PopUpChevron"),
        (#""chevron\.right"\)\.font\(\.system\(size: 1\d"#, "RowChevron"),
        (#""ellipsis\.circle"#, "ellipsis"),
        (#"\.presentationDetents\(\[\.(medium|fraction)"#, ".acornPartSheet (glass at half height)"),
        (#"\.confirmationDialog\(.*isPresented: Binding\(get: \{ \w+ != nil"#, "$item.holds(row), on the row: the iPhone points at it"),
        (#"\.tabBarMinimizeBehavior\("#, "nothing: the tab bar carries the number of the Inbox"),
    ]

    @Test func screensUseTheSharedSurfaces() throws {
        for (name, text) in try SourceFiles.swift() where !name.hasPrefix("Design/") {
            var found: [String] = []
            for (n, line) in text.components(separatedBy: "\n").enumerated() {
                for rule in Self.banned where line.range(of: rule.pattern, options: .regularExpression) != nil {
                    found.append("\(name):\(n + 1) use \(rule.use)")
                }
            }
            #expect(found.count <= Self.artwork[name] ?? 0, "Hand-built surface. \(found.joined(separator: "; "))")
        }
    }

    /// Without it, the iPhone leaves out the question and shows only the small print.
    @Test func confirmationsShowTheirQuestion() throws {
        for (name, text) in try SourceFiles.swift() {
            let lines = text.components(separatedBy: "\n")
            for (n, line) in lines.enumerated() where line.contains(".confirmationDialog(") {
                let next = lines.indices.contains(n + 1) ? lines[n + 1] : ""
                #expect((line + next).contains("titleVisibility: .visible"), "\(name):\(n + 1) needs titleVisibility: .visible")
            }
        }
    }

    /// Texts are in American English, without dashes between words, and with
    /// the percent sign at the number.
    @Test func textsAreSpelledAlike() throws {
        let rules = [#""[^"]*\b([Cc]olours?|[Gg]reys?|Cancelled|[a-z] cancelled|[Ll]icence)\b[^"]*""#, #""[^"]* — [^"]*""#, #"\) %("|[.,;)]| [a-z]+[^(]*")"#]
        for (name, text) in try SourceFiles.swift() where name != "Settings/SettingsCatalog.swift" {
            for (n, line) in text.components(separatedBy: "\n").enumerated()
            where !line.trimmingCharacters(in: .whitespaces).hasPrefix("//") {
                for rule in rules where line.range(of: rule, options: .regularExpression) != nil {
                    Issue.record("\(name):\(n + 1) \(line.trimmingCharacters(in: .whitespaces))")
                }
            }
        }
    }
}
