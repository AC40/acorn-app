import AcornBlob
import Foundation
import SwiftUI
import Testing
@testable import AcornKit
@testable import AcornUI
import AcornFixtures

@Suite("Search in Settings")
@MainActor
struct SettingsCatalogTests {
    func first(_ q: String, mac: Bool = true) -> String? { SettingsCatalog.search(q, in: SettingsCatalog.entries(mac: mac)).first?.title }

    @Test func otherWordsFindTheSetting() {
        #expect(first("dark mode") == "Appearance")
        #expect(first("font bigger") == "Text size")
        let zoom = SettingsCatalog.search("zoom", in: SettingsCatalog.entries(mac: true)).map(\.title)
        #expect(zoom.contains("Text size") && zoom.contains("Zoom"))
        #expect(first("telegram") == "Telegram")
        #expect(first("slack") == "Slack")
        #expect(first("gmail") == "Mail accounts")
        #expect(first("mail") == "Mail accounts")
        #expect(first("this mac") == "Let bots use this Mac")
        #expect(SettingsCatalog.search("apple data", in: SettingsCatalog.entries(mac: true)).prefix(3).map(\.title).contains("Apple apps"))
        #expect(first("restore") != nil)
        #expect(first("ntfy") == "ntfy")
        #expect(first("global hotkey") == "Global shortcut")
        #expect(first("mcp") != nil)
        #expect(first("silence", mac: false) != nil)
    }

    @Test func aMissedKeyStillFindsIt() {
        #expect(first("telegarm") == "Telegram")
        #expect(first("bakcup") != nil)
        #expect(first("xyzzy") == nil)
        #expect(first("  ") == nil)
    }

    @Test func everyPageHasAnEntryAndEveryEntryAnId() {
        for mac in [true, false] {
            let all = SettingsCatalog.entries(mac: mac)
            #expect(Set(all.map(\.id)).count == all.count)
        }
        let pages = Set(SettingsCatalog.all.compactMap { e -> SettingsSection? in if case .settings(let t) = e.place { return t.section } else { return nil } })
        #expect(Set(SettingsSection.visible).subtracting(pages).isEmpty)
        #expect(Set(SettingsCategory.allCases.flatMap(\.sections)) == Set(SettingsSection.visible.filter { $0.parent == nil }))
        #expect(SettingsSection.visible.allSatisfy { $0.parent.map { $0.parent == nil && SettingsSection.visible.contains($0) } ?? true })
        #expect(Set(BotSettingsSection.groups.flatMap(\.sections)) == Set(BotSettingsSection.allCases))
    }

    @Test func aHitStandsBelowItsPage() throws {
        let all = SettingsCatalog.entries(mac: true)
        let groups = SettingsHits.groups(SettingsCatalog.search("backup", in: all))
        #expect(groups.first?.page.title == "Backups")
        #expect(groups.first?.hits.contains { $0.title == "Automatic backups" } == true)
        #expect(Set(groups.map(\.id)).count == groups.count)
        #expect(groups.allSatisfy { g in !g.hits.contains { $0.id == g.page.id } })
        let shortcut = try #require(SettingsHits.groups(SettingsCatalog.search("new group", in: all)).first)
        #expect(shortcut.page.title == "Shortcuts" && shortcut.hits.first?.title == "New Group")
        let marked = SettingsCatalog.marked("Automatic backups", "back")
        #expect(marked.runs.filter { $0.backgroundColor != nil }.map { String(marked[$0.range].characters) } == ["back"])
    }

    @Test func aPageIsFoundByItsNameInAText() {
        #expect(SettingsSection.named(in: "See Settings › Connections.") == .connections)
        #expect(SettingsSection.named(in: "Settings › Backup & Storage › Deleted") == .deleted)
        #expect(SettingsSection.named(in: "Settings › Backup & Storage shows why.") == .backup)
        #expect(SettingsSection.named(in: "Settings › Storage shows it.") == .storage)
        #expect(SettingsSection.named(in: "Nothing") == nil)
    }

    #if os(macOS)
    @Test func theArrowsGoThroughThePages() {
        var h = SettingsHistory()
        h.leave(.general)
        #expect(h.goBack(from: .server) == .general && h.goBack(from: .general) == nil)
        #expect(h.goForward(from: .general) == .server && h.back == [.general])
    }
    #endif

    @Test func oldDevicesAreFolded() throws {
        let now = Date.now
        func device(_ id: String, days: Double) throws -> Device {
            let json = ["id": id, "name": id, "platform": "macos", "createdAt": RFC3339.format(now), "lastSeenAt": RFC3339.format(now.addingTimeInterval(-days * 86_400))]
            return try AcornJSON.decoder.decode(Device.self, from: JSONSerialization.data(withJSONObject: json))
        }
        let list = try [device("old", days: 40), device("own", days: 0), device("new", days: 1), device("older", days: 90)]
        let order = DeviceOrder(list, own: "own", now: now)
        #expect(order.recent.map(\.id) == ["own", "new"] && order.older.map(\.id) == ["old", "older"])
    }

