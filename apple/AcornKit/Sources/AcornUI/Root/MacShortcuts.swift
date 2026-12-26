#if os(macOS)
import AppKit

/// Runs the app's own shortcuts straight from the key press.
///
/// SwiftUI refreshes menu items lazily (seen on macOS 26: until the menu bar
/// was opened, the Bot menu stayed disabled after a bot was selected and a
/// new bot was missing from Go). A shortcut that goes through a stale menu
/// item does nothing. So the main window handles these keys itself, from the
/// live app model; the menu items stay for discovery and for the mouse.
@MainActor
public enum MacShortcuts {
    private static var monitor: Any?
    private static var typeAheadStarted = Date.distantPast

    private static var numbersTimer: Task<Void, Never>?

    public static func install(app: AppModel) {
        guard monitor == nil else { return }
        monitor = NSEvent.addLocalMonitorForEvents(matching: [.keyDown, .flagsChanged]) { event in
            MainActor.assumeIsolated {
                if event.type == .flagsChanged { flagsChanged(event.modifierFlags, app: app); return false }
                return handle(event, app: app)
            } ? nil : event
        }
        // ⌘⇥ to another app: the release of ⌘ goes there.
        NotificationCenter.default.addObserver(forName: NSApplication.didResignActiveNotification, object: nil, queue: .main) { _ in
            MainActor.assumeIsolated { flagsChanged([], app: app) }
        }
    }

    /// ⌘ alone is held: the order of the list stands still at once, and a
    /// moment later the rows show their numbers.
    public static func flagsChanged(_ flags: NSEvent.ModifierFlags, app: AppModel) {
        let mods = flags.intersection([.command, .shift, .option, .control])
        numbersTimer?.cancel()
        guard mods == .command, app.store != nil, !app.isOnboarding, !app.isLocked else { app.commandKey(isDown: false); return }
        app.commandKey(isDown: true)
        numbersTimer = Task {
            try? await Task.sleep(for: .milliseconds(250))
            if !Task.isCancelled { app.showsChatNumbers = true }
        }
    }

    /// True when the key was one of ours and has been handled.
    @discardableResult
    public static func handle(_ event: NSEvent, app: AppModel, in keyWindow: NSWindow? = NSApp.keyWindow) -> Bool {
        guard app.store != nil, !app.isOnboarding, !app.isLocked, let window = keyWindow else { return false }
        let mods = event.modifierFlags.intersection([.command, .shift, .option, .control])
        let combo = combo(keyCode: event.keyCode, characters: event.charactersIgnoringModifiers, flags: mods)
        // Also in a sheet and in Settings: ⌘Z takes back what the toast
        // offers, unless the text being typed has something to undo.
        if combo == KeyCombo("z", .command), app.undo?.run != nil, (window.firstResponder as? NSTextView)?.undoManager?.canUndo != true {
            app.runUndo()
            return true
        }
        // The text size also in Settings and in a page's window. Not over a
        // sheet: the window is drawn again, and what was typed there would go.
        if window.sheetParent == nil, window.attachedSheet == nil, let combo, let action = AppAction.matching(combo),
           [.textLarger, .textSmaller, .textNormal].contains(action) {
            return (ChatWindow.model(for: window) ?? app).perform(action)
        }
        // Only in the main window and in a chat's own window; a sheet or the
        // Settings window keeps its keys.
        guard window.sheetParent == nil, window.attachedSheet == nil else { return false }
        let own = ChatWindow.model(for: window)
        guard own != nil || window.identifier?.rawValue.hasPrefix("main") == true else { return false }
        let model = own ?? app
        if sendsMessage(event, window: window, app: model) || escapes(event, mods: mods, window: window, app: model) { return true }
        if typeAhead(event, mods: mods, window: window, app: model) { return true }
        guard let combo else { return false }
        if combo.mods == .command, combo.key.count == 1, let i = Int(combo.key), i > 0 {
            let chats = app.visibleChats
            guard chats.indices.contains(i - 1) else { return false }
            app.open(chat: chats[i - 1].id)
            if own != nil { app.showMainWindow?() }
            return true
        }
        // ⌘C and the like: the numbers are not what the reader wants.
        numbersTimer?.cancel()
        app.showsChatNumbers = false
        guard let action = AppAction.matching(combo) else { return false }
        return model.perform(action)
    }

