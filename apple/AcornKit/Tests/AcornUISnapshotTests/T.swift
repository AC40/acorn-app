import SwiftUI
import Testing
@testable import AcornUI

@MainActor
@Suite("Design system")
struct DesignSnapshots {
    @Test func blobs() async {
        let palettes = AcornColor.blobPalettes
        let moods: [BlobMood] = [.idle, .thinking, .waiting, .speaking, .sleeping, .error]
        await Snapshot.record("blob-grid", size: CGSize(width: 720, height: 560)) {
            VStack(spacing: 18) {
                ForEach(0..<3, id: \.self) { row in
                    HStack(spacing: 18) {
                        ForEach(0..<6, id: \.self) { col in
                            let i = row * 6 + col
                            VStack(spacing: 6) {
                                BlobView(avatar: Avatar(colors: palettes[i % palettes.count], seed: i * 7919 + 3), mood: moods[col], audioLevel: 0.6, animated: false)
                                    .frame(width: 96, height: 96)
                                Text("\(moods[col])").font(.caption).foregroundStyle(AcornColor.inkSecondary)
                            }
                        }
                    }
                }
                HStack(spacing: 14) {
                    ForEach(0..<9, id: \.self) { i in
                        BlobView(avatar: Avatar(colors: palettes[i], seed: i * 31), animated: false).frame(width: 28, height: 28)
                    }
                }
            }
            .padding(24)
        }
    }

    @Test func mark() async {
        await Snapshot.record("mark", size: CGSize(width: 680, height: 300)) {
            HStack(spacing: 30) {
                AcornAppIcon(style: .iOS).frame(width: 180, height: 180).clipShape(RoundedRectangle(cornerRadius: 40, style: .continuous))
                AcornAppIcon(style: .macOS).frame(width: 200, height: 200)
                VStack(spacing: 14) {
                    AcornMark().frame(width: 110, height: 110)
                    HStack(spacing: 14) {
                        AcornMark(showsFace: false).frame(width: 72, height: 72)
                        AcornMark().frame(width: 40, height: 40)
                        AcornMark().frame(width: 22, height: 22)
                    }
                    #if os(macOS)
                    HStack(spacing: 14) {
                        Image(nsImage: AcornGlyph.plain)
                        Image(nsImage: AcornGlyph.waiting)
                        Image(nsImage: AcornGlyph.plain).resizable().frame(width: 54, height: 54)
                        Image(nsImage: AcornGlyph.waiting).resizable().frame(width: 54, height: 54)
                    }
                    .foregroundStyle(AcornColor.ink)
                    #endif
                }
            }
        }
    }

    /// Writes the app icon PNGs (copied into Apps/Shared/Assets.xcassets/AppIcon.appiconset).
    @Test func appIcons() throws {
        let dir = Snapshot.outputDir.appendingPathComponent("icons")
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        if let png = Snapshot.renderPure(AcornAppIcon(style: .iOS), size: CGSize(width: 1024, height: 1024), scale: 1) {
            try png.write(to: dir.appendingPathComponent("icon-ios-1024.png"))
        }
        for px in [16, 32, 64, 128, 256, 512, 1024] {
            if let png = Snapshot.renderPure(AcornAppIcon(style: .macOS), size: CGSize(width: px, height: px), scale: 1) {
                try png.write(to: dir.appendingPathComponent("icon-mac-\(px).png"))
            }
        }
    }
}

@Suite("Thread display settings")
struct ThreadDisplayTests {
    @Test func storedTextKeepsEveryChoice() {
        var d = ThreadDisplay()
        #expect(ThreadDisplay(rawValue: d.rawValue) == d)
        d.toolCalls = .hidden
        d.showsThinking = false
        d.summaryModel = false
        d.summaryTokens = false
        #expect(ThreadDisplay(rawValue: d.rawValue) == d)
        // Text from another version: unknown parts are skipped, missing parts keep their default.
        #expect(ThreadDisplay(rawValue: "tools=line;later=1")?.toolCalls == .line)
        #expect(ThreadDisplay(rawValue: "tools=line")?.summaryTime == true)
        #expect(ThreadDisplay(rawValue: "")! == ThreadDisplay())
    }

