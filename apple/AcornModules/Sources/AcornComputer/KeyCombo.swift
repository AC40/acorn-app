import Foundation

/// One key press with modifiers, parsed from strings like "cmd+shift+t", "enter",
/// "esc", "up", "f5", "ctrl+alt+delete" or "cmd+,". Several presses can be given
/// separated by spaces: "cmd+a cmd+c".
public struct KeyCombo: Sendable, Equatable, CustomStringConvertible {
    public struct Modifiers: OptionSet, Sendable, Hashable {
        public let rawValue: Int
        public init(rawValue: Int) { self.rawValue = rawValue }
        public static let command = Modifiers(rawValue: 1)
        public static let shift = Modifiers(rawValue: 2)
        public static let option = Modifiers(rawValue: 4)
        public static let control = Modifiers(rawValue: 8)
        public static let function = Modifiers(rawValue: 16)
    }

    public enum Special: String, Sendable, CaseIterable {
        case enter, tab, space, delete, forwardDelete, escape
        case up, down, left, right, home, end, pageUp, pageDown
        case f1, f2, f3, f4, f5, f6, f7, f8, f9, f10, f11, f12, f13, f14, f15, f16, f17, f18, f19, f20
        case capsLock, help

        /// macOS virtual key code (Carbon kVK_*).
        public var keyCode: UInt16 {
            switch self {
            case .enter: return 36
            case .tab: return 48
            case .space: return 49
            case .delete: return 51
            case .escape: return 53
            case .forwardDelete: return 117
            case .home: return 115
            case .end: return 119
            case .pageUp: return 116
            case .pageDown: return 121
            case .left: return 123
            case .right: return 124
            case .down: return 125
            case .up: return 126
            case .f1: return 122
            case .f2: return 120
            case .f3: return 99
            case .f4: return 118
            case .f5: return 96
            case .f6: return 97
            case .f7: return 98
            case .f8: return 100
            case .f9: return 101
            case .f10: return 109
            case .f11: return 103
            case .f12: return 111
            case .f13: return 105
            case .f14: return 107
            case .f15: return 113
            case .f16: return 106
            case .f17: return 64
            case .f18: return 79
            case .f19: return 80
            case .f20: return 90
            case .capsLock: return 57
            case .help: return 114
            }
        }

        /// Arrows, Home/End, Page keys and F-keys carry the "function" flag on macOS.
        var impliesFunctionFlag: Bool {
            switch self {
            case .up, .down, .left, .right, .home, .end, .pageUp, .pageDown, .forwardDelete, .help: return true
            default: return rawValue.hasPrefix("f") && rawValue.count <= 3
            }
        }
    }

    public enum Key: Sendable, Equatable {
        case special(Special)
        /// A printable character, lowercase for letters.
        case character(Character)
    }

    public var modifiers: Modifiers
    public var key: Key

    public init(_ key: Key, modifiers: Modifiers = []) {
        self.key = key
        self.modifiers = modifiers
    }

    public var description: String {
        var s = ""
        if modifiers.contains(.control) { s += "⌃" }
        if modifiers.contains(.option) { s += "⌥" }
        if modifiers.contains(.shift) { s += "⇧" }
        if modifiers.contains(.command) { s += "⌘" }
        if modifiers.contains(.function) { s += "fn " }
        switch key {
        case .special(let sp):
            let names: [Special: String] = [.enter: "↩", .tab: "⇥", .space: "Space", .delete: "⌫", .forwardDelete: "⌦",
                                            .escape: "Esc", .up: "↑", .down: "↓", .left: "←", .right: "→",
                                            .home: "Home", .end: "End", .pageUp: "Page Up", .pageDown: "Page Down"]
            s += names[sp] ?? sp.rawValue.uppercased()
        case .character(let c):
            s += String(c).uppercased()
        }
        return s
    }

    // MARK: Parsing

    public enum ParseError: Error, Equatable, LocalizedError {
        case empty
        case unknownKey(String)
        case onlyModifiers(String)

        public var errorDescription: String? {
            switch self {
            case .empty: return "No keys were given."
            case .unknownKey(let k): return "Unknown key \"\(k)\". Use names like enter, esc, tab, space, delete, up, down, left, right, home, end, pageup, pagedown, f1–f20, or a single character, joined with + (for example cmd+shift+t)."
            case .onlyModifiers(let k): return "\"\(k)\" has modifiers but no key (for example cmd+c)."
            }
        }
    }

    private static let modifierNames: [String: Modifiers] = [
        "cmd": .command, "command": .command, "⌘": .command, "meta": .command, "super": .command, "win": .command,
        "shift": .shift, "⇧": .shift,
        "alt": .option, "opt": .option, "option": .option, "⌥": .option,
        "ctrl": .control, "control": .control, "⌃": .control,
        "fn": .function, "function": .function,
    ]

