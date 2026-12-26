import Foundation

/// What this Mac can do for bots right now.
public struct ComputerCapabilities: Sendable, Equatable {
    /// "Let bots use this Mac" is on.
    public let enabled: Bool
    /// Screen Recording permission (screenshots).
    public let screen: Bool
    /// Accessibility permission (click, type, keys, scroll).
    public let accessibility: Bool
    public let shell: Bool
    public let appleScript: Bool
    public let displayName: String
}

/// The names of the actions in PROTOCOL.md.
public enum ComputerAction: String, CaseIterable, Sendable {
    case screenshot, click, move, drag, type, key, scroll, open, shell, applescript
    case readFile = "read_file"
    case writeFile = "write_file"
    case listApps = "list_apps"
    case frontmost
    // Background mode: act inside one app without the pointer or focus.
    case uiTree = "ui_tree"
    case uiPress = "ui_press"
    case uiSetValue = "ui_set_value"
    case windowScreenshot = "window_screenshot"
}

/// Why an action failed. `message` is shown to the bot (and the user); `hint` says what to do.
public struct ComputerError: Error, Sendable, Equatable, LocalizedError {
    public enum Code: String, Sendable {
        case disabled = "computer_disabled"
        case stopped = "stopped_by_user"
        case screenRecordingDenied = "screen_recording_denied"
        case accessibilityDenied = "accessibility_denied"
        case automationDenied = "automation_denied"
        case unknownAction = "unknown_action"
        case invalidParams = "invalid_params"
        case notFound = "not_found"
        case tooLarge = "too_large"
        case timeout = "timeout"
        case failed = "failed"
        case actionNotAllowed = "action_not_allowed"
    }

    public var code: Code
    public var message: String
    public var hint: String?

    public init(_ code: Code, _ message: String, hint: String? = nil) {
        self.code = code
        self.message = message
        self.hint = hint
    }

    public var errorDescription: String? { message }
    public var recoverySuggestion: String? { hint }

    /// One line for `computer.response.error`.
    public var responseText: String {
        hint.map { "\(message) \($0)" } ?? message
    }

    static func invalid(_ message: String) -> ComputerError { .init(.invalidParams, message) }
}
