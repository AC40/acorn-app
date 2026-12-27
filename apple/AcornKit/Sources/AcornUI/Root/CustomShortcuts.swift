import Foundation

/// The keys the user chose in place of the defaults. Only changed actions are
/// saved; an action with an empty list has no key. One `@AppStorage` text
/// (JSON) holds all of it, so the menus and the shortcut sheet update at once.
public struct CustomShortcuts: Equatable, Sendable, RawRepresentable {
    /// Key for `@AppStorage`.
    public static let key = "customShortcuts"

    /// Action → its key ([one]) or no key ([]).
    public var keys: [String: [KeyCombo]] = [:]

    public init() {}

    public init?(rawValue: String) {
        // A broken text gives the defaults, not a crash or lost menus.
        keys = (try? JSONDecoder().decode([String: [KeyCombo]].self, from: Data(rawValue.utf8))) ?? [:]
    }

    public var rawValue: String {
        let encoder = JSONEncoder()
        encoder.outputFormatting = .sortedKeys
        return (try? encoder.encode(keys)).flatMap { String(data: $0, encoding: .utf8) } ?? "{}"
    }

    /// The keys saved on this Mac.
    public static var stored: CustomShortcuts {
        UserDefaults.standard.string(forKey: key).flatMap(CustomShortcuts.init(rawValue:)) ?? CustomShortcuts()
    }

    public var isEmpty: Bool { keys.isEmpty }

    public func isCustom(_ action: AppAction) -> Bool { keys[action.rawValue] != nil }

    public func combo(for action: AppAction) -> KeyCombo? {
        if let custom = keys[action.rawValue] { return custom.first }
        return action.defaultCombo
    }

    func hint(_ text: String, for action: AppAction) -> String {
        combo(for: action).map { "\(text) (\($0.display))" } ?? text
    }

    /// The extra keys (⌃⇥, the + keys of other layouts) belong to the default
    /// key; they go when the user picks another key.
    public func alternates(for action: AppAction) -> [KeyCombo] {
        isCustom(action) ? [] : action.alternates
    }

    /// The action for a key press. A chosen key wins over an extra key.
    public func matching(_ combo: KeyCombo) -> AppAction? {
        AppAction.allCases.first { self.combo(for: $0) == combo }
            ?? AppAction.allCases.first { alternates(for: $0).contains(combo) }
    }

    /// Gives an action a key, or no key with nil. Another action that had
    /// this key loses it; that action comes back, so the sheet can say so.
    @discardableResult
    public mutating func set(_ combo: KeyCombo?, for action: AppAction) -> AppAction? {
        var other: AppAction?
        if let combo, let taken = AppAction.allCases.first(where: { $0 != action && self.combo(for: $0) == combo }) {
            keys[taken.rawValue] = []
            other = taken
        }
        keys[action.rawValue] = combo == action.defaultCombo ? nil : (combo.map { [$0] } ?? [])
        return other
    }

    /// Back to the default key. Another action that has that key now loses it.
    @discardableResult
    public mutating func reset(_ action: AppAction) -> AppAction? {
        set(action.defaultCombo, for: action)
    }

    /// Keys macOS or a text field owns, which an action cannot take.
    static let reserved: Set<KeyCombo> = [
        KeyCombo("q", .command), KeyCombo("w", .command), KeyCombo("c", .command),
        KeyCombo("v", .command), KeyCombo("x", .command), KeyCombo("a", .command), KeyCombo("z", .command),
        KeyCombo("z", [.command, .shift]), KeyCombo("h", .command), KeyCombo("h", [.command, .option]),
        KeyCombo("m", .command), KeyCombo("`", .command),
        KeyCombo("f", [.command, .control]), KeyCombo("q", [.command, .control]),
    ]

    /// Why a key cannot be used, or nil when it can.
    public static func problem(with combo: KeyCombo) -> String? {
        guard combo.mods.contains(.command) || combo.mods.contains(.control) else {
            return String(localized: "Include ⌘ or ⌃ in the shortcut.")
        }
        if combo.mods == .command, let n = Int(combo.key), (1...9).contains(n) {
            return String(localized: "⌘1 to ⌘9 open the bots in the list.")
        }
        if reserved.contains(combo) { return String(localized: "\(combo.display) is reserved by macOS.") }
        return nil
    }
}