    @MainActor @Test func summaryLineHasOnlyTheChosenParts() {
        let turn = TurnSummaryData(durationMs: 13_000, toolCalls: 3, brain: .acp("claude-acp"), usage: TokenUsage(inputTokens: 500, outputTokens: 155))
        var d = ThreadDisplay()
        #expect(TurnSummaryView.parts(turn, display: d) { _ in "Sonnet 5.5" } == ["13s", "3 tools", "Sonnet 5.5", "655 tokens"])
        d.summaryTools = false
        d.summaryTokens = false
        #expect(TurnSummaryView.parts(turn, display: d) { _ in "Sonnet 5.5" } == ["13s", "Sonnet 5.5"])
        d.summaryTime = false
        d.summaryModel = false
        #expect(TurnSummaryView.parts(turn, display: d) { _ in "Sonnet 5.5" }.isEmpty)
        #expect(!d.showsSummary)
    }

    @MainActor @Test func handoffLabelShowsOptionChangeWithinSameModel() {
        let options = [
            ModelOption(id: "thought_level", name: "Thinking", values: ["low", "medium", "high"], default: "medium"),
            ModelOption(id: "speed", name: "Fast Mode", values: ["false", "true"], default: "false"),
        ]
        let sources: (Brain) -> String = { $0.agentId == "codex-acp" ? "Codex" : "Antigravity" }
        let models: (Brain) -> String? = {
            switch $0.model {
            case "gemini-4-neon": "Gemini Neon"
            case "gemini-4-carbon": "Gemini Carbon"
            default: nil
            }
        }

        // Same model, option changed explicitly.
        let optSwitch = HandoffData(
            fromBrain: .acp("antigravity-acp", model: "gemini-4-neon", options: ["thought_level": "medium"]),
            toBrain: .acp("antigravity-acp", model: "gemini-4-neon", options: ["thought_level": "high"]),
            mode: .native
        )
        #expect(
            HandoffDivider.label(optSwitch, sourceName: sources, modelName: models, modelOptions: options)
                == "Gemini Neon · Thinking: Medium → High"
        )

        // Same model, from default (nil options) to explicit option.
        let fromDefault = HandoffData(
            fromBrain: .acp("antigravity-acp", model: "gemini-4-neon"),
            toBrain: .acp("antigravity-acp", model: "gemini-4-neon", options: ["thought_level": "high"]),
            mode: .native
        )
        #expect(
            HandoffDivider.label(fromDefault, sourceName: sources, modelName: models, modelOptions: options)
                == "Gemini Neon · Thinking: Medium → High"
        )

        // Same model, non-native mode keeps carried-over detail.
        let optSummary = HandoffData(
            fromBrain: .acp("antigravity-acp", model: "gemini-4-neon", options: ["thought_level": "medium"]),
            toBrain: .acp("antigravity-acp", model: "gemini-4-neon", options: ["thought_level": "high"]),
            mode: .summary
        )
        #expect(
            HandoffDivider.label(optSummary, sourceName: sources, modelName: models, modelOptions: options)
                == "Gemini Neon · Thinking: Medium → High · context carried over"
        )

        // Different model, same source.
        let modelSwitch = HandoffData(
            fromBrain: .acp("antigravity-acp", model: "gemini-4-carbon"),
            toBrain: .acp("antigravity-acp", model: "gemini-4-neon"),
            mode: .native
        )
        #expect(
            HandoffDivider.label(modelSwitch, sourceName: sources, modelName: models, modelOptions: options)
                == "Switched from Gemini Carbon to Gemini Neon · same session"
        )

        // Different source.
        let sourceSwitch = HandoffData(
            fromBrain: .acp("codex-acp", model: "gpt-5"),
            toBrain: .acp("antigravity-acp", model: "gemini-4-neon"),
            mode: .summary
        )
        #expect(
            HandoffDivider.label(sourceSwitch, sourceName: sources, modelName: models, modelOptions: options)
                == "Switched from Codex to Antigravity · context carried over"
        )
    }
}

@Suite("Keyboard shortcuts")
struct ShortcutTests {
    @Test func everyKeyBelongsToOneAction() {
        var seen: [KeyCombo: AppAction] = [:]
        for action in AppAction.allCases {
            for combo in [action.defaultCombo] + action.alternates {
                #expect(seen[combo] == nil, "\(combo.display) is used by \(seen[combo]?.rawValue ?? "") and \(action.rawValue)")
                seen[combo] = action
                // A shortcut must not be plain typing, and ⌘1–9 open bots.
                #expect(combo.mods.contains(.command) || combo.mods.contains(.control))
                #expect(!(combo.mods == .command && (1...9).contains(Int(combo.key) ?? 0)))
            }
            #expect(CustomShortcuts.problem(with: action.defaultCombo) == nil, "\(action.rawValue)")
        }
        // Keys the system or a text field owns.
        for taken in CustomShortcuts.reserved {
            #expect(CustomShortcuts().matching(taken) == nil, "\(taken.display) belongs to the system")
        }
    }

