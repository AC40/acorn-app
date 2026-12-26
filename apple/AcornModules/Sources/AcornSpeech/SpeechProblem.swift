import Foundation

/// A problem with dictation or reading aloud, in words for the user.
public enum SpeechProblem: Error, Equatable, Sendable, LocalizedError {
    case microphoneDenied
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
    /// Nobody spoke while the voice was to be learned.
    case nothingHeard

    public var errorDescription: String? {
        switch self {
        case .microphoneDenied: String(localized: "Acorn can't use the microphone.")
        case .noMicrophone: String(localized: "No microphone was found.")
        case .microphoneFailed: String(localized: "The microphone could not start.")
        case .languageMissing(let name): String(localized: "This device can't write down \(name).")
        case .downloadFailed: String(localized: "The language could not be downloaded.")
        case .recognitionFailed: String(localized: "Dictation stopped.")
        case .nothingToRead: String(localized: "There is nothing to read aloud here.")
        case .voiceFailed: String(localized: "This could not be read aloud.")
        case .nothingHeard: String(localized: "Acorn did not hear enough.")
        }
    }

    public var recoverySuggestion: String? {
        switch self {
        case .microphoneDenied:
            #if os(macOS)
            String(localized: "Allow Acorn in System Settings › Privacy & Security › Microphone.")
            #else
            String(localized: "Allow the microphone for Acorn in Settings.")
            #endif
        case .noMicrophone: String(localized: "Connect a microphone or a headset.")
        case .microphoneFailed(let detail): detail
        case .languageMissing: String(localized: "Pick another language in Settings › Voice.")
        case .downloadFailed(let detail): String(localized: "Check the internet connection and try again. (\(detail))")
        case .recognitionFailed(let detail): String(localized: "What you said until then is in the message field. (\(detail))")
        case .nothingToRead: nil
        case .voiceFailed(let detail): detail
        case .nothingHeard: String(localized: "Read the text aloud, close to the microphone. You can pick another one in Settings › Voice.")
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