    private static let keyNames: [String: Key] = {
        var m: [String: Key] = [
            "enter": .special(.enter), "return": .special(.enter), "↩": .special(.enter), "⏎": .special(.enter),
            "tab": .special(.tab), "⇥": .special(.tab),
            "space": .special(.space), "spacebar": .special(.space),
            "backspace": .special(.delete), "delete": .special(.delete), "del": .special(.delete), "⌫": .special(.delete),
            "forwarddelete": .special(.forwardDelete), "fwddelete": .special(.forwardDelete), "⌦": .special(.forwardDelete),
            "esc": .special(.escape), "escape": .special(.escape), "⎋": .special(.escape),
            "up": .special(.up), "arrowup": .special(.up), "uparrow": .special(.up), "↑": .special(.up),
            "down": .special(.down), "arrowdown": .special(.down), "downarrow": .special(.down), "↓": .special(.down),
            "left": .special(.left), "arrowleft": .special(.left), "leftarrow": .special(.left), "←": .special(.left),
            "right": .special(.right), "arrowright": .special(.right), "rightarrow": .special(.right), "→": .special(.right),
            "home": .special(.home), "end": .special(.end),
            "pageup": .special(.pageUp), "pgup": .special(.pageUp), "pagedown": .special(.pageDown), "pgdn": .special(.pageDown),
            "capslock": .special(.capsLock), "help": .special(.help),
            "plus": .character("+"), "minus": .character("-"), "comma": .character(","), "period": .character("."),
            "dot": .character("."), "slash": .character("/"), "backslash": .character("\\"), "semicolon": .character(";"),
            "quote": .character("'"), "apostrophe": .character("'"), "backtick": .character("`"), "grave": .character("`"),
            "equal": .character("="), "equals": .character("="), "bracketleft": .character("["), "bracketright": .character("]"),
        ]
        for i in 1...20 { m["f\(i)"] = .special(Special(rawValue: "f\(i)")!) }
        return m
    }()

    /// Parses one or more combos separated by spaces.
    public static func parseSequence(_ text: String) throws -> [KeyCombo] {
        let parts = text.split(whereSeparator: { $0 == " " || $0 == "\n" || $0 == "\t" }).map(String.init)
        guard !parts.isEmpty else { throw ParseError.empty }
        return try parts.map(parse)
    }

    /// Parses a single combo like "cmd+shift+t".
    public static func parse(_ text: String) throws -> KeyCombo {
        let raw = text.trimmingCharacters(in: .whitespaces)
        guard !raw.isEmpty else { throw ParseError.empty }
        // Split on "+" (or "-" between names, as in "ctrl-c"), keeping a literal "+" key ("cmd++").
        var tokens: [String]
        if raw == "+" {
            tokens = ["+"]
        } else if raw.hasSuffix("++") {
            tokens = raw.dropLast(2).split(separator: "+").map(String.init) + ["+"]
        } else if raw.contains("+") {
            tokens = raw.split(separator: "+", omittingEmptySubsequences: false).map(String.init)
        } else if raw.count > 2, raw.contains("-"), !raw.hasSuffix("-"),
                  raw.split(separator: "-").dropLast().allSatisfy({ modifierNames[$0.lowercased()] != nil }) {
            tokens = raw.split(separator: "-").map(String.init)
        } else {
            tokens = [raw]
        }
        tokens = tokens.map { $0.trimmingCharacters(in: .whitespaces) }
        if tokens.contains(where: \.isEmpty) { throw ParseError.unknownKey(raw) }

        var modifiers: Modifiers = []
        var key: Key?
        for (i, token) in tokens.enumerated() {
            let lower = token.lowercased()
            let isLast = i == tokens.count - 1
            if let m = modifierNames[lower] {
                // "shift" alone, or "cmd+shift": a modifier as the key is not useful.
                if isLast { throw ParseError.onlyModifiers(raw) }
                modifiers.insert(m)
                continue
            }
            guard isLast else { throw ParseError.unknownKey(token) }
            if let k = keyNames[lower] {
                key = k
            } else if token.count == 1, let c = token.first {
                // "cmd+T" means cmd+t: Shift is only added when it is written out.
                key = .character(c.isLetter ? Character(c.lowercased()) : c)
            } else {
                throw ParseError.unknownKey(token)
            }
        }
        guard let key else { throw ParseError.onlyModifiers(raw) }
        return KeyCombo(key, modifiers: modifiers)
    }

    // MARK: Key codes

    /// US ANSI key positions for characters, and which ones need Shift.
    static let ansiKeyCodes: [Character: UInt16] = [
        "a": 0, "s": 1, "d": 2, "f": 3, "h": 4, "g": 5, "z": 6, "x": 7, "c": 8, "v": 9, "b": 11, "q": 12,
        "w": 13, "e": 14, "r": 15, "y": 16, "t": 17, "1": 18, "2": 19, "3": 20, "4": 21, "6": 22, "5": 23,
        "=": 24, "9": 25, "7": 26, "-": 27, "8": 28, "0": 29, "]": 30, "o": 31, "u": 32, "[": 33, "i": 34,
        "p": 35, "l": 37, "j": 38, "'": 39, "k": 40, ";": 41, "\\": 42, ",": 43, "/": 44, "n": 45, "m": 46,
        ".": 47, "`": 50,
    ]
    static let ansiShifted: [Character: Character] = [
        "!": "1", "@": "2", "#": "3", "$": "4", "%": "5", "^": "6", "&": "7", "*": "8", "(": "9", ")": "0",
        "_": "-", "+": "=", "{": "[", "}": "]", "|": "\\", ":": ";", "\"": "'", "<": ",", ">": ".", "?": "/", "~": "`",
    ]

    /// The virtual key code and final modifiers to post.
    /// - Parameter layout: finds the key for a character in the current keyboard layout
    ///   (returns key code and whether Shift is needed). Falls back to US ANSI.
    public func resolved(layout: ((Character) -> (UInt16, Bool)?)? = nil) -> (keyCode: UInt16, modifiers: Modifiers)? {
        switch key {
        case .special(let sp):
            var m = modifiers
            if sp.impliesFunctionFlag { m.insert(.function) }
            return (sp.keyCode, m)
        case .character(let c):
            if let found = layout?(c) {
                var m = modifiers
                if found.1 { m.insert(.shift) }
                return (found.0, m)
            }
            if let code = Self.ansiKeyCodes[c] { return (code, modifiers) }
            if let base = Self.ansiShifted[c], let code = Self.ansiKeyCodes[base] {
                return (code, modifiers.union(.shift))
            }
            return nil
        }
    }
}