    @Test(.readsTheSource) func everyEntryPointsAtARowThatExists() throws {
        let text = try (SourceFiles.swift().filter { $0.name != "Settings/SettingsCatalog.swift" } + SourceFiles.swift(in: "Apps") + SourceFiles.swift(in: "AcornModules/Sources"))
            .map(\.text).joined(separator: "\n")
        for e in SettingsCatalog.entries(mac: true) + SettingsCatalog.entries(mac: false) {
            let (page, titles) = switch e.place {
            case .settings(let t): (t.section.rawValue, [t.group, t.row])
            case .bot(let s): (s.rawValue, [])
            }
            for title in titles.compactMap({ $0 }) {
                let exists = text.contains("\"\(title)\"") || page == "shortcuts" && text.contains("\"\(title)…\"")
                #expect(exists, "\(page): “\(title)” is not in the app")
            }
        }
    }

    static let whyNotASetting: [String: String] = [
        "Requires approval in macOS": "shown while something is so",
        "Restore from a file": "shown while something is so",
        "Setting up voice mode…": "shown while something is so",
        "Waiting for bots to finish": "shown while something is so",
        "Update failed": "shown while something is so",
        "Copy backups offsite": "shown while something is so",
        "Remote host key changed": "shown while something is so",
        "Automatic backups are off": "shown while something is so",
        "Who said what": "explains, on the sheet that teaches your voice",
        "Voice approvals": "explains, on the sheet that teaches your voice",
        "Limitations": "explains, on the sheet that teaches your voice",
        "Share anonymous usage data": "its entry is only in a build that has it",
        "What's New": "its entry is only in a build that has it",
        "Show as phone calls": "its entry is only on the iPhone",
        "On": "every channel begins with it",
        "Bot": "every channel begins with it",
        "Only from you": "has its entry as “Only from”",
        "Xcode": "has its entry as “Requirements”",
        "Developer Mode": "has its entry as “Requirements”",
        "Apple account": "has its entry as “Requirements”",
        "iPhone": "has its entry as “Requirements”",
        "Trust your account on the iPhone": "has its entry as “Requirements”",
    ]

    static let otherPlaces: Set<String> = ["Meetings/MeetingTranscriptView.swift", "Speech/CallSetupSheet.swift", "Speech/BotVoiceGroup.swift", "Settings/BotAccessSection.swift",
                                           "Bots/BotFileViews.swift", "Bots/MemoryImportView.swift"]

    @Test(.readsTheSource) func everyRowOfASettingsPageIsFound() throws {
        let known = Set((SettingsCatalog.entries(mac: true) + SettingsCatalog.entries(mac: false)).flatMap { e -> [String] in
            switch e.place {
            case .settings(let t): return [e.title, t.row, t.group].compactMap { $0 }
            case .bot: return []
            }
        })
        let files = try SourceFiles.swift()
        #expect(Self.otherPlaces.isSubset(of: files.map(\.name)))
        let row = /(?:SettingsRow\((?:icon: [^,]+, )?(?:iconTint: [^,]+, )?title: |ChoiceRow\()"([^"\\]+)"/
        var titles: Set<String> = []
        for file in files where !Self.otherPlaces.contains(file.name) {
            for m in file.text.matches(of: row) {
                let title = String(m.1)
                titles.insert(title)
                if !known.contains(title), Self.whyNotASetting[title] == nil { Issue.record("No entry in SettingsCatalog: \(title) in \(file.name)") }
            }
        }
        let gone = Set(Self.whyNotASetting.keys).subtracting(titles).sorted()
        #expect(gone.isEmpty, "No row has these titles. Shorten the list `whyNotASetting`: \(gone)")
    }
}

@Suite("Order, kinds and finding of files")
struct FileListingTests {
    func entry(_ name: String, dir: Bool = false, size: Int = 0, at: TimeInterval = 0, mime: String? = nil) throws -> FileEntry {
        var json: [String: Any] = ["name": name, "path": "/" + name, "isDir": dir, "size": size, "modifiedAt": RFC3339.format(Date(timeIntervalSince1970: at))]
        if let mime { json["mimeType"] = mime }
        return try AcornJSON.decoder.decode(FileEntry.self, from: JSONSerialization.data(withJSONObject: json))
    }

    @Test func foldersStayFirstInEveryOrder() throws {
        let all = [try entry("b2.txt", size: 9, at: 5), try entry("b10.txt", size: 1, at: 9), try entry("z", dir: true, at: 1), try entry("a.pdf", size: 4, at: 7)]
        var l = FileListing()
        #expect(l.sorted(all).map(\.name) == ["z", "a.pdf", "b2.txt", "b10.txt"])
        l.choose(.size)
        #expect(l.reversed && l.sorted(all).map(\.name) == ["z", "b2.txt", "a.pdf", "b10.txt"])
        l.choose(.date)
        #expect(l.sorted(all).map(\.name) == ["z", "b10.txt", "a.pdf", "b2.txt"])
        l.choose(.kind)
        #expect(!l.reversed && l.sorted(all).map(\.name) == ["z", "a.pdf", "b2.txt", "b10.txt"])
    }

