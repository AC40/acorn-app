import Foundation

public enum VoiceError: Error, Equatable, Sendable, LocalizedError {
    case microphoneDenied
    case audioEngine(String)
    case nothingHeard
    case server(message: String, hint: String?)
    case connectionFailed(String)
    case connectionLost(String?)
    case agentUnavailable
    case agentLeft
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

    public var settingsURL: URL? {
        guard case .microphoneDenied = self else { return nil }
        #if os(macOS)
        return URL(string: "x-apple.systempreferences:com.apple.preference.security?Privacy_Microphone")
        #else
        return URL(string: "app-settings:")
        #endif
    }

    public var settingsButtonTitle: String? {
        guard settingsURL != nil else { return nil }
        #if os(macOS)
        return String(localized: "Open System Settings")
        #else
        return String(localized: "Open Settings")
        #endif
    }
}
