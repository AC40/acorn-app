import Foundation
import Testing

@Suite("Accessibility in the source", .readsTheSource)
struct AccessibilitySourceTests {
    static let taps: [String: (count: Int, why: String)] = [
        "Root/CommandPalette.swift": (1, "The dark ground of the command palette. Escape closes it, too."),
        "Design/Accessibility.swift": (1, "`opens` on the iPhone. The words of such a row have `readsAsButton`."),
        "Design/Disclosure.swift": (1, "The words beside a disclosure arrow. The arrow is the control."),
        "Thread/ComposerSuggestions.swift": (1, "`SuggestionRow` says itself that it is a button."),
    ]
    static let hidden: [String: (count: Int, why: String)] = [
        "Screens/FileTidyViews.swift": (1, "Carries only the shortcut of New Folder."),
        "Meetings/MeetingTranscriptView.swift": (1, "Shows under the pointer. The menu of the line has it, too."),
        "Design/TextSize.swift": (1, "Seven bars between Smaller and Larger, which do the same."),
        "Settings/SettingsWindow.swift": (1, "Carries only the shortcut of the search."),
        "Thread/Composer.swift": (1, "Carries only the shortcut of Send, whose button is a menu while the bot works."),
    ]

    private func files() throws -> [(name: String, lines: [String])] {
        try SourceFiles.swift().map { ($0.name, $0.text.components(separatedBy: "\n")) }
    }

    private func compare(_ found: [String: [Int]], _ known: [String: (count: Int, why: String)], _ advice: String) {
        for (file, lines) in found where lines.count > known[file]?.count ?? 0 {
            Issue.record("\(file), line \(lines.map(String.init).joined(separator: ", ")): \(advice)")
        }
        for (file, k) in known where (found[file]?.count ?? 0) < k.count {
            Issue.record("\(file) has only \(found[file]?.count ?? 0) left. Shorten the list in AccessibilitySourceTests.")
        }
    }

    @Test func whatTakesATapIsAButton() throws {
        let files = try files()
        var found: [String: [Int]] = [:]
        for f in files {
            for (n, line) in f.lines.enumerated() where line.contains(".onTapGesture") && !line.contains("func ") {
                let after = f.lines[n..<min(n + 12, f.lines.count)].prefix { $0 != "}" }.joined(separator: " ")
                if after.firstMatch(of: /accessibilityAddTraits|readsAsButton|accessibilityAction|accessibilityHidden\(true\)|focused = true|focus\.wrappedValue = true|focusField/) == nil {
                    found[f.name, default: []].append(n + 1)
                }
            }
        }
        compare(found, Self.taps, "a tap that VoiceOver does not know. Use a Button, `.opens` with `.readsAsButton`, or `.accessibilityAddTraits(.isButton)`")
    }

    @Test func theShortcutOfSendDoesNotTakeTheNameOfTheButton() throws {
        let text = try #require(try SourceFiles.swift().first { $0.name == "Thread/Composer.swift" }).text
        let name = try #require(text.range(of: ".accessibilityIdentifier(identifier(action))"))
        let shortcut = try #require(text.range(of: "{ shortcutOnly(action) }"))
        #expect(name.upperBound < shortcut.lowerBound, "A name around the hidden button makes it a second Send")
    }

    @Test func noButtonIsHidden() throws {
        let files = try files()
        var found: [String: [Int]] = [:]
        for f in files {
            for (n, line) in f.lines.enumerated() where line.contains("accessibilityHidden(true)") {
                if line.contains("Image(systemName") && !line.contains("Button") { continue }
                let before = f.lines[max(0, n - 3)...n].joined(separator: " ")
                if before.firstMatch(of: /\.help\("(Open|Correct|\\\()|buttonStyle|\.disabled\(|keyboardShortcut|Button/) != nil { found[f.name, default: []].append(n + 1) }
            }
        }
        compare(found, Self.hidden, "a button that VoiceOver cannot find. Give it a label, or say in AccessibilitySourceTests what does the same")
    }
}
