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
        case .microphoneDenied: "Acorn can't use the microphone."
        case .noMicrophone: "No microphone was found."
        case .microphoneFailed: "The microphone could not start."
        case .soundDenied: "Acorn can't hear the call."
        case .soundFailed: "The sound of the call could not be recorded."
        case .onlyOnMac: "Calls are recorded on the Mac."
        case .busy: "Acorn is recording already."
        case .notRecording: "Nothing is being recorded."
        case .diskFull: "There is not enough free space to record."
        case .diskFailed: "The recording could not be saved."
        case .missing: "This recording is not on this device."
        case .empty: "Nothing was recorded."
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
        case .noMicrophone: "Connect a microphone or a headset."
        case .soundDenied: "Allow Acorn in System Settings › Privacy & Security › Screen & System Audio Recording, under “System Audio Recording Only”."
        case .onlyOnMac: "On the iPhone, Acorn records a talk in the room."
        case .busy: "Stop that recording first."
        case .diskFull: "Delete some files and try again. An hour needs about 90 MB."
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
