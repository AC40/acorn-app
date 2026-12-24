import AcornBlob
import Foundation
import SwiftUI
import Testing
@testable import AcornKit
@testable import AcornUI
import AcornFixtures

/// The Swift files of AcornUI; empty on a device, where they are not there.
private func sources(_ folder: String = "AcornKit/Sources/AcornUI") -> [(name: String, text: String)] {
    var root = URL(fileURLWithPath: #filePath)
    for _ in 0..<4 { root.deleteLastPathComponent() }
    root.appendPathComponent(folder)
    let files = FileManager.default.enumerator(at: root, includingPropertiesForKeys: nil)?.compactMap { $0 as? URL } ?? []
    return files.filter { $0.pathExtension == "swift" }.compactMap { f in
        (try? String(contentsOf: f, encoding: .utf8)).map { (String(f.path.dropFirst(root.path.count + 1)), $0) }
    }
}

@Suite("Search in Settings")
@MainActor
struct SettingsCatalogTests {
    func first(_ q: String, mac: Bool = true) -> String? { SettingsCatalog.search(q, in: SettingsCatalog.entries(mac: mac)).first?.title }

    @Test func otherWordsFindTheSetting() {
        #expect(first("dark mode") == "Light or dark")
        #expect(first("font bigger") == "Text size")
        // The size of the text, and the calls.
        let zoom = SettingsCatalog.search("zoom", in: SettingsCatalog.entries(mac: true)).map(\.title)
        #expect(zoom.contains("Text size") && zoom.contains("Zoom"))
        #expect(first("telegram") == "Telegram")
        #expect(first("gmail") == "Mail accounts")
        #expect(first("mail") == "Mail accounts")
        #expect(first("this mac") == "Let bots use this Mac")
        #expect(SettingsCatalog.search("apple data", in: SettingsCatalog.entries(mac: true)).prefix(3).map(\.title).contains("Apple apps"))
        #expect(first("restore") != nil)
        #expect(first("global hotkey") == "Quick message from any app")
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
        // Each page is in the list, or has a row on the page it is part of.
        #expect(Set(SettingsCategory.allCases.flatMap(\.sections)) == Set(SettingsSection.visible.filter { $0.parent == nil }))
        #expect(SettingsSection.visible.allSatisfy { $0.parent.map { $0.parent == nil && SettingsSection.visible.contains($0) } ?? true })
        #expect(Set(BotSettingsSection.groups.flatMap(\.sections)) == Set(BotSettingsSection.allCases))
    }

    /// A renamed row would leave a hit that glows nowhere.
    @Test func everyEntryPointsAtARowThatExists() {
        // The Mac app itself brings the page of this Mac, the voice package the names of the devices.
        let text = (sources().filter { $0.name != "Settings/SettingsCatalog.swift" } + sources("Apps") + sources("AcornModules/Sources"))
            .map(\.text).joined(separator: "\n")
        guard !text.isEmpty else { return }
        for e in SettingsCatalog.entries(mac: true) + SettingsCatalog.entries(mac: false) {
            guard case .settings(let t) = e.place else { continue }
            for title in [t.group, t.row].compactMap({ $0 }) {
                let exists = text.contains("\"\(title)\"")
                #expect(exists, "\(t.section.rawValue): “\(title)” is not in the app")
            }
        }
    }

    /// Rows that say something or belong to a list, not settings of their own.
    static let notSettings: Set<String> = ["Version", "Host", "Up for", "Disk", "Use a downloaded backup", "Try it"]

    /// A new row without an entry could not be found.
    @Test func everyRowOfASettingsPageIsFound() throws {
        let pages = ["Screens/SettingsView.swift", "Screens/NotificationSettings.swift", "Screens/MailSettings.swift", "Screens/SafetySettingsView.swift", "Speech/VoiceSettings.swift",
                     "Settings/BackupSettings.swift", "Quick/QuickMessageView.swift", "Turns/FallbackSettings.swift",
                     "System/AppLockViews.swift", "System/WorkActivityViews.swift", "Meetings/MeetingSettingsView.swift"]
        let known = Set((SettingsCatalog.entries(mac: true) + SettingsCatalog.entries(mac: false)).flatMap { e -> [String] in
            guard case .settings(let t) = e.place else { return [e.title] }
            return [e.title, t.row, t.group].compactMap { $0 }
        })
        let row = /SettingsRow\((?:icon: [^,]+, iconTint: [^,]+, )?title: "([^"\\]+)"/
        var missing: [String] = []
        for file in sources() where pages.contains(file.name) {
            for m in file.text.matches(of: row) where !known.contains(String(m.1)) && !Self.notSettings.contains(String(m.1)) {
                missing.append("\(file.name): \(m.1)")
            }
        }
        #expect(missing.isEmpty, "No entry in SettingsCatalog: \(missing.joined(separator: "; "))")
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
                                   ("song", "audio/mpeg", .media), ("a.tar.gz", "", .archives)] {
            let e = try entry(name, mime: mime)
            #expect(FileKind.allCases.filter { $0.contains(e) } == [kind], "\(name)")
        }
        let folder = try entry("a.pdf", dir: true)
        #expect(!FileKind.documents.contains(folder))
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

    /// `.title2` and the like keep the system's size on the Mac: text that
    /// does not follow ⌘+.
    @Test func everyFontFollowsTheTextSize() {
        let fixed = /\.font\(\.(largeTitle|title|title2|title3|headline|subheadline|body|callout|footnote|caption|caption2)\b/
        var found: [String] = []
        // The iPhone has the system's text size, so its own views may use them. Widgets have a fixed size.
        for f in sources() where !["Root/PhoneViews.swift", "Tasks/TaskPanel.swift", "System/WidgetViews.swift", "System/WorkActivityViews.swift"].contains(f.name) {
            for (n, line) in f.text.components(separatedBy: "\n").enumerated() where line.firstMatch(of: fixed) != nil { found.append("\(f.name):\(n + 1)") }
        }
        #expect(found.isEmpty, "Use .acornBody and the like, or .system(size:): \(found.joined(separator: ", "))")
    }
}

@Suite("Increase Contrast", .serialized)
@MainActor
struct ContrastTests {
    typealias RGB = (r: Double, g: Double, b: Double, a: Double)

    func resolve(_ c: Color, dark: Bool) -> RGB {
        var e = EnvironmentValues()
        e.colorScheme = dark ? .dark : .light
        #if os(macOS)
        var out: RGB = (0, 0, 0, 1)
        NSAppearance(named: dark ? .darkAqua : .aqua)!.performAsCurrentDrawingAppearance {
            let n = NSColor(c).usingColorSpace(.sRGB)!
            out = (n.redComponent, n.greenComponent, n.blueComponent, n.alphaComponent)
        }
        return out
        #else
        var r: CGFloat = 0, g: CGFloat = 0, b: CGFloat = 0, a: CGFloat = 0
        UIColor(c).resolvedColor(with: UITraitCollection(userInterfaceStyle: dark ? .dark : .light)).getRed(&r, green: &g, blue: &b, alpha: &a)
        return (r, g, b, a)
        #endif
    }

    func luminance(_ c: RGB) -> Double {
        func l(_ v: Double) -> Double { v <= 0.04045 ? v / 12.92 : pow((v + 0.055) / 1.055, 2.4) }
        return 0.2126 * l(c.r) + 0.7152 * l(c.g) + 0.0722 * l(c.b)
    }

    func ratio(_ a: RGB, _ b: RGB) -> Double {
        let x = luminance(a), y = luminance(b)
        return (max(x, y) + 0.05) / (min(x, y) + 0.05)
    }

    @Test func textReachesSevenToOne() {
        let theme = AcornTheme.current
        AcornContrast.forced = true
        defer { AcornContrast.forced = nil; AcornTheme.current = theme }
        for t in AcornTheme.allCases {
            AcornTheme.current = t
            for dark in [false, true] {
                for (ground, back) in [("canvas", AcornColor.canvas), ("pane", AcornColor.pane), ("surface", AcornColor.surface), ("raised", AcornColor.raised)] {
                    let b = resolve(back, dark: dark)
                    #expect(b.a == 1, "\(t) \(ground) lets something through")
                    for (name, c, least) in [("ink", AcornColor.ink, 12.0), ("inkSecondary", AcornColor.inkSecondary, 7), ("inkTertiary", AcornColor.inkTertiary, 7),
                                             ("moss", AcornColor.moss, 5.5), ("amber", AcornColor.amber, 5.5), ("rust", AcornColor.rust, 5.5),
                                             ("sky", AcornColor.sky, 5.5), ("plum", AcornColor.plum, 5.5)] {
                        let r = ratio(resolve(c, dark: dark), b)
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
        let c = resolve(AcornColor.canvas, dark: false)
        #expect(abs(c.r - 0xFA / 255.0) < 0.01 && abs(c.b - 0xF2 / 255.0) < 0.01)
    }
}

#if os(macOS)
/// Stands in for macOS: a test never takes a key on the Mac it runs on.
@MainActor
private final class FakeKeys: HotKeySystem {
    var taken: Set<UInt16> = []
    var system: Set<UInt16> = []
    var registered: (UInt16, KeyCombo.Mods)?
    var press: (@MainActor () -> Void)?
    func register(keyCode: UInt16, mods: KeyCombo.Mods, pressed: @escaping @MainActor () -> Void) -> HotKeyProblem? {
        unregister()
        if system.contains(keyCode) { return .system }
        if taken.contains(keyCode) { return .taken }
        registered = (keyCode, mods)
        press = pressed
        return nil
    }
    func unregister() { registered = nil; press = nil }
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
        #expect(!q.isActive && keys.registered == nil) // nothing is taken before start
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

    @Test func thePanelStaysOnEveryScreen() {
        for area in [NSRect(x: 0, y: 0, width: 1512, height: 944), NSRect(x: -1024, y: 200, width: 1024, height: 640), NSRect(x: 0, y: 0, width: 600, height: 500)] {
            #expect(area.contains(QuickPanel.frame(in: area)), "\(area)")
        }
    }
}
#endif

@Suite("Telegram token")
struct TelegramTokenTests {
    // Made up: right in shape, of no bot.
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
