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
        NotificationCenter.default.addObserver(forName: NSApplication.didResignActiveNotification, object: nil, queue: .main) { _ in
            MainActor.assumeIsolated { flagsChanged([], app: app) }
        }
    }

    public static func flagsChanged(_ flags: NSEvent.ModifierFlags, app: AppModel, in keyWindow: NSWindow? = NSApp.keyWindow) {
        let mods = flags.intersection([.command, .shift, .option, .control])
        hideNumberHints()
        let isUsable = app.store != nil && !app.isOnboarding && !app.isLocked
        app.commandKey(isDown: isUsable && mods == .command)
        guard isUsable, NumberKeys.kind(of: mods) != nil, let keyWindow else { return }
        numbersTimer = Task { [weak keyWindow] in
            try? await Task.sleep(for: .milliseconds(250))
            guard !Task.isCancelled, let keyWindow, !NumberKeys.showHints(mods, in: keyWindow) else { return }
            if mods == .command, opensChats(keyWindow) { app.showsChatNumbers = true }
        }
    }

    private static func hideNumberHints() {
        numbersTimer?.cancel()
        NumberKeys.hideHints()
    }

    private static func opensChats(_ window: NSWindow) -> Bool {
        guard window.attachedSheet == nil, window.sheetParent == nil else { return false }
        return sequence(first: window, next: \.parent).contains { ChatWindow.model(for: $0) != nil || isMain($0) }
    }

    private static func isMain(_ window: NSWindow) -> Bool { window.identifier?.rawValue.hasPrefix("main") == true }

    @discardableResult
    public static func handle(_ event: NSEvent, app: AppModel, in keyWindow: NSWindow? = NSApp.keyWindow) -> Bool {
        guard app.store != nil, !app.isOnboarding, !app.isLocked, let window = keyWindow else { return false }
        let mods = event.modifierFlags.intersection([.command, .shift, .option, .control])
        let combo = combo(keyCode: event.keyCode, characters: event.charactersIgnoringModifiers, flags: mods)
        if NumberKeys.take(event, mods: mods, in: window) { return true }
        if combo?.isChatNumber != true { hideNumberHints() }
        if combo == KeyCombo("z", .command), app.undo?.run != nil, (window.firstResponder as? NSTextView)?.undoManager?.canUndo != true {
            app.runUndo()
            return true
        }
        if window.sheetParent == nil, window.attachedSheet == nil, let combo, let action = AppAction.matching(combo),
           [.textLarger, .textSmaller, .textNormal].contains(action) {
            return (ChatWindow.model(for: window) ?? app).perform(action)
        }
        guard window.sheetParent == nil, window.attachedSheet == nil else { return false }
        let own = ChatWindow.model(for: window)
        guard own != nil || isMain(window) else { return false }
        let model = own ?? app
        if closesFloatingParts(event, mods: mods, window: window, app: model) { return true }
        if sendsMessage(event, window: window, app: model) || escapes(event, mods: mods, window: window, app: model) { return true }
        if typeAhead(event, mods: mods, window: window, app: model) { return true }
        guard let combo else { return false }
        if combo.isChatNumber, let i = Int(combo.key) {
            let chats = app.visibleChats
            guard chats.indices.contains(i - 1) else { return false }
            app.open(chat: chats[i - 1].id)
            if own != nil { app.showMainWindow?() }
            return true
        }
        app.showsChatNumbers = false
        guard let action = AppAction.matching(combo) else { return false }
        return model.perform(action)
    }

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
        case 36, 76: return KeyCombo("return", mods)
        case 51: return KeyCombo("delete", mods)
        case 49: return KeyCombo("space", mods)
        default:
            guard let key = characters?.lowercased(), !key.isEmpty else { return nil }
            return KeyCombo(key, mods)
        }
    }
}

extension MacShortcuts {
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

    static func closesFloatingParts(_ event: NSEvent, mods: NSEvent.ModifierFlags, window: NSWindow, app: AppModel) -> Bool {
        guard event.keyCode == 53, mods.isEmpty, app.floatsSidebar || app.floatsDetails && !app.hasPanel, !app.showsCommandPalette, app.botSettings == nil,
              (window.firstResponder as? NSTextView)?.hasMarkedText() != true else { return false }
        app.floatsSidebar = false
        app.floatsDetails = false
        return true
    }

    static func escapes(_ event: NSEvent, mods: NSEvent.ModifierFlags, window: NSWindow, app: AppModel) -> Bool {
        guard event.keyCode == 53, mods.isEmpty, app.currentChat != nil, !app.showsCommandPalette,
              (window.firstResponder as? NSText)?.isEditable != true, app.botSettings == nil else { return false }
        return app.composerEscape?() ?? false
    }

    static func typeAhead(_ event: NSEvent, mods: NSEvent.ModifierFlags, window: NSWindow, app: AppModel) -> Bool {
        guard mods.subtracting(.shift).isEmpty, app.currentChat != nil, !app.showsCommandPalette,
              (window.firstResponder as? NSText)?.isEditable != true,
              let chars = event.characters, chars.count == 1, let scalar = chars.unicodeScalars.first,
              !CharacterSet.controlCharacters.contains(scalar), !CharacterSet.newlines.contains(scalar),
              !(0xF700...0xF8FF).contains(scalar.value)
        else { return false }
        let started = Date().timeIntervalSince(typeAheadStarted) < 1
        if chars == " " && !started { return false }
        typeAheadStarted = Date()
        app.composerTypeAhead += chars
        app.composerFocusToken += 1
        return true
    }
}
#endif
