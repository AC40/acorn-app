@preconcurrency import AVFoundation
import Foundation

/// Sound from files instead of the devices, for tests and for looking at the
/// app without recording anybody. The app reads it from a JSON file when the
/// environment has `ACORN_RECORDER_STANDIN=<path>`; tests make it directly.
public struct RecorderStandIn: Codable, Sendable {
    /// Files with the sound of the microphone and of the call. Empty: silence.
    public var me: String?
    public var others: String?
    /// For both permissions; `granted` when it is missing.
    public var permission: RecorderPermission?
    public var soundPermission: RecorderPermission?
    /// The microphone's clock is so much too fast, in millionths.
    public var drift: Double?
    /// So many times faster than real time.
    public var speed: Double?
    /// The sound of the call is only silence, as without the permission.
    public var silent: Bool?
    /// Free bytes on the disk.
    public var free: Int64?
    /// The files begin again at their end.
    public var loops: Bool?

    public init(me: String? = nil, others: String? = nil, permission: RecorderPermission? = nil, soundPermission: RecorderPermission? = nil, drift: Double? = nil, speed: Double? = nil, silent: Bool? = nil, free: Int64? = nil, loops: Bool? = nil) {
        (self.me, self.others, self.permission, self.soundPermission, self.drift, self.speed, self.silent, self.free, self.loops) = (me, others, permission, soundPermission, drift, speed, silent, free, loops)
    }

    static let fromEnvironment: RecorderStandIn? = ProcessInfo.processInfo.environment["ACORN_RECORDER_STANDIN"].map {
        // A mistake in the file must not end in a recording of the real microphone.
        do { return try JSONDecoder().decode(RecorderStandIn.self, from: Data(contentsOf: URL(filePath: $0))) } catch { fatalError("ACORN_RECORDER_STANDIN: \(error)") }
    }
}

@MainActor
final class StandInHardware: RecordingHardware {
    var config: RecorderStandIn
    let clock: HostClock
    var speed: Double { config.speed ?? 1 }
    /// The devices that were made, for tests.
    private(set) var sources: [FileSource] = []
    /// For tests: the sound of the call cannot be opened at the start.
    var callSoundRefuses: RecorderProblem?

    init(_ config: RecorderStandIn) {
        self.config = config
        let speed = config.speed ?? 1, start = HostClock.real.now()
        clock = HostClock { start + (HostClock.real.now() - start) * speed }
    }

    func microphone(for sound: CallSound?) -> any SoundSource {
        make(FileSource(file: config.me, clock: clock, speed: config.speed ?? 1, drift: config.drift ?? 0, silent: false, loops: config.loops ?? false))
    }

    func callSound(_ sound: CallSound) throws -> any SoundSource {
        let s = make(FileSource(file: config.others, clock: clock, speed: config.speed ?? 1, drift: 0, silent: config.silent ?? false, loops: config.loops ?? false))
        s.refuses = callSoundRefuses
        return s
    }

    private func make(_ s: FileSource) -> FileSource { sources.append(s); return s }

    func microphonePermission(ask: Bool) async -> RecorderPermission { config.permission ?? .granted }
    func soundPermission(ask: Bool) async -> RecorderPermission { config.soundPermission ?? config.permission ?? .granted }
}

/// Plays a file into the recorder as a device would, silently.
@MainActor
final class FileSource: SoundSource {
    private let samples: [Float]
    private let rate: Double
    private let clock: HostClock
    private let speed: Double
    private let drift: Double
    private let silent: Bool
    private let loops: Bool
    private var task: Task<Void, Never>?
    private var sound: (@Sendable (Sound) -> Void)?
    private(set) var news: (@Sendable (SourceNews) -> Void)?
    /// The file began at this time and runs on also when nobody listens, as a
    /// call does.
    private var began: Double?
    private(set) var starts = 0
    /// For tests: the next start fails.
    var refuses: RecorderProblem?
    private(set) var refusals = 0
    /// For tests: the device gives nothing.
    var hangs = false

    init(file: String?, clock: HostClock, speed: Double, drift: Double, silent: Bool, loops: Bool) {
        (samples, rate) = file.flatMap(Self.read) ?? ([], Track.rate)
        (self.clock, self.speed, self.drift, self.silent, self.loops) = (clock, speed, drift, silent, loops)
    }

    static func read(_ path: String) -> ([Float], Double)? {
        guard let f = try? AVAudioFile(forReading: URL(filePath: path)), let b = AVAudioPCMBuffer(pcmFormat: f.processingFormat, frameCapacity: AVAudioFrameCount(f.length)),
              (try? f.read(into: b)) != nil else { return nil }
        return (PCM.samples(b), f.processingFormat.sampleRate)
    }

    var health: SoundHealth { SoundHealth(playing: task != nil, heard: !silent, waiting: false) }

    func start(sound: @escaping @Sendable (Sound) -> Void, news: @escaping @Sendable (SourceNews) -> Void) throws {
        self.sound = sound
        self.news = news
        try restart()
    }

    func restart() throws {
        task?.cancel()
        task = nil
        if let refuses { refusals += 1; throw refuses }
        guard let sound, !hangs else { return }
        starts += 1
        let now = clock.now()
        let began = began ?? now
        self.began = began
        let piece = Int(rate / 20)
        let real = rate * (1 + drift / 1e6)
        task = Task.detached { [samples, rate, clock, speed, silent, loops] in
            var at = Int((now - began) * real)
            while !Task.isCancelled {
                // The samples of this piece were heard before now.
                let end = began + Double(at + piece) / real
                let wait = (end - clock.now()) / speed
                if wait > 0 { try? await Task.sleep(for: .seconds(wait)); if Task.isCancelled { return } }
                var s = [Float](repeating: 0, count: piece)
                if !silent, !samples.isEmpty {
                    for i in 0..<piece {
                        let k = loops ? (at + i) % samples.count : at + i
                        if k < samples.count { s[i] = samples[k] }
                    }
                }
                sound(Sound(samples: s, rate: rate, host: began + Double(at) / real))
                at += piece
            }
        }
    }

    func stop() {
        task?.cancel()
        task = nil
        (sound, news) = (nil, nil)
    }

    func say(_ n: SourceNews) { news?(n) }
}