    @Test func theChoiceIsKept() {
        var l = FileListing()
        l.choose(.date)
        l.searchesText = false
        #expect(FileListing(rawValue: l.rawValue) == l)
        #expect(FileListing(rawValue: "nonsense") == nil)
    }

    @Test func aFileHasOneKind() throws {
        for (name, mime, kind) in [("a.PDF", "", FileKind.documents), ("a.csv", "text/plain", .tables), ("a.swift", "text/plain", .code), ("photo", "image/png", .images),
                                   ("song", "audio/mpeg", .media), ("a.tar.gz", "", .archives),
                                   ("a.ts", "video/mp2t", .code), ("a.xlsx", "", .tables), ("a.txt", "", .documents)] {
            let e = try entry(name, mime: mime)
            #expect(FileKind.allCases.filter { $0.contains(e) } == [kind], "\(name)")
        }
        let folder = try entry("a.pdf", dir: true)
        #expect(!FileKind.documents.contains(folder))
    }

    @Test func theIconSaysTheKind() {
        func icon(_ name: String, _ mime: String = "") -> String { FileIcon.symbol(name: name, mime: mime, isDir: false) }
        for kind in FileKind.allCases where kind != .media {
            for ending in kind.extensions where ending != "pdf" { #expect(icon("a." + ending) == kind.symbol, "\(ending)") }
        }
        #expect(icon("a.pdf") != FileKind.documents.symbol)
        #expect(icon("a.mp3") == icon("song", "audio/mpeg") && icon("a.mov") == icon("clip", "video/mp4"))
        #expect(icon("a.mp3") != icon("a.mov"))
        #expect(icon("a.unknown") == "doc")
    }

    @Test func theFilesOfABotOpenInItsFolder() {
        let app = AppModel(store: Fixtures.store())
        app.showFiles(in: .bot("bot_pip"))
        #expect(app.filesTarget?.root == .bot("bot_pip") && app.filesTarget?.path == "/")
        #expect(app.selection == .library(.files))
        app.showInFiles(FileSource(root: "shared", path: "/a/b.txt"))
        #expect(app.filesTarget?.root == .shared && app.filesTarget?.path == "/a")
    }
}

@Suite("What changed in a text")
struct TextChangesTests {
    @Test func aChangedLineIsMarkedByItsWords() {
        let c = TextChanges(from: "Be short.\nAnswer in English.\nEnd", to: "Be short.\nAnswer in German.\nEnd")
        #expect(c.summary == "1 line changed")
        #expect(c.rows.contains(.removed([.init(text: "Answer in ", changed: false), .init(text: "English", changed: true), .init(text: ".", changed: false)])))
        #expect(c.rows.contains(.added([.init(text: "Answer in ", changed: false), .init(text: "German", changed: true), .init(text: ".", changed: false)])))
    }

    @Test func addedRemovedAndNothing() {
        #expect(TextChanges(from: "a", to: "a\nb\nc").summary == "2 lines added")
        #expect(TextChanges(from: "a\nb", to: "a").summary == "1 line removed")
        #expect(TextChanges(from: "", to: "a").summary == "1 line added")
        let same = TextChanges(from: "a", to: "a")
        #expect(same.isEmpty && same.summary == "No difference")
    }

    @Test func aLongSameTextIsFolded() {
        let lines = (1...30).map { "line number \($0)" }
        var other = lines
        other[15] = "line number XX"
        let c = TextChanges(from: lines.joined(separator: "\n"), to: other.joined(separator: "\n"))
        #expect(c.rows.count == 1 + 2 + 2 + 2 + 1)
        #expect(c.rows.first == .skipped(13) && c.rows.last == .skipped(12))
    }

    @Test func aVersionSaysWhatItDidToTheOneBefore() async {
        func version(_ n: Int, _ text: String, restored: Int? = nil) -> InstructionVersion {
            .init(version: n, text: text, author: .init(kind: .user), restoredFrom: restored, createdAt: Date(timeIntervalSince1970: 0))
        }
        let list = await InstructionHistoryGroup.Entry.list([version(3, "a", restored: 1), version(2, "a\nb"), version(1, "a")])
        #expect(list.map(\.change) == ["Brought back version 1", "1 line added", "First version"])
    }

