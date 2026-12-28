#if os(macOS)
import AcornKit
import AppKit
import SwiftUI
import Testing
@testable import AcornUI

@MainActor
@Suite("Number keys of what is in front", .serialized)
struct NumberKeyTests {
    @MainActor private final class Picks {
        var rows: [String] = []
        var tabs: [String] = []
        let hints = NumberKeyHints()

        func menu(_ rows: [String] = ["a", "b"]) -> some View {
            Color.clear.numberedMenu(hints, rows: NumberedChoices(rows) { self.rows.append($0) }, tabs: NumberedChoices(["x", "y"]) { self.tabs.append($0) })
        }

        var page: some View { Color.clear.numberedTabs(hints, ["notes", "transcript"]) { self.tabs.append($0) } }
    }

    private func window(_ id: String = "main", _ view: some View = Color.clear) async -> NSWindow {
        let w = NSWindow(contentRect: .init(x: 0, y: 0, width: 460, height: 420), styleMask: [.titled], backing: .buffered, defer: true)
        w.isReleasedWhenClosed = false
        w.identifier = .init(id)
        w.contentView = NSHostingView(rootView: view)
        w.layoutIfNeeded()
        await Snapshot.spin(0.2)
        return w
    }

    private func press(_ key: String, _ mods: NSEvent.ModifierFlags, app: AppModel, in window: NSWindow, repeats: Bool = false) throws -> Bool {
        let event = try #require(NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: mods, timestamp: 0, windowNumber: 0, context: nil,
                                                  characters: key, charactersIgnoringModifiers: key, isARepeat: repeats, keyCode: 0))
        return MacShortcuts.handle(event, app: app, in: window)
    }

    @Test func anOpenMenuTakesTheNumbersFromTheBots() async throws {
        let app = await Stage.appWithGroup(), picks = Picks(), w = await window("main", picks.menu())
        app.selection = .inbox
        #expect(try press("2", .command, app: app, in: w))
        #expect(try press("1", .option, app: app, in: w))
        #expect(try press("2", .command, app: app, in: w, repeats: true))
        #expect(try press("9", .command, app: app, in: w), "a number without a row must not open a bot behind the menu")
        #expect(picks.rows == ["b"] && picks.tabs == ["x"] && app.selection == .inbox)
        w.contentView = NSView()
        #expect(try press("1", .command, app: app, in: w))
        #expect(app.currentChat?.id == app.visibleChats[0].id)
    }

    @Test func aPopoverTakesThemWhereverTheKeyboardIs() async throws {
        let app = await Stage.appWithGroup(), picks = Picks(), main = await window(), popover = await window("popover", picks.menu())
        app.selection = .inbox
        main.addChildWindow(popover, ordered: .above)
        defer { main.removeChildWindow(popover) }
        #expect(try press("1", .command, app: app, in: main))
        #expect(try press("2", .command, app: app, in: popover))
        #expect(picks.rows == ["a", "b"] && app.selection == .inbox)
    }

    @Test func tabsOfAPageLeaveTheBotsAndTheTextAlone() async throws {
        let app = await Stage.appWithGroup(), picks = Picks(), w = await window("main", picks.page)
        app.selection = .inbox
        #expect(try press("2", .option, app: app, in: w))
        #expect(try !press("3", .option, app: app, in: w))
        #expect(picks.tabs == ["transcript"])
        #expect(try press("1", .command, app: app, in: w))
        #expect(app.currentChat?.id == app.visibleChats[0].id)
        let field = NSTextView(frame: .init(x: 0, y: 0, width: 100, height: 20))
        w.contentView?.addSubview(field)
        w.makeFirstResponder(field)
        #expect(try !press("1", .option, app: app, in: w), "⌥5 types a bracket on a German keyboard")
        #expect(picks.tabs == ["transcript"])
    }

    @Test func settingsHasNoNumbers() async throws {
        let app = await Stage.appWithGroup(), w = await window("settings")
        app.selection = .inbox
        #expect(try !press("1", .command, app: app, in: w))
        #expect(try !press("1", .option, app: app, in: w))
        MacShortcuts.flagsChanged(.command, app: app, in: w)
        try await Task.sleep(for: .milliseconds(400))
        #expect(!app.showsChatNumbers && app.selection == .inbox)
        MacShortcuts.flagsChanged([], app: app, in: w)
    }

    @Test func aHeldKeyShowsTheNumbersOfWhatItWouldChoose() async throws {
        let app = await Stage.appWithGroup(), picks = Picks(), menu = await window("main", picks.menu()), bare = await window()
        MacShortcuts.flagsChanged(.command, app: app, in: menu)
        try await until("the rows show their numbers") { picks.hints.shown == .rows }
        #expect(!app.showsChatNumbers)
        #expect(picks.hints.row(0) == "⌘1" && picks.hints.row(9) == nil && picks.hints.tab(0) == nil)
        MacShortcuts.flagsChanged(.option, app: app, in: menu)
        #expect(picks.hints.shown == nil)
        try await until("the tabs show their numbers") { picks.hints.shown == .tabs }
        MacShortcuts.flagsChanged([], app: app, in: menu)
        #expect(picks.hints.shown == nil)
        MacShortcuts.flagsChanged(.command, app: app, in: bare)
        try await until("the bots show their numbers") { app.showsChatNumbers }
        MacShortcuts.flagsChanged([], app: app, in: bare)
        #expect(!app.showsChatNumbers)
    }

    @Test func theBrainPickerChoosesFromTheProviderItShows() async throws {
        let app = await Stage.appWithGroup(), store = try #require(app.store)
        let source = try #require((store.brains.agents.map { (BrainKind.acp, $0.id, $0.models) } + store.brains.providers.map { (.api, $0.id, $0.models) })
            .enumerated().last { $0.offset < 8 && !$0.element.2.isEmpty })
        var chosen: Brain?
        let picker = BrainPicker(current: try #require(store.bots.first).brain) { chosen = $0 }.environment(store).environment(app)
        let w = await window("popover", picker)
        #expect(try press("\(source.offset + 2)", .option, app: app, in: w))
        await Snapshot.spin(0.3)
        #expect(try press("1", .command, app: app, in: w))
        #expect(chosen?.kind == source.element.0 && chosen?.sourceId == source.element.1)
        #expect(source.element.2.contains { $0.id == chosen?.model })
    }
}
#endif
