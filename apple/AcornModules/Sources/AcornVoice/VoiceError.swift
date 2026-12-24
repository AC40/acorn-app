import Foundation

/// Problems a voice session shows to the user. Every case has words for
/// what happened (`errorDescription`) and what to do (`recoverySuggestion`).
public enum VoiceError: Error, Equatable, Sendable, LocalizedError {
    case microphoneDenied
    case microphoneRestricted
    case noMicrophone
    case audioEngine(String)
    case audioFileUnreadable(path: String, detail: String)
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
            return "Acorn can't use the microphone."
        case .microphoneRestricted:
            return "The microphone is blocked on this device."
        case .noMicrophone:
            return "No microphone was found."
        case .audioEngine:
            return "The microphone could not start."
        case .audioFileUnreadable(let path, _):
            return "The voice memo \(path) could not be read."
        case .nothingHeard:
            return "No words were heard in the voice memo."
        case .server(let message, _):
            return message
        case .connectionFailed:
            return "Couldn't connect to the voice server."
        case .connectionLost:
            return "The voice connection was lost."
        case .agentUnavailable:
            return "The voice didn't join."
        case .agentLeft:
            return "The voice left the conversation."
        case .notConnected:
            return "Voice mode isn't connected."
        }
    }

    public var recoverySuggestion: String? {
        switch self {
        case .microphoneDenied:
            #if os(macOS)
            return "Allow Acorn in System Settings › Privacy & Security › Microphone, then try again."
            #else
            return "Allow Acorn in Settings › Privacy & Security › Microphone, then try again."
            #endif
        case .microphoneRestricted:
            return "A device policy blocks the microphone. Ask the person who manages this device."
        case .noMicrophone:
            return "Connect a microphone or headset and try again."
        case .audioEngine(let detail):
            return detail
        case .audioFileUnreadable(_, let detail):
            return detail
        case .nothingHeard:
            return "Record it again closer to the microphone."
        case .server(_, let hint):
            return hint
        case .connectionFailed(let detail):
            return "The server's voice mode runs on port 7880 (and 7881, 7882 for audio). Check that this device is on the same network or tailnet. (\(detail))"
        case .connectionLost(let detail):
            return ["Start voice mode again.", detail].compactMap { $0 }.joined(separator: " ")
        case .agentUnavailable:
            return "The voice worker on the server may still be starting or may have stopped. Try again in a minute; if it keeps failing, check Settings › Voice."
        case .agentLeft:
            return "Start voice mode again. If it keeps happening, check the server log (voice/worker.log)."
        case .notConnected:
            return "Wait until voice mode is listening."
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
        return "Open System Settings"
        #else
        return "Open Settings"
        #endif
    }
}
