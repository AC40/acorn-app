import Foundation
import Testing

/// Keeps screens on the shared components: a screen that draws its own box,
/// border, shadow or blur fails here, with the component to use instead.
@Suite("Design system")
struct DesignSystemTests {
    /// Drawings that are not surfaces. Add a file only for artwork (a slider's
    /// knob, a camera frame, a colour ring), never for a box, bar or menu.
    static let artwork: [String: Int] = [
        "Thread/BrainPicker.swift": 3,       // slider knob and its shadow, badge ring
        "Screens/SettingsView.swift": 1,     // the picture of a theme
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
    ]

    @Test func screensUseTheSharedSurfaces() throws {
        let root = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
            .appendingPathComponent("Sources/AcornUI")
        // On a device the sources are not there.
        guard FileManager.default.fileExists(atPath: root.path) else { return }
        let files = FileManager.default.enumerator(at: root, includingPropertiesForKeys: nil)?.compactMap { $0 as? URL } ?? []
        var seen = 0
        for file in files where file.pathExtension == "swift" {
            let name = String(file.path.dropFirst(root.path.count + 1))
            guard !name.hasPrefix("Design/") else { continue }
            seen += 1
            var found: [String] = []
            for (n, line) in try String(contentsOf: file, encoding: .utf8).components(separatedBy: "\n").enumerated() {
                for rule in Self.banned where line.range(of: rule.pattern, options: .regularExpression) != nil {
                    found.append("\(name):\(n + 1) use \(rule.use)")
                }
            }
            #expect(found.count <= Self.artwork[name] ?? 0, "Hand-built surface. \(found.joined(separator: "; "))")
        }
        #expect(seen > 40)
    }

    /// Without it, the iPhone leaves out the question and shows only the small print.
    @Test func confirmationsShowTheirQuestion() throws {
        let root = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
            .appendingPathComponent("Sources/AcornUI")
        guard FileManager.default.fileExists(atPath: root.path) else { return }
        let files = FileManager.default.enumerator(at: root, includingPropertiesForKeys: nil)?.compactMap { $0 as? URL } ?? []
        for file in files where file.pathExtension == "swift" {
            let lines = try String(contentsOf: file, encoding: .utf8).components(separatedBy: "\n")
            for (n, line) in lines.enumerated() where line.contains(".confirmationDialog(") {
                let next = lines.indices.contains(n + 1) ? lines[n + 1] : ""
                #expect((line + next).contains("titleVisibility: .visible"), "\(file.lastPathComponent):\(n + 1) needs titleVisibility: .visible")
            }
        }
    }

    /// Texts are in American English, without dashes between words, and with
    /// the percent sign at the number.
    @Test func textsAreSpelledAlike() throws {
        let root = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
            .appendingPathComponent("Sources/AcornUI")
        guard FileManager.default.fileExists(atPath: root.path) else { return }
        let files = FileManager.default.enumerator(at: root, includingPropertiesForKeys: nil)?.compactMap { $0 as? URL } ?? []
        let rules = [#""[^"]*\b([Cc]olours?|[Gg]reys?|Cancelled|[a-z] cancelled|[Ll]icence)\b[^"]*""#, #""[^"]* — [^"]*""#, #"\) %("|[.,;)]| [a-z]+[^(]*")"#]
        for file in files where file.pathExtension == "swift" && file.lastPathComponent != "SettingsCatalog.swift" {
            for (n, line) in try String(contentsOf: file, encoding: .utf8).components(separatedBy: "\n").enumerated()
            where !line.trimmingCharacters(in: .whitespaces).hasPrefix("//") {
                for rule in rules where line.range(of: rule, options: .regularExpression) != nil {
                    Issue.record("\(file.lastPathComponent):\(n + 1) \(line.trimmingCharacters(in: .whitespaces))")
                }
            }
        }
    }
}
