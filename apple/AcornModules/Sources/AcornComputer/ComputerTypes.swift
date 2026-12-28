import Foundation

public struct ComputerCapabilities: Sendable, Equatable {
    public let enabled: Bool
    public let screen: Bool
    public let accessibility: Bool
    public let shell: Bool
    public let appleScript: Bool
    public let displayName: String
}

public enum ComputerAction: String, CaseIterable, Sendable {
    case screenshot, click, move, drag, type, key, scroll, open, shell, applescript
    case readFile = "read_file"
    case writeFile = "write_file"
    case listApps = "list_apps"
    case frontmost
    case uiTree = "ui_tree"
    case uiPress = "ui_press"
    case uiSetValue = "ui_set_value"
    case windowScreenshot = "window_screenshot"
}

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

    public var responseText: String {
        hint.map { "\(message) \($0)" } ?? message
    }

    static func invalid(_ message: String) -> ComputerError { .init(.invalidParams, message) }
}