    @Test func keysAreWrittenAsInMenus() {
        #expect(AppAction.inbox.defaultCombo.display == "⇧⌘I")
        #expect(AppAction.botSettings.defaultCombo.display == "⌥⌘,")
        #expect(AppAction.nextBot.defaultCombo.display == "⌥⌘↓")
        #expect(AppAction.moreEffort.defaultCombo.display == "⌥⌘+")
        #expect(KeyCombo("tab", [.control, .shift]).display == "⌃⇧⇥")
        #expect(AppAction.approve.defaultCombo.display == "⌘↩")
        #expect(AppAction.deny.defaultCombo.display == "⌘⌫")
        #expect(AppAction.sidebar.defaultCombo.display == "⌃⌘S")
    }

    @Test func aKeyPressFindsItsAction() {
        let keys = CustomShortcuts()
        #expect(keys.matching(KeyCombo("k", .command)) == .palette)
        #expect(keys.matching(KeyCombo("tab", .control)) == .nextBot)
        #expect(keys.matching(KeyCombo("+", [.command, .option])) == .moreEffort)
        #expect(keys.matching(KeyCombo("/", [.command, .shift])) == .shortcuts)
        #expect(keys.matching(KeyCombo("y", .command)) == nil)
        #expect(keys.matching(KeyCombo(",", .command)) == .settings)
        #expect(keys.matching(KeyCombo("s", [.command, .control])) == .sidebar)
    }

    @Test func approvalKeysStayWithTheCard() {
        // The key handler lets them through to the card's buttons.
        for action in AppAction.allCases {
            #expect(action.isApprovalKey == [.approve, .allowAlways, .deny, .denyWithNote].contains(action))
        }
    }

    @Test func theUserCanChangeAKey() {
        var keys = CustomShortcuts()
        #expect(keys.set(KeyCombo("y", .command), for: .palette) == nil)
        #expect(keys.combo(for: .palette) == KeyCombo("y", .command))
        #expect(keys.matching(KeyCombo("y", .command)) == .palette)
        #expect(keys.matching(KeyCombo("k", .command)) == nil)
        // Taking a key that another action has leaves that action without a key.
        #expect(keys.set(KeyCombo("r", .command), for: .inbox) == .reconnect)
        #expect(keys.combo(for: .reconnect) == nil)
        #expect(keys.matching(KeyCombo("r", .command)) == .inbox)
        // A new key drops the extra keys of the default one.
        keys.set(KeyCombo("j", [.command, .option]), for: .nextBot)
        #expect(keys.matching(KeyCombo("tab", .control)) == nil)
        // Back to the default: nothing is saved for it.
        keys.reset(.palette)
        #expect(!keys.isCustom(.palette))
        #expect(keys.combo(for: .palette) == KeyCombo("k", .command))
        // Removing a key.
        keys.set(nil, for: .theme)
        #expect(keys.combo(for: .theme) == nil)
        #expect(keys.isCustom(.theme))
    }

    @Test func customKeysSurviveSaving() {
        var keys = CustomShortcuts()
        keys.set(KeyCombo("j", [.command, .shift]), for: .files)
        keys.set(nil, for: .stop)
        let back = CustomShortcuts(rawValue: keys.rawValue)
        #expect(back == keys)
        #expect(back?.combo(for: .stop) == nil)
        #expect(CustomShortcuts(rawValue: "not json")?.isEmpty == true)
    }

    @Test func badKeysAreRefused() {
        #expect(CustomShortcuts.problem(with: KeyCombo("j", [])) != nil)
        #expect(CustomShortcuts.problem(with: KeyCombo("j", .shift)) != nil)
        #expect(CustomShortcuts.problem(with: KeyCombo("3", .command)) != nil)
        #expect(CustomShortcuts.problem(with: KeyCombo("q", .command)) != nil)
        #expect(CustomShortcuts.problem(with: KeyCombo("3", [.command, .shift])) == nil)
        #expect(CustomShortcuts.problem(with: KeyCombo("j", .control)) == nil)
    }

    @Test func nextAndPreviousBotGoRound() {
        let ids = ["a", "b", "c"]
        #expect(AppModel.neighbour(of: "a", in: ids, by: 1) == "b")
        #expect(AppModel.neighbour(of: "c", in: ids, by: 1) == "a")
        #expect(AppModel.neighbour(of: "a", in: ids, by: -1) == "c")
        #expect(AppModel.neighbour(of: nil, in: ids, by: 1) == "a")
        #expect(AppModel.neighbour(of: nil, in: ids, by: -1) == "c")
        #expect(AppModel.neighbour(of: "a", in: ["a"], by: 1) == nil)
        #expect(AppModel.neighbour(of: nil, in: [], by: 1) == nil)
    }

