import Foundation

/// Problems a voice session shows to the user. Every case has words for
/// what happened (`errorDescription`) and what to do (`recoverySuggestion`).
public enum VoiceError: Error, Equatable, Sendable, LocalizedError {
    case microphoneDenied
    case audioEngine(String)
    /// A voice memo had no words in it.
    case nothingHeard
    /// The server refused or could not open voice mode (its message).
    case server(message: String, hint: String?)
    /// The LiveKit room could not be reached.
    case connectionFailed(String)
    /// The connection dropped during the conversation.
    case connectionLost(String?)
    /// The server's voice worker did not join.
    case agentUnavailable
    /// The server's voice worker left the conversation.
    case agentLeft
    /// An action needs a running conversation.
    case notConnected

    public var errorDescription: String? {
        switch self {
        case .microphoneDenied:
            return String(localized: "Acorn can't use the microphone.")
        case .audioEngine:
            return String(localized: "The microphone could not start.")
        case .nothingHeard:
            return String(localized: "No words were heard in the voice memo.")
        case .server(let message, _):
            return message
        case .connectionFailed:
            return String(localized: "Couldn't connect to the voice server.")
        case .connectionLost:
            return String(localized: "The voice connection was lost.")
        case .agentUnavailable:
            return String(localized: "The voice didn't join.")
        case .agentLeft:
            return String(localized: "The voice left the conversation.")
        case .notConnected:
            return String(localized: "Voice mode isn't connected.")
        }
    }

    public var recoverySuggestion: String? {
        switch self {
        case .microphoneDenied:
            #if os(macOS)
            return String(localized: "Allow Acorn in System Settings › Privacy & Security › Microphone, then try again.")
            #else
            return String(localized: "Allow Acorn in Settings › Privacy & Security › Microphone, then try again.")
            #endif
        case .audioEngine(let detail):
            return detail
        case .nothingHeard:
            return String(localized: "Record it again closer to the microphone.")
        case .server(_, let hint):
            return hint
        case .connectionFailed(let detail):
            return String(localized: "The server's voice mode runs on port 7880 (and 7881, 7882 for audio). Check that this device is on the same network or tailnet. (\(detail))")
        case .connectionLost(let detail):
            return [String(localized: "Start voice mode again."), detail].compactMap { $0 }.joined(separator: " ")
        case .agentUnavailable:
            return String(localized: "The voice worker on the server may still be starting or may have stopped. Try again in a minute; if it keeps failing, check Settings › Voice.")
        case .agentLeft:
            return String(localized: "Start voice mode again. If it keeps happening, check the server log (voice/worker.log).")
        case .notConnected:
            return String(localized: "Wait until voice mode is listening.")
        }
    }

    /// Where the user can fix the problem, when it is a system setting.
    public var settingsURL: URL? {
        guard case .microphoneDenied = self else { return nil }
        #if os(macOS)
        return URL(string: "x-apple.systempreferences:com.apple.preference.security?Privacy_Microphone")
        #else
        return URL(string: "app-settings:")
        #endif
    }

    /// A short label for the Settings button, matching `settingsURL`.
    public var settingsButtonTitle: String? {
        guard settingsURL != nil else { return nil }
        #if os(macOS)
        return String(localized: "Open System Settings")
        #else
        return String(localized: "Open Settings")
        #endif
    }
}
