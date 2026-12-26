import Foundation

/// A problem with recording, in words for the user.
public enum RecorderProblem: Error, Equatable, Sendable, LocalizedError {
    case microphoneDenied
    case noMicrophone
    case microphoneFailed(String)
    case soundDenied
    case soundFailed(String)
    /// Calls are recorded on the Mac only.
    case onlyOnMac
    case busy
    case notRecording
    case diskFull
    case diskFailed(String)
    /// The recording is not on this device.
    case missing
    /// Nothing was recorded that can be played.
    case empty

    public var errorDescription: String? {
        switch self {
        case .microphoneDenied: String(localized: "Acorn can't use the microphone.")
        case .noMicrophone: String(localized: "No microphone was found.")
        case .microphoneFailed: String(localized: "The microphone could not start.")
        case .soundDenied: String(localized: "Acorn can't hear the call.")
        case .soundFailed: String(localized: "The sound of the call could not be recorded.")
        case .onlyOnMac: String(localized: "Calls are recorded on the Mac.")
        case .busy: String(localized: "Acorn is recording already.")
        case .notRecording: String(localized: "Nothing is being recorded.")
        case .diskFull: String(localized: "There is not enough free space to record.")
        case .diskFailed: String(localized: "The recording could not be saved.")
        case .missing: String(localized: "This recording is not on this device.")
        case .empty: String(localized: "Nothing was recorded.")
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
        case .soundDenied: String(localized: "Allow Acorn in System Settings › Privacy & Security › Screen & System Audio Recording, under “System Audio Recording Only”.")
        case .onlyOnMac: String(localized: "On the iPhone, Acorn records a talk in the room.")
        case .busy: String(localized: "Stop that recording first.")
        case .diskFull: String(localized: "Delete some files and try again. An hour needs about 90 MB.")
        case .microphoneFailed(let detail), .soundFailed(let detail), .diskFailed(let detail): detail
        case .notRecording, .missing, .empty: nil
        }
    }

    /// Where the user can fix it.
    public var settingsURL: URL? {
        switch self {
        #if os(macOS)
        case .microphoneDenied: URL(string: "x-apple.systempreferences:com.apple.preference.security?Privacy_Microphone")
        case .soundDenied: URL(string: "x-apple.systempreferences:com.apple.preference.security?Privacy_AudioCapture")
        #else
        case .microphoneDenied: URL(string: "app-settings:")
        #endif
        default: nil
        }
    }

    /// Any error of the call's sound as one of ours.
    static func sound(_ error: any Error) -> RecorderProblem { error as? RecorderProblem ?? .soundFailed(error.localizedDescription) }

    /// Any error of the file system as one of ours.
    static func disk(_ error: any Error) -> RecorderProblem {
        if let p = error as? RecorderProblem { return p }
        let e = error as NSError
        let inner = e.userInfo[NSUnderlyingErrorKey] as? NSError
        if e.domain == NSCocoaErrorDomain, e.code == NSFileWriteOutOfSpaceError { return .diskFull }
        for x in [e, inner].compactMap({ $0 }) where x.domain == NSPOSIXErrorDomain && (x.code == Int(ENOSPC) || x.code == Int(EDQUOT)) { return .diskFull }
        return .diskFailed(e.localizedDescription)
    }
}
