import SwiftUI

/// A key with its modifier keys, independent of AppKit so that the list of
/// shortcuts can be checked in tests.
public struct KeyCombo: Hashable, Sendable, Codable {
    public struct Mods: OptionSet, Hashable, Sendable, Codable {
        public let rawValue: Int
        public init(rawValue: Int) { self.rawValue = rawValue }
        public static let control = Mods(rawValue: 1)
        public static let option = Mods(rawValue: 2)
        public static let shift = Mods(rawValue: 4)
        public static let command = Mods(rawValue: 8)
    }

    /// A character in lower case, or "up", "down", "left", "right", "tab",
    /// "return", "delete", "space".
    public var key: String
    public var mods: Mods

    public init(_ key: String, _ mods: Mods) {
        self.key = key
        self.mods = mods
    }

    /// As the menus write it: ⌃⌥⇧⌘ and the key.
    public var display: String {
        var s = ""
        if mods.contains(.control) { s += "⌃" }
        if mods.contains(.option) { s += "⌥" }
        if mods.contains(.shift) { s += "⇧" }
        if mods.contains(.command) { s += "⌘" }
        switch key {
        case "up": s += "↑"
        case "down": s += "↓"
        case "left": s += "←"
        case "right": s += "→"
        case "tab": s += "⇥"
        case "return": s += "↩"
        case "delete": s += "⌫"
        case "space": s += String(localized: "Space")
        case "=": s += "+"   // the key that carries + on a US keyboard, as in ⌘+ for zoom
        case "-": s += "−"
        default: s += key.uppercased()
        }
        return s
    }

    public var keyEquivalent: KeyEquivalent {
        switch key {
        case "up": .upArrow
        case "down": .downArrow
        case "left": .leftArrow
        case "right": .rightArrow
        case "tab": .tab
        case "return": .return
        case "delete": .delete
        case "space": .space
        default: KeyEquivalent(key.first ?? " ")
        }
    }

    public var keyboardShortcut: KeyboardShortcut {
        KeyboardShortcut(keyEquivalent, modifiers: eventModifiers)
    }

    public var eventModifiers: EventModifiers {
        var m: EventModifiers = []
        if mods.contains(.control) { m.insert(.control) }
        if mods.contains(.option) { m.insert(.option) }
        if mods.contains(.shift) { m.insert(.shift) }
        if mods.contains(.command) { m.insert(.command) }
        return m
    }
}
