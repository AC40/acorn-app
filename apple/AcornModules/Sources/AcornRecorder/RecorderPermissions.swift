import AVFAudio
import Foundation

public enum RecorderPermission: String, Codable, Sendable {
    case granted, denied
    case undetermined
    case unknown
}

public enum RecorderPermissions {
    public static var microphoneNow: RecorderPermission {
        switch AVAudioApplication.shared.recordPermission {
        case .granted: .granted
        case .denied: .denied
        default: .undetermined
        }
    }

    public static var systemSoundNow: RecorderPermission {
        #if os(macOS)
        SoundPermission.check()
        #else
        .denied
        #endif
    }

    public static func microphone(ask: Bool = false) async -> RecorderPermission {
        let now = microphoneNow
        guard ask, now == .undetermined else { return now }
        return await AVAudioApplication.requestRecordPermission() ? .granted : .denied
    }

    public static func systemSound(ask: Bool = false) async -> RecorderPermission {
        #if os(macOS)
        let now = systemSoundNow
        guard ask, now == .undetermined else { return now }
        return await SoundPermission.ask()
        #else
        return .denied
        #endif
    }

    public static var microphoneSettings: URL? { RecorderProblem.microphoneDenied.settingsURL }
    public static var systemSoundSettings: URL? { RecorderProblem.soundDenied.settingsURL }
}

#if os(macOS)
/// macOS has no public way to ask for this permission without starting to
/// listen, or to read it. The system's own functions do both; where they are
/// missing the answer is `unknown`, the question comes when the recording
/// starts, and `SilenceJudge` finds out the rest.
enum SoundPermission {
    private static let service = "kTCCServiceAudioCapture"
    private typealias Check = @convention(c) (CFString, CFDictionary?) -> Int
    private typealias Ask = @convention(c) (CFString, CFDictionary?, @escaping @convention(block) (Bool) -> Void) -> Void

    private static func function(_ name: String) -> UnsafeMutableRawPointer? {
        guard let library = dlopen("/System/Library/PrivateFrameworks/TCC.framework/Versions/A/TCC", RTLD_NOW) else { return nil }
        return dlsym(library, name)
    }

    static func check() -> RecorderPermission {
        guard let f = function("TCCAccessPreflight") else { return .unknown }
        switch unsafeBitCast(f, to: Check.self)(service as CFString, nil) {
        case 0: return .granted
        case 1: return .denied
        default: return .undetermined
        }
    }

    static func ask() async -> RecorderPermission {
        guard let f = function("TCCAccessRequest") else { return .unknown }
        return await withCheckedContinuation { c in
            unsafeBitCast(f, to: Ask.self)(service as CFString, nil) { @Sendable ok in c.resume(returning: ok ? .granted : .denied) }
        }
    }
}
#endif