    @Test func nothingIsLost() {
        let a = "one\ntwo\n\nthree  four\n", b = "one\n2\nthree four\nfive"
        let c = TextChanges(from: a, to: b)
        func text(_ keep: (TextChanges.Row) -> [TextChanges.Piece]?) -> String { c.rows.compactMap(keep).map { $0.map(\.text).joined() }.joined(separator: "\n") }
        #expect(text { if case .same(let s) = $0 { [.init(text: s, changed: false)] } else if case .removed(let p) = $0 { p } else { nil } } == a)
        #expect(text { if case .same(let s) = $0 { [.init(text: s, changed: false)] } else if case .added(let p) = $0 { p } else { nil } } == b)
    }
}

@Suite("Text size")
struct TextScaleTests {
    @Test func stepsAndLimits() {
        #expect(TextScale.step(from: 100, by: 1) == 110 && TextScale.step(from: 100, by: -1) == 92)
        #expect(TextScale.step(from: 150, by: 1) == nil && TextScale.step(from: 85, by: -1) == nil)
        #expect(TextScale.valid(nil) == 100 && TextScale.valid(147) == 150 && TextScale.valid(-5) == 85)
    }

    @Test(.readsTheSource) func everyFontFollowsTheTextSize() throws {
        let fixed = /\.font\(\.(largeTitle|title|title2|title3|headline|subheadline|body|callout|footnote|caption|caption2)\b/
        var found: [String] = []
        for f in try SourceFiles.swift() where !["Root/PhoneViews.swift", "Design/PhoneNative.swift", "Tasks/TaskPanel.swift", "System/WidgetViews.swift", "System/WidgetApprovals.swift", "System/WorkActivityViews.swift"].contains(f.name) {
            for (n, line) in f.text.components(separatedBy: "\n").enumerated() where line.firstMatch(of: fixed) != nil { found.append("\(f.name):\(n + 1)") }
        }
        #expect(found.isEmpty, "Use .acornBody and the like, or .system(size:): \(found.joined(separator: ", "))")
    }
}

@Suite("Increase Contrast", .serialized)
@MainActor
struct ContrastTests {
    @Test func textReachesSevenToOne() {
        let theme = AcornTheme.current
        AcornContrast.forced = true
        defer { AcornContrast.forced = nil; AcornTheme.current = theme }
        for t in AcornTheme.allCases {
            AcornTheme.current = t
            for dark in [false, true] {
                for (ground, back) in [("canvas", AcornColor.canvas), ("pane", AcornColor.pane), ("surface", AcornColor.surface), ("raised", AcornColor.raised)] {
                    let b = ColorReading(back, dark: dark)
                    #expect(b.alpha == 1, "\(t) \(ground) lets something through")
                    for (name, c, least) in [("ink", AcornColor.ink, 12.0), ("inkSecondary", AcornColor.inkSecondary, 7), ("inkTertiary", AcornColor.inkTertiary, 7),
                                             ("moss", AcornColor.moss, 5.5), ("amber", AcornColor.amber, 5.5), ("rust", AcornColor.rust, 5.5),
                                             ("sky", AcornColor.sky, 5.5), ("plum", AcornColor.plum, 5.5)] {
                        let r = ColorReading(c, dark: dark).contrast(to: b)
                        #expect(r >= least, "\(t) \(dark ? "dark" : "light"): \(name) on \(ground) is \(r)")
                    }
                }
            }
        }
    }

    @Test func withoutItTheThemeKeepsItsColours() {
        let theme = AcornTheme.current
        AcornContrast.forced = false
        AcornTheme.current = .acorn
        defer { AcornContrast.forced = nil; AcornTheme.current = theme }
        #expect(ColorReading(AcornColor.canvas).hex == "#FAF7F2")
    }
}

#if os(macOS)
@MainActor
private final class FakeKeys: HotKeySystem {
    var taken: Set<UInt16> = []
    var system: Set<UInt16> = []
    private var held: [HotKeySlot: (UInt16, KeyCombo.Mods)] = [:]
    private var presses: [HotKeySlot: @MainActor () -> Void] = [:]
    var registered: (UInt16, KeyCombo.Mods)? { held[.quickMessage] }
    var press: (@MainActor () -> Void)? { presses[.quickMessage] }
    func key(of slot: HotKeySlot) -> (UInt16, KeyCombo.Mods)? { held[slot] }
    func press(_ slot: HotKeySlot) { presses[slot]?() }
    func register(_ slot: HotKeySlot, keyCode: UInt16, mods: KeyCombo.Mods, pressed: @escaping @MainActor () -> Void) -> HotKeyProblem? {
        unregister(slot)
        if system.contains(keyCode) { return .system }
        if taken.contains(keyCode) { return .taken }
        held[slot] = (keyCode, mods)
        presses[slot] = pressed
        return nil
    }
    func unregister(_ slot: HotKeySlot) { held[slot] = nil; presses[slot] = nil }
    func belongsToSystem(keyCode: UInt16, mods: KeyCombo.Mods) -> Bool { system.contains(keyCode) }
}

@Suite("Quick message")
@MainActor
struct QuickMessageTests {
    func defaults() -> UserDefaults {
        let name = "quick-tests-\(UUID().uuidString)"
        let d = UserDefaults(suiteName: name)!
        d.removePersistentDomain(forName: name)
        return d
    }