    @Test func nextBotThatNeedsYou() {
        let order = ["a", "b", "c", "d"]
        #expect(AppModel.nextNeedy(after: "b", order: order, needy: ["a", "d"]) == "d")
        #expect(AppModel.nextNeedy(after: "d", order: order, needy: ["a", "d"]) == "a")
        #expect(AppModel.nextNeedy(after: "a", order: order, needy: ["a"]) == nil)
        #expect(AppModel.nextNeedy(after: nil, order: order, needy: ["c"]) == "c")
        #expect(AppModel.nextNeedy(after: "b", order: order, needy: []) == nil)
    }

    @MainActor @Test func actionsRunOnTheAppModel() async {
        let app = await Stage.app()
        app.selection = .inbox
        #expect(!app.canPerform(.brain))
        #expect(!app.perform(.copyAnswer))
        #expect(app.perform(.connections))
        // They are in Settings, not a page of the main window.
        #expect(app.selection == .inbox && app.settingsTarget == .init(.connections))
        #expect(app.perform(.nextBot))
        let first = app.store!.bots.first!.id
        #expect(app.selection == .bot(first))
        #expect(app.perform(.previousBot))
        #expect(app.selection == .bot(app.store!.bots.last!.id))
        #if os(macOS)
        let shown = app.showsInspector
        #expect(app.perform(.details))
        #expect(app.showsInspector == !shown)
        #expect(app.perform(.shortcuts))
        #expect(app.showsShortcuts)
        #else
        // Without the wide iPad's columns the details are a page of their own;
        // iPadOS shows the shortcuts itself (hold ⌘).
        let token = app.infoToken
        #expect(app.perform(.details) && app.infoToken == token + 1)
        #expect(!app.perform(.shortcuts))
        #endif
    }
}

@Suite("Themes", .serialized)
struct ThemeTests {
    /// A colour of the palette as RGBA in a light or dark window.
    @MainActor static func rgba(_ color: Color, dark: Bool = false) -> [Int] {
        #if os(macOS)
        var out: [Int] = []
        NSAppearance(named: dark ? .darkAqua : .aqua)!.performAsCurrentDrawingAppearance {
            let c = NSColor(color).usingColorSpace(.sRGB)!
            out = [c.redComponent, c.greenComponent, c.blueComponent, c.alphaComponent].map { Int(($0 * 255).rounded()) }
        }
        return out
        #else
        let c = UIColor(color).resolvedColor(with: UITraitCollection(userInterfaceStyle: dark ? .dark : .light))
        var r: CGFloat = 0, g: CGFloat = 0, b: CGFloat = 0, a: CGFloat = 0
        c.getRed(&r, green: &g, blue: &b, alpha: &a)
        return [r, g, b, a].map { Int(($0 * 255).rounded()) }
        #endif
    }

    @MainActor @Test func thePaletteFollowsTheTheme() {
        defer { AcornTheme.current = .acorn }
        AcornTheme.current = .acorn
        #expect(Self.rgba(AcornColor.canvas) == [0xFA, 0xF7, 0xF2, 255])
        #expect(Self.rgba(AcornColor.accent, dark: true) == [0xE0, 0x96, 0x5A, 255])
        AcornTheme.current = .quiet
        #expect(Self.rgba(AcornColor.canvas) == [0xFB, 0xFB, 0xFA, 255])
        #expect(Self.rgba(AcornColor.accent) == [0x3A, 0x3A, 0x38, 255])
        #expect(Self.rgba(AcornColor.ink, dark: true) == [0xED, 0xED, 0xEC, 255])
        AcornTheme.current = .glass
        #expect(Self.rgba(AcornColor.ink) == [0x1C, 0x1E, 0x22, 255])
        #if os(macOS)
        // See-through on the Mac only, where the window is a material.
        #expect(Self.rgba(AcornColor.canvas)[3] < 255)
        #endif
        // What covers scrolling text stays close to opaque in every theme.
        #expect(Self.rgba(AcornColor.raised)[3] >= 235)
    }

