import Foundation
import Testing

@Suite("Design system", .readsTheSource)
struct DesignSystemTests {
    static let artwork: [String: (count: Int, why: String)] = [
        "Thread/BrainPicker.swift": (3, "the knob of the slider with its shadow, and the ring of a badge"),
        "Settings/AppearanceSettings.swift": (1, "the picture of a theme"),
        "Onboarding/QRScanner.swift": (1, "the frame of the camera"),
    ]

    static let banned: [(pattern: String, use: String)] = [
        (#"\.strokeBorder\("#, ".acornSurface, .acornPill, .acornClipped or .acornOutline"),
        (#"\.shadow\("#, ".acornFloating (it has its shadow)"),
        (#"\.glassEffect\("#, ".acornFloating"),
        (#"\.(ultraThin|thin|regular|thick|ultraThick|bar)Material\b"#, ".acornFloating"),
        (#"\.background\(AcornColor\.raised"#, ".acornFloating"),
        (#"\.textFieldStyle\(\.roundedBorder\)"#, "SearchField, or .plain in .acornSurface"),
        (#"[rR]adius: ([4-9]|1[0-24-9]|2\d)\b(?!\.)"#, "Radius.xs, s, m, l, panel or xl"),
        (#"\.opacity\(0\.1\d?\), in: RoundedRectangle\(cornerRadius: (?!Radius\.xs)"#, "SymbolTile"),
        (#"chevron\.up\.chevron\.down"#, "PopUpChevron"),
        (#""chevron\.right"\)\.font\(\.system\(size: 1\d"#, "RowChevron"),
        (#""ellipsis\.circle"#, "ellipsis"),
        (#"\.presentationDetents\(\[\.(medium|fraction)"#, ".acornPartSheet (glass at half height)"),
        (#"\.confirmationDialog\(.*isPresented: Binding\(get: \{ \w+ != nil"#, "$item.holds(row), on the row: the iPhone points at it"),
        (#"\.toolbarBackgroundVisibility\("#, ".noToolbarBand on the window's page column, for all its pages at once"),
        (#"\.tabBarMinimizeBehavior\("#, "nothing: the tab bar carries the number of the Inbox"),
    ]

    @Test func screensUseTheSharedSurfaces() throws {
        let files = try SourceFiles.swift()
        #expect(Set(Self.artwork.keys).isSubset(of: files.map(\.name)))
        for (name, text) in files where !name.hasPrefix("Design/") {
            var found: [String] = []
            for (n, line) in text.components(separatedBy: "\n").enumerated() {
                for rule in Self.banned where line.range(of: rule.pattern, options: .regularExpression) != nil {
                    found.append("\(name):\(n + 1) use \(rule.use)")
                }
            }
            let allowed = Self.artwork[name]?.count ?? 0
            #expect(found.count <= allowed, "Hand-built surface. \(found.joined(separator: "; "))")
            #expect(found.count >= allowed, "\(name) has only \(found.count) left. Shorten the list `artwork`.")
        }
    }

    @Test func theChipOfABrainIsAlwaysAButton() throws {
        for (name, text) in try SourceFiles.swift() where name != "Thread/BrainPicker.swift" {
            for (n, line) in text.components(separatedBy: "\n").enumerated() where line.contains("BrainChipLabel(") {
                #expect(line.contains("ComposerBrainButton("), "\(name):\(n + 1) use BrainChoiceButton: the chip alone looks like a choice and does nothing")
            }
        }
    }

    @Test func confirmationsShowTheirQuestion() throws {
        for (name, text) in try SourceFiles.swift() {
            let lines = text.components(separatedBy: "\n")
            for (n, line) in lines.enumerated() where line.contains(".confirmationDialog(") {
                let next = lines.indices.contains(n + 1) ? lines[n + 1] : ""
                #expect((line + next).contains("titleVisibility: .visible"), "\(name):\(n + 1) needs titleVisibility: .visible")
            }
        }
    }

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