    @Test func theKeyWorksChangesAndGoesOff() {
        let keys = FakeKeys(), d = defaults(), q = QuickKey(defaults: d)
        #expect(!q.isActive && keys.registered == nil)
        var pressed = 0
        q.start(system: keys) { pressed += 1 }
        #expect(q.isActive && keys.registered?.0 == 49)
        keys.press?()
        #expect(pressed == 1)
        #expect(q.set(KeyCombo("k", [.control, .option]), keyCode: 40) == nil)
        #expect(keys.registered?.0 == 40)
        #expect(QuickKey(defaults: d).setting.combo == KeyCombo("k", [.control, .option]))
        q.pause()
        #expect(keys.registered == nil)
        q.resume()
        #expect(keys.registered?.0 == 40)
        q.turn(on: false)
        #expect(!q.isActive && keys.registered == nil && q.problem == nil)
        #expect(!QuickKey(defaults: d).setting.isOn)
        q.reset()
        #expect(q.setting == .standard && keys.registered?.0 == 49)
    }

    @Test func twoKeysWorkSideBySide() {
        let keys = FakeKeys(), d = defaults(), quick = QuickKey(defaults: d), ask = QuickKey(slot: .askScreen, defaults: d)
        var pressed: [HotKeySlot] = []
        quick.goesBefore(ask)
        quick.start(system: keys) { pressed.append(.quickMessage) }
        ask.start(system: keys) { pressed.append(.askScreen) }
        #expect(quick.isActive && ask.isActive && ask.setting.combo.display == "⌃⇧⌘Space")
        #expect(QuickKey.rule(ask.setting.combo) == nil)
        keys.press(.askScreen)
        keys.press(.quickMessage)
        #expect(pressed == [.askScreen, .quickMessage])
        #expect(ask.set(quick.setting.combo, keyCode: 49)?.contains("Quick Message") == true)
        #expect(ask.isActive && keys.key(of: .askScreen)?.1 == [.control, .shift, .command], "the old key stays")
        ask.turn(on: false)
        #expect(quick.isActive && keys.key(of: .quickMessage) != nil && keys.key(of: .askScreen) == nil)
        #expect(!QuickKey(slot: .askScreen, defaults: d).setting.isOn && QuickKey(defaults: d).setting.isOn)
        ask.reset()
        #expect(ask.isActive && ask.setting == .askScreen)
    }

    @Test(arguments: [true, false]) func theOlderKeyWinsTheSameKeys(quickStartsFirst: Bool) {
        let keys = FakeKeys(), d = defaults(), same = KeyCombo("k", [.control, .option])
        for slot in [HotKeySlot.quickMessage, .askScreen] {
            let alone = QuickKey(slot: slot, defaults: d)
            alone.start(system: FakeKeys()) {}
            #expect(alone.set(same, keyCode: 40) == nil)
        }
        let quick = QuickKey(defaults: d), ask = QuickKey(slot: .askScreen, defaults: d)
        quick.goesBefore(ask)
        for key in quickStartsFirst ? [quick, ask] : [ask, quick] { key.start(system: keys) {} }
        func quickHasIt() -> Bool { quick.isActive && quick.problem == nil && keys.key(of: .quickMessage)?.0 == 40 && !ask.isActive && ask.problem == .ours(.quickMessage) && keys.key(of: .askScreen) == nil }
        #expect(quickHasIt())
        quick.turn(on: false)
        #expect(ask.isActive && ask.problem == nil && keys.key(of: .askScreen)?.0 == 40)
        quick.turn(on: true)
        #expect(quickHasIt())
        for key in [ask, quick] { key.pause() }
        for key in [ask, quick] { key.resume() }
        #expect(quickHasIt())
        quick.reset()
        #expect(quick.isActive && ask.isActive && keys.key(of: .askScreen)?.0 == 40)
        #expect(ask.set(quick.setting.combo, keyCode: 49) != nil && quick.set(same, keyCode: 40) != nil && quick.isActive && ask.isActive)
    }

    @Test func oneRecorderStopsTheOther() {
        let first = KeyRecorder(), second = KeyRecorder()
        var cancels = 0
        first.start { _ in
            cancels += 1
            first.stop()
        }
        second.start { _ in Issue.record("the second goes on") }
        second.start { _ in Issue.record("the second goes on") }
        #expect(cancels == 1)
        second.stop()
        first.start { _ in cancels += 1 }
        #expect(cancels == 1)
        first.stop()
    }

