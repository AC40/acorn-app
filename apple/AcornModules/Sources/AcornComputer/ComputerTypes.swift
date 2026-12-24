import Foundation

/// What this device offers bots (PROTOCOL.md "Client computer").
/// Sent with `PATCH /api/devices/me {computer}` and the `computer.status` WebSocket message.
public struct ComputerCapabilities: Codable, Sendable, Equatable {
    /// "Let bots use this Mac" is on.
    public var enabled: Bool
    /// Screen Recording permission (screenshots).
    public var screen: Bool
    /// Accessibility permission (click, type, keys, scroll).
    public var accessibility: Bool
    public var shell: Bool
    public var appleScript: Bool
    public var displayName: String

    public init(enabled: Bool, screen: Bool, accessibility: Bool, shell: Bool, appleScript: Bool, displayName: String) {
        self.enabled = enabled
        self.screen = screen
        self.accessibility = accessibility
        self.shell = shell
        self.appleScript = appleScript
        self.displayName = displayName
    }

    public var jsonValue: JSONValue {
        ["enabled": .bool(enabled), "screen": .bool(screen), "accessibility": .bool(accessibility),
         "shell": .bool(shell), "appleScript": .bool(appleScript), "displayName": .string(displayName)]
    }
}

/// `computer.request` from the server: `{requestId, botId, botName, action, params}`.
public struct ComputerRequest: Codable, Sendable, Equatable {
    public var requestId: String
    public var botId: String
    public var botName: String
    public var action: String
    public var params: [String: JSONValue]

    public init(requestId: String, botId: String, botName: String, action: String, params: [String: JSONValue] = [:]) {
        self.requestId = requestId
        self.botId = botId
        self.botName = botName
        self.action = action
        self.params = params
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        requestId = try c.decode(String.self, forKey: .requestId)
        botId = try c.decodeIfPresent(String.self, forKey: .botId) ?? ""
        botName = try c.decodeIfPresent(String.self, forKey: .botName) ?? "A bot"
        action = try c.decode(String.self, forKey: .action)
        params = try c.decodeIfPresent([String: JSONValue].self, forKey: .params) ?? [:]
    }
}

/// `computer.response` to the server: `{requestId, ok, result, error}`.
public struct ComputerResponse: Codable, Sendable, Equatable {
    public var requestId: String
    public var ok: Bool
    public var result: JSONValue?
    public var error: String?

    public init(requestId: String, ok: Bool, result: JSONValue?, error: String?) {
        self.requestId = requestId
        self.ok = ok
        self.result = result
        self.error = error
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(requestId, forKey: .requestId)
        try c.encode(ok, forKey: .ok)
        try c.encode(result ?? .null, forKey: .result)
        if let error { try c.encode(error, forKey: .error) } else { try c.encodeNil(forKey: .error) }
    }

    /// The WebSocket message: `{"type": "computer.response", "data": {...}}`.
    public var message: JSONValue {
        ["type": "computer.response",
         "data": ["requestId": .string(requestId), "ok": .bool(ok), "result": result ?? .null,
                  "error": error.map(JSONValue.string) ?? .null]]
    }
}

/// The actions from PROTOCOL.md.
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

    /// Actions that create real input events (need Accessibility).
    public var needsAccessibility: Bool {
        switch self {
        case .click, .move, .drag, .type, .key, .scroll: return true
        default: return false
        }
    }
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