    /// Text must stay readable in every theme: ink on the page and on a card,
    /// and the text on an accent button.
    @MainActor @Test func contrastHoldsInEveryTheme() {
        defer { AcornTheme.current = .acorn }
        for theme in AcornTheme.allCases {
            AcornTheme.current = theme
            for dark in [false, true] {
                let page = Self.over(Self.rgba(AcornColor.canvas, dark: dark), dark ? [27, 29, 34] : [233, 236, 241])
                let card = Self.over(Self.rgba(AcornColor.surface, dark: dark), page)
                let name = "\(theme.rawValue) \(dark ? "dark" : "light")"
                #expect(Self.contrast(Self.rgba(AcornColor.ink, dark: dark), page) >= 7, "ink on page, \(name)")
                #expect(Self.contrast(Self.rgba(AcornColor.ink, dark: dark), card) >= 7, "ink on card, \(name)")
                #expect(Self.contrast(Self.rgba(AcornColor.inkSecondary, dark: dark), page) >= 4.5, "secondary on page, \(name)")
                #expect(Self.contrast(Self.rgba(AcornColor.inkTertiary, dark: dark), page) >= 2.6, "tertiary on page, \(name)")
                if theme != .glass {   // the Glass accent is the reader's own system colour
                    // Acorn's caramel with white text stands at 4.4; button text is semibold.
                    #expect(Self.contrast(Self.rgba(AcornColor.onAccent, dark: dark), Self.rgba(AcornColor.accent, dark: dark)) >= 4.3, "text on accent, \(name)")
                    #expect(Self.contrast(Self.rgba(AcornColor.accent, dark: dark), page) >= 3, "accent on page, \(name)")
                }
            }
        }
    }

    /// `top` (RGBA) laid over an opaque `base`.
    static func over(_ top: [Int], _ base: [Int]) -> [Int] {
        let a = Double(top[3]) / 255
        return (0..<3).map { Int((Double(top[$0]) * a + Double(base[$0]) * (1 - a)).rounded()) }
    }

    /// WCAG contrast ratio of two opaque colours.
    static func contrast(_ a: [Int], _ b: [Int]) -> Double {
        func lum(_ c: [Int]) -> Double {
            let v = c.prefix(3).map { x -> Double in
                let s = Double(x) / 255
                return s <= 0.03928 ? s / 12.92 : pow((s + 0.055) / 1.055, 2.4)
            }
            return 0.2126 * v[0] + 0.7152 * v[1] + 0.0722 * v[2]
        }
        let (x, y) = (lum(a), lum(b))
        return (max(x, y) + 0.05) / (min(x, y) + 0.05)
    }

    #if os(macOS)
    /// A window that is already open takes a new theme: the same hosting view
    /// draws other colours after the setting changes.
    @MainActor @Test func anOpenWindowTakesANewTheme() async {
        let before = UserDefaults.standard.string(forKey: AcornTheme.key)
        defer {
            UserDefaults.standard.set(before, forKey: AcornTheme.key)
            AcornTheme.current = .acorn
        }
        let size = CGSize(width: 120, height: 80)
        let host = NSHostingView(rootView: AcornColor.canvas.frame(width: size.width, height: size.height).acornThemed())
        host.frame = CGRect(origin: .zero, size: size)
        let window = NSWindow(contentRect: host.frame, styleMask: [.borderless], backing: .buffered, defer: false)
        window.appearance = NSAppearance(named: .aqua)
        window.contentView = host
        func pixel() async -> [Int] {
            await Snapshot.spin(0.3)
            host.layoutSubtreeIfNeeded()
            let rep = host.bitmapImageRepForCachingDisplay(in: host.bounds)!
            host.cacheDisplay(in: host.bounds, to: rep)
            let c = rep.colorAt(x: 20, y: 20)!.usingColorSpace(.sRGB)!
            return [c.redComponent, c.greenComponent, c.blueComponent].map { Int(($0 * 255).rounded()) }
        }
        // The setting is one for the whole process, and the suite "Screens"
        // changes it too while this one waits: then the reading is repeated.
        func read(_ theme: AcornTheme, blue: Int) async -> [Int] {
            var seen: [Int] = []
            for _ in 0..<40 {
                UserDefaults.standard.set(theme.rawValue, forKey: AcornTheme.key)
                seen = await pixel()
                if abs(seen[2] - blue) <= 4 { break }
            }
            return seen
        }
        let acorn = await read(.acorn, blue: 0xF2)
        let quiet = await read(.quiet, blue: 0xFA)
        #expect(acorn != quiet)
        #expect(abs(quiet[0] - 0xFB) <= 4 && abs(quiet[2] - 0xFA) <= 4, "Quiet canvas, got \(quiet)")
        #expect(abs(acorn[2] - 0xF2) <= 4, "Acorn canvas, got \(acorn)")
    }
    #endif
}