    @Test func aConflictIsSaid() {
        let keys = FakeKeys(), q = QuickKey(defaults: defaults())
        keys.taken = [49]
        keys.system = [50]
        q.start(system: keys) {}
        #expect(q.problem == .taken && !q.isActive)
        #expect(q.problem?.text(q.setting.combo).contains("⌃⇧Space") == true)
        let before = q.setting
        #expect(q.set(KeyCombo("x", [.control, .option]), keyCode: 50)?.contains("macOS") == true)
        #expect(q.set(AppAction.inbox.defaultCombo, keyCode: 34) != nil)
        #expect(q.set(KeyCombo("c", .command), keyCode: 8) != nil)
        #expect(q.set(KeyCombo("a", .control), keyCode: 0) != nil)
        #expect(q.set(KeyCombo("a", .option), keyCode: 0) != nil)
        #expect(q.setting == before, "a key that cannot work is not kept")
    }

    @Test func aTakenKeyLeavesTheOldOne() {
        let keys = FakeKeys(), d = defaults(), q = QuickKey(defaults: d)
        keys.taken = [40]
        q.start(system: keys) {}
        let new = KeyCombo("k", [.control, .option])
        #expect(q.set(new, keyCode: 40)?.contains("another app") == true)
        #expect(q.setting == .standard && q.isActive && keys.registered?.0 == 49)
        #expect(QuickKey(defaults: d).setting == .standard)
        q.pause()
        #expect(q.set(new, keyCode: 40) != nil && keys.registered == nil)
        q.resume()
        #expect(q.isActive && keys.registered?.0 == 49)
    }

    @Test func theSystemsListIsRead() {
        let list: [[String: Any]] = [["kHISymbolicHotKeyCode": 49, "kHISymbolicHotKeyModifiers": 256, "kHISymbolicHotKeyEnabled": true],
                                     ["kHISymbolicHotKeyCode": 49, "kHISymbolicHotKeyModifiers": 4096, "kHISymbolicHotKeyEnabled": false]]
        #expect(CarbonHotKeys.contains(list, keyCode: 49, mods: .command))
        #expect(!CarbonHotKeys.contains(list, keyCode: 49, mods: .control))
        #expect(!CarbonHotKeys.contains(list, keyCode: 49, mods: [.command, .shift]))
    }

    @Test func aNameAtTheStartChoosesTheBot() async throws {
        let store = AcornStore(account: Fixtures.account, transport: FixtureTransport())
        await store.refreshAll()
        let bot = try #require(store.bots.last)
        let hit = QuickMessage.addressee("@\(bot.name.lowercased()), what is new?", bots: store.bots)
        #expect(hit?.0.id == bot.id && hit?.1 == "what is new?")
        #expect(QuickMessage.addressee("@\(bot.handle)", bots: store.bots) == nil)
        #expect(QuickMessage.addressee("@nobody hi", bots: store.bots) == nil)
        #expect(QuickMessage.addressee("mail a@b.c", bots: store.bots) == nil)
        let q = QuickMessage(defaults: defaults())
        #expect(q.bot(in: store)?.id == store.bots.first?.id && q.phase(in: store) == .writing)
        q.step(1, in: store)
        #expect(q.bot(in: store)?.id == store.bots[1].id)
    }

