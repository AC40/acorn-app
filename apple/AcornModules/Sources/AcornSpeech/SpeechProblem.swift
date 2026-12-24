import Foundation

/// A problem with dictation or reading aloud, in words for the user.
public enum SpeechProblem: Error, Equatable, Sendable, LocalizedError {
    case microphoneDenied
    case microphoneRestricted
    case noMicrophone
    case microphoneFailed(String)
    /// The language has no speech recognition on this device.
    case languageMissing(String)
    /// The language still has to be downloaded and that failed.
    case downloadFailed(String)
    case recognitionFailed(String)
    /// Nothing in the text can be read aloud.
    case nothingToRead
    case voiceFailed(String)

    public var errorDescription: String? {
        switch self {
        case .microphoneDenied: "Acorn can't use the microphone."
        case .microphoneRestricted: "The microphone is blocked on this device."
        case .noMicrophone: "No microphone was found."
        case .microphoneFailed: "The microphone could not start."
        case .languageMissing(let name): "This device can't write down \(name)."
        case .downloadFailed: "The language could not be downloaded."
        case .recognitionFailed: "Dictation stopped."
        case .nothingToRead: "There is nothing to read aloud here."
        case .voiceFailed: "This could not be read aloud."
        }
    }

    public var recoverySuggestion: String? {
        switch self {
        case .microphoneDenied:
            #if os(macOS)
            "Allow Acorn in System Settings › Privacy & Security › Microphone."
            #else
            "Allow the microphone for Acorn in Settings."
            #endif
        case .microphoneRestricted: "The person who manages this device can allow it."
        case .noMicrophone: "Connect a microphone or a headset."
        case .microphoneFailed(let detail): detail
        case .languageMissing: "Pick another language in Settings › Voice."
        case .downloadFailed(let detail): "Check the internet connection and try again. (\(detail))"
        case .recognitionFailed(let detail): "What you said until then is in the message field. (\(detail))"
        case .nothingToRead: nil
        case .voiceFailed(let detail): detail
        }
    }

    /// Where the user can fix it.
    public var settingsURL: URL? {
        guard self == .microphoneDenied else { return nil }
        #if os(macOS)
        return URL(string: "x-apple.systempreferences:com.apple.preference.security?Privacy_Microphone")
        #else
        return URL(string: "app-settings:")
        #endif
    }
}
