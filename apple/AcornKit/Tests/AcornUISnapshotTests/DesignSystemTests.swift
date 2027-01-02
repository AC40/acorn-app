import Foundation
import Testing
@testable import AcornUI

@Suite("Design system", .readsTheSource)
struct DesignSystemTests {
    static let artwork: [String: (count: Int, why: String)] = [
        "Thread/BrainPicker.swift": (3, "the knob of the slider with its shadow, and the ring of a badge"),
        "Settings/AppearanceSettings.swift": (1, "the picture of a theme"),
        "Onboarding/QRScanner.swift": (1, "the frame of the camera"),
        "System/WorkActivityViews.swift": (1, "the mark of a bot at work in the Live Activity, not a menu"),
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
        (#"ToolbarItem\(placement: \.principal\).*\.frame\(width:"#, "ToolbarChoice: a width of its own stretches the glass past the segments"),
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

    static let emptyCircle = #""circle""#
    static let circlesOfAnotherMeaning: [String: (count: Int, why: String)] = [
        "Meetings/MeetingNotesView.swift": (1, "a to-do of a meeting that is done or open"),
        "Settings/AllBots.swift": (1, "three states: all bots, some or none"),
        "Thread/Approvals/ApprovalParts.swift": (1, "a radio button"),
        "Thread/Approvals/QuestionForm.swift": (1, "a radio button"),
        "Thread/ToolCallViews.swift": (1, "the state of a step that waits"),
    ]

    @Test func aSelectionIsMarkedWithTheSharedPart() throws {
        let files = try SourceFiles.swift()
        #expect(Set(Self.circlesOfAnotherMeaning.keys).isSubset(of: files.map(\.name)))
        for (name, text) in files where name != "Design/SelectionMark.swift" {
            let lines = text.components(separatedBy: "\n").enumerated().filter { $0.element.contains(Self.emptyCircle) }.map { "\($0.offset + 1)" }
            let allowed = Self.circlesOfAnotherMeaning[name]?.count ?? 0
            #expect(lines.count <= allowed, "\(name):\(lines.joined(separator: ", ")) use SelectionMark(on:), or say in `circlesOfAnotherMeaning` what the circle means")
            #expect(lines.count >= allowed, "\(name) has only \(lines.count) left. Shorten the list `circlesOfAnotherMeaning`.")
        }
    }

    static let nameAlone = #"\bText\((verbatim: )?[\w.$?!]*\b[nN]ame\)"#
    static let namesThatCannotBreak = [".lineLimit(1", ".tag(", "prompt: Text(", ".acornMono", #"\(Text("#, ".fixedSize(horizontal: false, vertical: true)"]

    @Test func aNameThatMayWrapIsAWrappingName() throws {
        for (name, text) in try SourceFiles.swift() where !name.hasPrefix("Design/") {
            for (n, line) in text.components(separatedBy: "\n").enumerated() where line.range(of: Self.nameAlone, options: .regularExpression) != nil {
                #expect(Self.namesThatCannotBreak.contains { line.contains($0) },
                        "\(name):\(n + 1) use WrappingName(…): a Text cuts a long word in the middle. A name on one line has .lineLimit(1) on this line")
            }
        }
    }

    static let appSources = ["AcornKit/Sources", "AcornModules/Sources", "Apps"]

    @Test func onlyTheDesignFolderMakesGlassAndBlur() throws {
        for folder in Self.appSources {
            for (name, text) in try SourceFiles.swift(in: folder) where !name.hasPrefix("AcornUI/") {
                for pattern in [#"\.glassEffect\("#, #"\.(ultraThin|thin|regular|thick|ultraThick)Material\b"#] {
                    #expect(text.range(of: pattern, options: .regularExpression) == nil, "\(folder)/\(name): glass and blur come from AcornUI/Design")
                }
            }
        }
    }

    nonisolated static let fadingGlass: [(what: String, source: String)] = [
        ("in the label", "Button { go() } label: { Text(a).background { b }.acornFloating() }"),
        ("in a property", "var face: some View { Text(a).acornFloating() }\nButton(action: go) { face }"),
        ("in a view of its own", "struct Face: View { var body: some View { Text(a).acornFloating() } }\nButton { go() } label: { Face(a: 1) }"),
        ("behind two names", "struct Face: View { var body: some View { Text(a).glassEffect(.regular) } }\nfunc label(_ a: Int) -> some View { Face(a: a) }\nMenu { b } label: { label(1) }"),
    ]

    @Test(arguments: fadingGlass.map(\.what)) func glassThatFadesIsFound(_ what: String) throws {
        let source = try #require(Self.fadingGlass.first { $0.what == what }).source
        #expect(GlassInLabels(files: [("A.swift", source)]).found.count == 1)
    }

    @Test func glassOfTheButtonStyleIsFine() {
        let source = "struct Face: View { var body: some View { Text(a) } }\nButton { go() } label: { Face() }.buttonStyle(.acornFloating(in: Circle()))"
        #expect(GlassInLabels(files: [("A.swift", source)]).found.isEmpty)
    }

    @Test func aWordInATextIsNotAName() {
        let source = "var arrow: some View { Text(a).acornFloating() }\nButton { go() } label: { Image(systemName: \"arrow.down\") }"
        #expect(GlassInLabels(files: [("A.swift", source)]).found.isEmpty)
    }

    @Test func aButtonThatFloatsHasItsGlassOutsideTheLabelThatFades() throws {
        let files = try Self.appSources.flatMap { folder in try SourceFiles.swift(in: folder).map { (name: "\(folder)/\($0.name)", text: $0.text) } }
        for place in GlassInLabels(files: files).found {
            Issue.record("\(place) use .buttonStyle(.acornFloating(in: …)): the glass in a label loses its blur under the finger")
        }
    }

    @Test func theTitlePillHasTheGlassOfTheBarButtons() throws {
        let text = try #require(try SourceFiles.swift().first { $0.name == "Design/PhoneNative.swift" }).text
        let floating = text.components(separatedBy: "\n").filter { $0.contains(".acornFloating(") }
        #expect(!floating.isEmpty)
        for line in floating {
            #expect(line.contains("besideBarButtons: true"), "iOS lightens a colour that lies on glass in a bar: \(line)")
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

    @Test func aTableFadesOnlyWhereMoreFollows() throws {
        #expect(SideFade.hasMore(offset: 0, shown: 300, whole: 800))
        #expect(!SideFade.hasMore(offset: 500, shown: 300, whole: 800))
        #expect(!SideFade.hasMore(offset: 0, shown: 300, whole: 300))
        #expect(!SideFade.hasMore(offset: 0, shown: 300, whole: 120))
        for (name, text) in try SourceFiles.swift() where ["Markdown/TableActions.swift", "Settings/AccessTable.swift"].contains(name) {
            #expect(text.contains(".fadesWhereMoreFollows()"), "\(name): a wide table shows that more follows")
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