    nonisolated struct TakesNoMessage: HTTPTransport {
        var refuses: Bool
        func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
            guard request.httpMethod == "POST", request.url!.path.hasSuffix("/messages") else { return try await FixtureTransport().send(request) }
            guard refuses else { throw URLError(.cannotConnectToHost) }
            return (Data(#"{"error":{"code":"invalid_input","message":"No."}}"#.utf8), HTTPURLResponse(url: request.url!, statusCode: 400, httpVersion: nil, headerFields: nil)!)
        }
    }

    @Test(arguments: [false, true]) func aMessageThatDoesNotGoOutSaysSo(refused: Bool) async throws {
        let store = AcornStore(account: Fixtures.account, transport: TakesNoMessage(refuses: refused))
        await store.refreshAll()
        let q = QuickMessage(defaults: defaults())
        q.text = " hello "
        q.send(store)
        #expect(q.text.isEmpty && q.phase(in: store) == .sending)
        await store.outbox.flush()
        #expect(q.phase(in: store) == (refused ? .refused : .offline))
        #expect(q.item(in: store)?.text == "hello")
        store.outbox.delete(try #require(q.sent).id)
        #expect(q.phase(in: store) == .writing)
    }

    private nonisolated struct Echo: HTTPTransport {
        var status: String
        func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
            let url = request.url!
            guard request.httpMethod == "POST", url.path.hasSuffix("/messages") else { return try await FixtureTransport().send(request) }
            let sent = try JSONSerialization.jsonObject(with: request.httpBody ?? Data()) as? [String: Any]
            let item: [String: Any] = ["id": "mine", "threadId": url.pathComponents[3], "seq": 9000, "kind": "user_message", "author": ["type": "user"],
                                       "createdAt": "2026-12-18T12:00:00Z", "updatedAt": "2026-12-18T12:00:00Z", "status": status, "text": sent?["text"] ?? "",
                                       "data": ["attachments": [], "voice": false, "clientId": sent?["clientId"] ?? ""]]
            return (try JSONSerialization.data(withJSONObject: item), HTTPURLResponse(url: url, statusCode: 200, httpVersion: nil, headerFields: nil)!)
        }
    }

    private func sent(_ status: String = "done") async throws -> (QuickMessage, AcornStore, (ItemKind, ItemStatus, String?) -> Void, (BotState) -> Void) {
        let store = AcornStore(account: Fixtures.account, transport: Echo(status: status))
        await store.refreshAll()
        let bot = try #require(store.bots.first), q = QuickMessage(defaults: defaults())
        func state(_ s: BotState) {
            var now = bot.status
            now.state = s
            store.apply(.botStatus(BotStatusEvent(botId: bot.id, status: now)))
        }
        var seq = 9000
        func item(_ kind: ItemKind, _ status: ItemStatus, _ text: String?) {
            seq += 1
            store.apply(.itemCreated(Item(id: "i\(seq)", threadId: bot.threadId, seq: seq, kind: kind, author: Author(type: kind == .userMessage ? .user : .bot),
                                          createdAt: Date(), status: status, text: text)))
        }
        state(status == "queued" ? .working : .idle)
        q.text = "what is new?"
        q.send(store)
        #expect(q.phase(in: store) == .sending)
        await store.outbox.flush()
        #expect(q.item(in: store)?.id == "mine" && q.text.isEmpty)
        return (q, store, item, state)
    }

    @Test func anAnswerIsReadOnlyWhenItIsComplete() async throws {
        let (q, store, item, state) = try await sent()
        state(.working)
        #expect(q.phase(in: store) == .working)
        item(.assistantMessage, .done, "I look.")
        #expect(q.phase(in: store) == .working, "the bot goes on after its first words")
        item(.assistantMessage, .streaming, "Three th")
        q.markSeen(in: store)
        q.open()
        #expect(q.sent != nil, "half an answer is not read")
        store.apply(.itemUpdated(Item(id: "i9002", threadId: q.item(in: store)?.threadId ?? "", seq: 9002, kind: .assistantMessage, author: Author(type: .bot),
                                      createdAt: Date(), status: .done, text: "Three things.")))
        item(.turnSummary, .done, nil)
        state(.idle)
        #expect(q.phase(in: store) == .answered && q.answers(in: store).map(\.text) == ["I look.", "Three things."])
        item(.userMessage, .done, "And now?")
        item(.assistantMessage, .done, "Something else.")
        #expect(q.answers(in: store).count == 2 && q.phase(in: store) == .answered)
        let window = NSWindow(contentRect: NSRect(x: -20000, y: -20000, width: 680, height: 620), styleMask: [.borderless], backing: .buffered, defer: true)
        window.isReleasedWhenClosed = false
        window.contentView = NSHostingView(rootView: QuickStage.view(q, AppModel(store: store)))
        window.contentView?.layoutSubtreeIfNeeded()
        try await Task.sleep(for: .milliseconds(100))
        NotificationCenter.default.post(name: NSWindow.didBecomeKeyNotification, object: QuickPanel(contentRect: .zero, styleMask: [.borderless], backing: .buffered, defer: true))
        #expect(!q.wasSeen, "another question window came to the front")
        q.markSeen(in: store)
        q.open(asBefore: true)
        #expect(q.sent != nil, "a window that comes back shows the same answer")
        q.open()
        #expect(q.sent == nil && q.phase(in: store) == .writing)
    }

    @Test func aTurnCanEndWithoutAnAnswer() async throws {
        let (q, store, item, _) = try await sent()
        item(.turnSummary, .done, nil)
        #expect(q.phase(in: store) == .stopped)
        q.markSeen(in: store)
        #expect(!q.wasSeen)
        let (failed, other, say, _) = try await sent()
        say(.error, .error, "The brain is out of credit.")
        #expect(failed.phase(in: other) == .answered && failed.answers(in: other).map(\.text) == ["The brain is out of credit."])
    }

    @Test func aBusyBotIsWaitedFor() async throws {
        let (q, store, _, _) = try await sent("queued")
        #expect(q.phase(in: store) == .waiting && q.answers(in: store).isEmpty)
    }

    @Test func thePanelStaysOnEveryScreen() {
        for area in [NSRect(x: 0, y: 0, width: 1512, height: 944), NSRect(x: -1024, y: 200, width: 1024, height: 640), NSRect(x: 0, y: 0, width: 600, height: 500)] {
            #expect(area.contains(QuickPanel.frame(in: area)), "\(area)")
        }
    }
}
#endif

@Suite("Telegram token")
struct TelegramTokenTests {
    static let token = "1234567890:AAExampleExampleExampleExample_-1234"

    @Test func itIsFoundInWhatWasPasted() {
        #expect(TelegramToken.find(in: Self.token) == Self.token)
        #expect(TelegramToken.find(in: "Done! Use this token to access the HTTP API:\n\(Self.token)\nKeep your token secure") == Self.token)
        #expect(TelegramToken.find(in: "`\(Self.token)`") == Self.token)
    }

