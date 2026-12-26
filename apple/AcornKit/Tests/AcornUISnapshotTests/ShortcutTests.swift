import Testing
@testable import AcornUI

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
