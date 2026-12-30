#if os(macOS)
import AcornKit
import AppKit
import Testing
@testable import AcornUI

@MainActor
@Suite("Keys of the Mac app", .serialized)
struct KeyRouterTests {
    private final class Window: NSWindow {
        var above: NSWindow?
        override var attachedSheet: NSWindow? { above }
    }

    private func window(_ id: String = "main") -> Window {
        let w = Window(contentRect: .init(x: 0, y: 0, width: 200, height: 200), styleMask: [.titled], backing: .buffered, defer: true)
        w.isReleasedWhenClosed = false
        w.identifier = .init(id)
        return w
    }

    private func press(_ key: String, _ mods: NSEvent.ModifierFlags = [], code: UInt16 = 0, app: AppModel, in window: NSWindow) throws -> Bool {
        let event = try #require(NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: mods, timestamp: 0, windowNumber: 0, context: nil,
                                                  characters: key, charactersIgnoringModifiers: key, isARepeat: false, keyCode: code))
        return MacShortcuts.handle(event, app: app, in: window)
    }

    @Test(arguments: [SidebarItem.bot("bot_pip"), .group("g1")])
    func aLetterStartsAMessage(in chat: SidebarItem) async throws {
        let app = await Stage.appWithGroup()
        app.selection = chat
        let focus = app.composerFocusToken
        #expect(try press("h", app: app, in: window()))
        #expect(app.composerTypeAhead == "h" && app.composerFocusToken == focus + 1)
    }

    @Test func aLetterBelongsToThePageTheFieldOrThePalette() async throws {
        let app = await Stage.appWithGroup()
        app.selection = .inbox
        #expect(try !press("h", app: app, in: window()))
        app.selection = .group("g1")
        app.showsCommandPalette = true
        #expect(try !press("h", app: app, in: window()))
        app.showsCommandPalette = false
        let typing = window(), field = NSTextView(frame: .init(x: 0, y: 0, width: 100, height: 20))
        typing.contentView?.addSubview(field)
        typing.makeFirstResponder(field)
        #expect(try !press("h", app: app, in: typing))
        #expect(app.composerTypeAhead.isEmpty)
    }

    @Test func escStopsAlsoFromTheSidebar() async throws {
        let app = await Stage.appWithGroup()
        var stops = 0
        app.composerEscape = { stops += 1; return true }
        #expect(try press("\u{1b}", code: 53, app: app, in: window()))
        app.selection = .inbox
        #expect(try !press("\u{1b}", code: 53, app: app, in: window()))
        #expect(stops == 1)
    }

    @Test func escClosesTheFloatingSidebar() async throws {
        let app = await Stage.appWithGroup()
        app.selection = .inbox
        app.floatsSidebar = true
        #expect(try press("\u{1b}", code: 53, app: app, in: window()))
        #expect(!app.floatsSidebar)
        #expect(try !press("\u{1b}", code: 53, app: app, in: window()))
    }

    @Test func numbersOpenTheChatInTheMainWindow() async throws {
        let app = await Stage.appWithGroup()
        app.selection = .inbox
        var forward = 0
        app.showMainWindow = { forward += 1 }
        let own = window("chat"), model = AppModel(window: "bot_scout", of: app)
        ChatWindow.register(own, model)
        #expect(try press("2", .command, app: app, in: own))
        #expect(app.currentChat?.id == app.visibleChats[1].id && forward == 1)
        #expect(model.currentChat?.id == "bot_scout")
        #expect(try !press("9", .command, app: app, in: window()))
    }

    @Test func aSheetAndSettingsKeepTheirKeys() async throws {
        let app = await Stage.appWithGroup()
        let covered = window()
        covered.above = window("sheet")
        #expect(try !press("l", .command, app: app, in: covered))
        #expect(try !press("h", app: app, in: covered))
        #expect(try !press("=", .command, app: app, in: covered), "a new text size draws the window again, and the words typed in the sheet are gone")
        #expect(try !press("l", .command, app: app, in: window("settings")))
        let focus = app.composerFocusToken
        #expect(try press("l", .command, app: app, in: window()))
        #expect(app.composerFocusToken == focus + 1)
    }

    @Test func undoBelongsToTheTextFirst() async throws {
        let app = await Stage.appWithGroup()
        let typing = window(), field = NSTextView(frame: .init(x: 0, y: 0, width: 100, height: 20))
        field.allowsUndo = true
        typing.contentView?.addSubview(field)
        typing.makeFirstResponder(field)
        field.insertText("a word", replacementRange: NSRange(location: 0, length: 0))
        try #require(field.undoManager?.canUndo == true)
        app.offerUndo("Deleted Ada") {}
        #expect(try !press("z", .command, app: app, in: typing))
        #expect(app.undo != nil)
        #expect(try press("z", .command, app: app, in: window()))
        #expect(app.undo == nil)
    }
}
#endif
