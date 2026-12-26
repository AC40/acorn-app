import Foundation
import AcornKit

// Names for people of values that are stored or sent under their own name.

extension AppearanceMode {
    var title: String {
        switch self {
        case .system: String(localized: "System")
        case .light: String(localized: "Light")
        case .dark: String(localized: "Dark")
        }
    }
}

extension ApprovalPreset {
    var title: String {
        switch self {
        case .autonomous: String(localized: "Autonomous")
        case .balanced: String(localized: "Balanced")
        case .careful: String(localized: "Careful")
        }
    }
}

extension RuleAction {
    var title: String {
        switch self {
        case .allow: String(localized: "Allow")
        case .deny: String(localized: "Deny")
        case .ask: String(localized: "Ask")
        }
    }
}

extension ToolKind {
    var title: String {
        switch self {
        case .read: String(localized: "Read")
        case .edit: String(localized: "Edit")
        case .delete: String(localized: "Delete")
        case .move: String(localized: "Move")
        case .search: String(localized: "Search")
        case .execute: String(localized: "Execute")
        case .think: String(localized: "Think")
        case .fetch: String(localized: "Fetch")
        case .mcp: String(localized: "Mcp")
        case .acorn: "Acorn"
        case .computer: String(localized: "Computer")
        case .other: String(localized: "Other")
        }
    }

    /// The kind of a rule, which may be one that this app does not know.
    static func title(of kind: String) -> String { allTitles[kind] ?? kind.capitalized }
    private static let allTitles = Dictionary(uniqueKeysWithValues: [Self.read, .edit, .delete, .move, .search, .execute, .think, .fetch, .mcp, .acorn, .computer, .other]
        .map { ($0.rawValue, $0.title) })
}

extension ImageMarkup.Ink {
    var title: String {
        switch self {
        case .red: String(localized: "Red")
        case .yellow: String(localized: "Yellow")
        case .green: String(localized: "Green")
        case .blue: String(localized: "Blue")
        case .black: String(localized: "Black")
        case .white: String(localized: "White")
        }
    }
}

extension AppMenu {
    var title: String {
        switch self {
        case .app: "Acorn"
        case .file: String(localized: "File")
        case .find: String(localized: "Find")
        case .view: String(localized: "View")
        case .go: String(localized: "Go")
        case .message: String(localized: "Message")
        case .bot: String(localized: "Bot")
        case .approvals: String(localized: "Approvals")
        }
    }
}
