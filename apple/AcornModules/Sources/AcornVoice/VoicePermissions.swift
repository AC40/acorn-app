import AVFoundation
import Foundation

/// The microphone permission. (Speech recognition runs on the server, with
/// ElevenLabs, so no speech-recognition permission is needed.)
public enum VoicePermissions {
    public enum Status: Sendable, Equatable {
        case notDetermined
        case granted
        case denied
        case restricted
    }

    public static var microphone: Status {
        switch AVAudioApplication.shared.recordPermission {
        case .granted: return .granted
        case .denied: return .denied
        case .undetermined: return .notDetermined
        @unknown default: return .notDetermined
        }
    }

    /// Asks for the microphone if needed. Throws a `VoiceError` the UI can show as is.
    public static func requestMicrophone() async throws {
        switch microphone {
        case .granted: return
        case .denied: throw VoiceError.microphoneDenied
        case .restricted: throw VoiceError.microphoneRestricted
        case .notDetermined:
            let granted = await AVAudioApplication.requestRecordPermission()
            if !granted { throw VoiceError.microphoneDenied }
        }
    }
}