    /// The key press as a combination, or nil when it is plain typing.
    static func combo(keyCode: UInt16, characters: String?, flags: NSEvent.ModifierFlags) -> KeyCombo? {
        var mods: KeyCombo.Mods = []
        if flags.contains(.command) { mods.insert(.command) }
        if flags.contains(.shift) { mods.insert(.shift) }
        if flags.contains(.option) { mods.insert(.option) }
        if flags.contains(.control) { mods.insert(.control) }
        guard mods.contains(.command) || mods.contains(.control) else { return nil }
        switch keyCode {
        case 126: return KeyCombo("up", mods)
        case 125: return KeyCombo("down", mods)
        case 123: return KeyCombo("left", mods)
        case 124: return KeyCombo("right", mods)
        case 48: return KeyCombo("tab", mods)
        case 36, 76: return KeyCombo("return", mods)   // return and the keypad's enter
        case 51: return KeyCombo("delete", mods)
        case 49: return KeyCombo("space", mods)
        default:
            guard let key = characters?.lowercased(), !key.isEmpty else { return nil }
            return KeyCombo(key, mods)
        }
    }
}

extension MacShortcuts {
    /// With "⌘Return sends" the key belongs to the message while one is
    /// being written, also when an approval card in the thread has a button
    /// with the same key: a message must never allow something.
    static func sendsMessage(_ event: NSEvent, window: NSWindow, app: AppModel) -> Bool {
        let mods = event.modifierFlags.intersection([.command, .shift, .option, .control])
        guard SendKey.stored == .commandReturn, event.keyCode == 36 || event.keyCode == 76,
              mods == .command || mods == [.command, .option],
              app.composerHasDraft?() == true else { return false }
        guard let field = window.firstResponder as? ComposerNSTextView else { return app.composerSendFromComment?() ?? false }
        guard !field.hasMarkedText() else { return false }
        field.keyDown(with: event)
        return true
    }

    /// Esc with the keyboard somewhere else in the window (on the sidebar, on
    /// a message): the same as in the message field.
    static func escapes(_ event: NSEvent, mods: NSEvent.ModifierFlags, window: NSWindow, app: AppModel) -> Bool {
        guard event.keyCode == 53, mods.isEmpty, app.currentChat != nil, !app.showsCommandPalette,
              (window.firstResponder as? NSText)?.isEditable != true, app.botSettings == nil else { return false }
        return app.composerEscape?() ?? false
    }

    /// A letter typed while a thread is open but the message field does not
    /// have the keyboard (after a click in the sidebar, or after a sheet
    /// closed) starts a message, as in a chat app. Without this the key is lost.
    static func typeAhead(_ event: NSEvent, mods: NSEvent.ModifierFlags, window: NSWindow, app: AppModel) -> Bool {
        guard mods.subtracting(.shift).isEmpty, app.currentChat != nil, !app.showsCommandPalette,
              // A message whose text was clicked has the keyboard, but takes no letters.
              (window.firstResponder as? NSText)?.isEditable != true,
              let chars = event.characters, chars.count == 1, let scalar = chars.unicodeScalars.first,
              !CharacterSet.controlCharacters.contains(scalar), !CharacterSet.newlines.contains(scalar),
              !(0xF700...0xF8FF).contains(scalar.value)   // arrows and function keys
        else { return false }
        // A space on its own belongs to the list or button that has the keyboard.
        // Right after a letter it is part of the message: the field takes a moment to get the keyboard.
        let started = Date().timeIntervalSince(typeAheadStarted) < 1
        if chars == " " && !started { return false }
        typeAheadStarted = Date()
        app.composerTypeAhead += chars
        app.composerFocusToken += 1
        return true
    }
}
#endif
