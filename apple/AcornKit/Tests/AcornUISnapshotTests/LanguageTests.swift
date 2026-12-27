import AcornFixtures
import Foundation
import SwiftUI
import Testing
@testable import AcornKit
@testable import AcornUI

extension String {
    /// Swift code with the texts as they were before their translation:
    /// `Button(String(localized: "Open"))` as `Button("Open")`, for the tests that read the source.
    var withPlainTexts: String {
        replacing(/(?:String\(localized: |LocalizedStringResource\()"((?:[^"\\]|\\.)*)"(?:, defaultValue: "((?:[^"\\]|\\.)*)")?\)/) { m in
            // What an interpolation holds can have brackets and quotes of its own: such a text stays as it is.
            m.1.contains("\\(") ? String(m.0) : "\"\(m.2 ?? m.1)\""
        }
    }
}

@Suite("Other languages", .serialized)
@MainActor
struct LanguageTests {
    struct Catalog: Decodable {
        struct Entry: Decodable { var localizations: [String: JSONValue]? }
        var strings: [String: Entry]
    }

    /// apple/Tools/texts.py checks more than this; here it stops a build on the Mac.
    @Test(.readsTheSource, arguments: ["Localizable", "InfoPlist", "AppShortcuts"]) func germanIsComplete(_ name: String) throws {
        let file = SourceFiles.apple.appendingPathComponent("Apps/Texts/\(name).xcstrings")
        let missing = try JSONDecoder().decode(Catalog.self, from: Data(contentsOf: file)).strings.filter { $0.value.localizations?["de"] == nil }.keys
        #expect(missing.isEmpty, "No German: \(missing.sorted().prefix(20).joined(separator: "; "))")
    }

    /// `String(localized: name)` reads the whole file of texts each time: a menu took 0.3 s.
    @Test(.readsTheSource) func aNameIsLookedUpTheFastWay() throws {
        for file in try SourceFiles.swift(in: "AcornKit/Sources") where !file.name.hasSuffix("/AppLanguage.swift") {
            let slow = file.text.matches(of: /String\(localized: *[a-z$][^)]*\)/).map { String($0.0) }
            #expect(slow.isEmpty, "\(file.name): \(slow.joined(separator: ", ")). Write name.text (LocalizedStringResource.text)")
        }
    }

    @Test func theFastWayGivesTheSameWords() {
        #expect(AppAction.newBot.name.text == String(localized: AppAction.newBot.name))
        #expect(LocalizedStringResource("Memory (RAM)", defaultValue: "Memory").text == "Memory")
        #expect(("\(3) files" as LocalizedStringResource).text == "3 files")
    }

    @Test func germanWordsMakeARoutine() {
        func guess(_ text: String) -> ScheduleDraft? { ScheduleDraft.guess(from: ScheduleWords.inEnglish(text, language: "de")) }
        #expect(guess("jeden Morgen meinen Posteingang durchsehen") == .dailyAt(hour: 8, minute: 0))
        #expect(guess("alle 2 Stunden nach dem Build sehen") == .everyHours(2))
        #expect(guess("werktags um 9:30 Uhr die Nachrichten zusammenfassen") == .weekly(days: [1, 2, 3, 4, 5], hour: 9, minute: 30))
        #expect(guess("jeden Montag um 18 Uhr die Woche planen") == .weekly(days: [1], hour: 18, minute: 0))
        #expect(guess("schreib ein Haiku") == nil)
        #expect(ScheduleWords.inEnglish("Every day", language: "fr") == "Every day")
    }

    // The tests of the package run in English. The two below run in the iOS app:
    // TEST_RUNNER_ACORN_SNAPSHOT_DIR=/tmp/acorn-snapshots xcodebuild test … -only-testing:AcornIOSSnapshotTests/LanguageTests -testLanguage de -testRegion DE
    nonisolated static var isGerman: Bool { Locale.app.language.languageCode == .german }

    @Test(.enabled(if: isGerman)) func germanAndEnglishWordsFindASetting() {
        func first(_ q: String) -> String? { SettingsCatalog.search(q).first?.title }
        for q in ["dunkelmodus", "dark mode"] { #expect(first(q) == "Hell oder dunkel", "\(q)") }
        for q in ["schrift größer", "font bigger"] { #expect(first(q) == "Textgröße", "\(q)") }
        #expect(AppAction.newBot.title == "Neuer Bot …")
        // Names that people and bots give stay as they are.
        #expect(Fixtures.bot("pip").name == "Pip")
    }

    @Suite("Pictures in German", .pictures, .enabled(if: isGerman))
    struct GermanPictures {
        @Test func germanScreens() async {
            let p = "\(Snapshot.platform)-de", app = await Stage.app(), store = app.store!
            func root(_ name: String) async {
                await Snapshot.record("\(p)-\(name)", size: Stage.main, schemes: .light, settle: 1.0) { FlatRoot().environment(app) }
            }
            func page(_ name: String, @ViewBuilder _ view: () -> some View) async {
                await Snapshot.record("\(p)-\(name)", size: Stage.sheet, schemes: .light, settle: 1.0) { view().environment(app).environment(store) }
            }
            await root("home")
            app.open(bot: "bot_pip")
            await root("chat")
            for (name, place, tab) in [("inbox", SidebarItem.inbox, AppModel.PhoneTab.inbox), ("routines", .library(.routines), .library), ("files", .library(.files), .library)] {
                app.selection = place
                app.phoneTab = tab
                await root(name)
            }
            for section in [SettingsSection.general, .features, .server, .devices, .storage, .rules, .voice, .backup] {
                await page("settings-\(section.rawValue)") { NavigationStack { SettingsSectionView(section) } }
            }
            await page("bot") { BotSettingsView(botId: "bot_pip", section: .profile) }
        }
    }
}
