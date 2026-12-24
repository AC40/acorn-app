import SwiftUI

/// The key that sends a message on the Mac (Settings › Appearance).
enum SendKey: String, CaseIterable, Identifiable {
    case `return`, commandReturn
    static let storageKey = "composer.sendKey"
    static var stored: SendKey { UserDefaults.standard.string(forKey: storageKey).flatMap(SendKey.init) ?? .return }

    var id: String { rawValue }
    var title: String { self == .return ? "↩ Return" : "⌘↩ Command-Return" }
    /// As the hints write them.
    var keys: String { self == .return ? "↩" : "⌘↩" }
    var alternateKeys: String { self == .return ? "⌥↩" : "⌥⌘↩" }
    var newLineKeys: String { self == .return ? "⇧↩" : "↩" }
    var note: String {
        self == .return ? "⇧↩ makes a new line. Only on this Mac." : "↩ makes a new line, for longer messages. Only on this Mac."
    }
}
