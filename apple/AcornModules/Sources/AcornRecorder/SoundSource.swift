import Foundation

/// What a device says besides its sound.
enum SourceNews: Sendable, Equatable {
    /// Another microphone is used now.
    case device(String)
    /// The microphone is muted at the device; nil: nobody knows.
    case muted(Bool?)
    /// The system took the microphone (a phone call, Siri).
    case interrupted
    /// It may go on.
    case interruptionOver
    /// The device is gone and no other is there.
    case lost
    /// The app of the call was closed, or is there again.
    case appQuit
    case appBack
}

/// How the sound of the call looks, to find out about a missing permission.
struct SoundHealth: Sendable, Equatable {
    /// The app plays something, as far as the system says.
    var playing = false
    /// A sound that was not pure silence came since the start.
    var heard = false
    /// Nothing to listen to at the moment (the app has not opened its sound).
    var waiting = false
}

/// A device that gives sound. It follows changes of the system by itself.
@MainActor
protocol SoundSource: AnyObject {
    /// Both closures are called on any thread.
    func start(sound: @escaping @Sendable (Sound) -> Void, news: @escaping @Sendable (SourceNews) -> Void) throws
    /// Opens the device again: it went silent, or the Mac woke up.
    func restart() throws
    func stop()
    var health: SoundHealth { get }
}

/// The devices of this Mac or iPhone, or something else in tests.
@MainActor
protocol RecordingHardware {
    var clock: HostClock { get }
    /// More than 1 only in tests: seconds of the clock in a real second.
    var speed: Double { get }
    func microphone(_ id: String?, for sound: CallSound?) -> any SoundSource
    func callSound(_ sound: CallSound) throws -> any SoundSource
    func microphonePermission(ask: Bool) async -> RecorderPermission
    func soundPermission(ask: Bool) async -> RecorderPermission
}

struct SystemHardware: RecordingHardware {
    var clock: HostClock { .real }
    var speed: Double { 1 }

    func microphone(_ id: String?, for sound: CallSound?) -> any SoundSource {
        #if os(macOS)
        MacMicrophone(id: id, for: sound)
        #else
        PhoneMicrophone(id: id)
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

/// Decides from what arrives whether the permission for the sound of other
/// apps is missing. macOS does not say so: it delivers silence.
struct SilenceJudge {
    enum Verdict: Equatable { case fine, refused, suspicious }
    /// So long the app must play while only pure silence arrives. People can
    /// be quiet for a while at the start of a call.
    static let limit = 25.0
    private var silent = 0.0

    mutating func judge(_ health: SoundHealth, permission: RecorderPermission, seconds: Double) -> Verdict {
        if health.heard { silent = 0; return .fine }
        if permission == .denied { return .refused }
        if health.playing { silent += seconds }
        return silent >= Self.limit ? .suspicious : .fine
    }
}
