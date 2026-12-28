import Foundation

package enum SourceNews: Sendable, Equatable {
    case device(String)
    case interrupted
    case interruptionOver
    case lost
    case appQuit
    case appBack
}

package struct SoundHealth: Sendable, Equatable {
    package var playing = false
    package var heard = false
    package var waiting = false
}

@MainActor
protocol SoundSource: AnyObject {
    func start(sound: @escaping @Sendable (Sound) -> Void, news: @escaping @Sendable (SourceNews) -> Void) throws
    func restart() throws
    func stop()
    var health: SoundHealth { get }
}

@MainActor
protocol RecordingHardware {
    var clock: HostClock { get }
    var speed: Double { get }
    func microphone(for sound: CallSound?) -> any SoundSource
    func callSound(_ sound: CallSound) throws -> any SoundSource
    func microphonePermission(ask: Bool) async -> RecorderPermission
    func soundPermission(ask: Bool) async -> RecorderPermission
}

struct SystemHardware: RecordingHardware {
    var clock: HostClock { .real }
    var speed: Double { 1 }

    func microphone(for sound: CallSound?) -> any SoundSource {
        #if os(macOS)
        MacMicrophone(for: sound)
        #else
        PhoneMicrophone()
        #endif
    }

    func callSound(_ sound: CallSound) throws -> any SoundSource {
        #if os(macOS)
        CallSoundTap(sound)
        #else
        throw RecorderProblem.onlyOnMac
        #endif
    }

    func microphonePermission(ask: Bool) async -> RecorderPermission { await RecorderPermissions.microphone(ask: ask) }
    func soundPermission(ask: Bool) async -> RecorderPermission { await RecorderPermissions.systemSound(ask: ask) }
}

struct SilenceJudge {
    enum Verdict: Equatable { case fine, refused, suspicious }
    static let limit = 25.0
    private var silent = 0.0

    mutating func judge(_ health: SoundHealth, permission: RecorderPermission, seconds: Double) -> Verdict {
        if health.heard { silent = 0; return .fine }
        if permission == .denied { return .refused }
        if health.playing { silent += seconds }
        return silent >= Self.limit ? .suspicious : .fine
    }
}