    @Test func otherTextIsNoToken() {
        for s in ["", "abc", "@my_bot", "12:34", "https://t.me/BotFather", "123456789:short"] { #expect(TelegramToken.find(in: s) == nil, "\(s)") }
    }
}

@Suite("Saving a file")
@MainActor
struct FileExportTests {
    private func folder() throws -> URL {
        let url = FileManager.default.temporaryDirectory.appendingPathComponent("acorn-export-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: url, withIntermediateDirectories: true)
        return url
    }

    @Test func aFileTakesThePlaceOfTheOldOne() async throws {
        let folder = try folder()
        defer { try? FileManager.default.removeItem(at: folder) }
        let file = folder.appendingPathComponent("new"), target = folder.appendingPathComponent("Backup.acornbackup")
        try Data("one".utf8).write(to: file)
        try FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: file.path)
        try await FileExport.put(file, at: target)
        #expect(try Data(contentsOf: target) == Data("one".utf8))
        try FileManager.default.setAttributes([.posixPermissions: 0o644], ofItemAtPath: target.path)
        try Data("two".utf8).write(to: file)
        try await FileExport.put(file, at: target)
        #expect(try Data(contentsOf: target) == Data("two".utf8))
        #expect(try FileManager.default.attributesOfItem(atPath: target.path)[.posixPermissions] as? Int == 0o600)
        #expect(try FileManager.default.contentsOfDirectory(atPath: folder.path).sorted() == ["Backup.acornbackup", "new"])
    }

    @Test func aFailureLeavesTheOldOne() async throws {
        let folder = try folder()
        defer { try? FileManager.default.removeItem(at: folder) }
        let target = folder.appendingPathComponent("Backup.acornbackup")
        try Data("old".utf8).write(to: target)
        await #expect(throws: (any Error).self) { try await FileExport.put(folder.appendingPathComponent("not there"), at: target) }
        #expect(try Data(contentsOf: target) == Data("old".utf8))
    }
}

#if os(macOS)
@Suite("A found setting", .serialized)
@MainActor
struct SettingsScrollTests {
    @Observable final class Page { var rows: [String] = [] }

    struct Content: View {
        var page: Page
        var body: some View {
            VStack(spacing: 0) {
                ForEach(page.rows, id: \.self) { SettingsRow(title: $0).frame(height: $0 == "Space" ? 3000 : 60) }
                Color.clear.frame(height: 3000)
            }
        }
    }

    @Test func thePageScrollsToARowThatComesLate() async throws {
        let page = Page(), size = CGSize(width: 500, height: 400)
        let host = NSHostingView(rootView: SettingsPageScroll(target: SettingsSpot(row: "Late"), token: 1) { Content(page: page) })
        let window = NSWindow(contentRect: CGRect(origin: CGPoint(x: -9000, y: -9000), size: size), styleMask: [.borderless], backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.contentView = host
        defer { window.close() }
        host.layoutSubtreeIfNeeded()
        func find(_ v: NSView) -> NSScrollView? { v as? NSScrollView ?? v.subviews.lazy.compactMap(find).first }
        let scroll = try #require(find(host))
        try await Task.sleep(for: .seconds(1.5))
        #expect(scroll.documentVisibleRect.minY < 1)
        page.rows = ["Space", "Late"]
        try await until("the row is in the middle") {
            host.layoutSubtreeIfNeeded()
            return (2780...2880).contains(scroll.documentVisibleRect.minY)
        }
    }

    private nonisolated final class Server: HTTPTransport, @unchecked Sendable {
        private let lock = NSLock()
        private var up: Bool
        init(isUp: Bool = true) { up = isUp }
        var isUp: Bool {
            get { lock.withLock { up } }
            set { lock.withLock { up = newValue } }
        }

        func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
            guard isUp else { throw URLError(.cannotConnectToHost) }
            return try await FixtureTransport().send(request)
        }
    }

    private func show(_ view: some View, _ size: CGSize) -> NSWindow {
        let window = NSWindow(contentRect: CGRect(origin: CGPoint(x: -9000, y: -9000), size: size), styleMask: [.borderless], backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.contentView = NSHostingView(rootView: view)
        window.contentView?.layoutSubtreeIfNeeded()
        return window
    }

    @Test func theBackupPageLoadsAgainWhenTheConnectionIsBack() async throws {
        let server = Server(isUp: false), store = AcornStore(account: Fixtures.account, transport: server)
        let app = AppModel(store: store)
        let window = show(BackupSettingsView().environment(app).environment(store), CGSize(width: 680, height: 800))
        defer { window.close() }
        try await Task.sleep(for: .milliseconds(300))
        #expect(store.backups == nil)
        server.isUp = true
        await store.startDemo()
        try await until("the backups are there in place of the error") {
            window.contentView?.layoutSubtreeIfNeeded()
            return store.backups != nil
        }
    }
}
#endif
