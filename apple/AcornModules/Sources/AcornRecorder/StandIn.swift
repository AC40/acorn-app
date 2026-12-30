@preconcurrency import AVFoundation
import Foundation
import os

public struct RecorderStandIn: Codable, Sendable {
    public var me: String?
    public var others: String?
    public var permission: RecorderPermission?
    public var soundPermission: RecorderPermission?
    public var drift: Double?
    public var speed: Double?
    public var silent: Bool?
    public var free: Int64?
    public var loops: Bool?

    public init(me: String? = nil, others: String? = nil, permission: RecorderPermission? = nil, soundPermission: RecorderPermission? = nil, drift: Double? = nil, speed: Double? = nil, silent: Bool? = nil, free: Int64? = nil, loops: Bool? = nil) {
        (self.me, self.others, self.permission, self.soundPermission, self.drift, self.speed, self.silent, self.free, self.loops) = (me, others, permission, soundPermission, drift, speed, silent, free, loops)
    }

    static let fromEnvironment: RecorderStandIn? = ProcessInfo.processInfo.environment["ACORN_RECORDER_STANDIN"].map {
        do { return try JSONDecoder().decode(RecorderStandIn.self, from: Data(contentsOf: URL(filePath: $0))) } catch { fatalError("ACORN_RECORDER_STANDIN, refusing to use the real microphone: \(error)") }
    }
}

final class StandInClock: @unchecked Sendable {
    static let slack = 0.25

    private let lock = NSLock()
    private let real: HostClock
    private let speed: Double
    private var realBefore: Double
    private var time: Double
    private var deliveredUpTo: [UUID: Double] = [:]

    init(speed: Double, real: HostClock = .real) {
        (self.real, self.speed) = (real, speed)
        let start = real.now()
        (realBefore, time) = (start, start)
    }

    private func advance() -> Double {
        let now = real.now()
        let limit = (deliveredUpTo.values.min() ?? .infinity) + Self.slack
        time = max(time, min(time + (now - realBefore) * speed, limit))
        realBefore = now
        return time
    }

    func now() -> Double { lock.withLock { advance() } }

    func waits(for playing: UUID) -> Double {
        lock.withLock {
            let now = advance()
            deliveredUpTo[playing] = now
            return now
        }
    }

    func delivered(_ playing: UUID, upTo end: Double) {
        lock.withLock {
            _ = advance()
            if deliveredUpTo[playing] != nil { deliveredUpTo[playing] = end }
        }
    }

    func waitsNoLonger(for playing: UUID) {
        lock.withLock {
            _ = advance()
            deliveredUpTo[playing] = nil
        }
    }
}

@MainActor
final class StandInHardware: RecordingHardware {
    var config: RecorderStandIn
    let clock: HostClock
    private let time: StandInClock
    var speed: Double { config.speed ?? 1 }
    private(set) var sources: [FileSource] = []
    var callSoundRefuses: RecorderProblem?

    init(_ config: RecorderStandIn) {
        self.config = config
        let time = StandInClock(speed: config.speed ?? 1)
        self.time = time
        clock = HostClock { time.now() }
    }

    func microphone(for sound: CallSound?) -> any SoundSource {
        make(FileSource(file: config.me, clock: time, speed: config.speed ?? 1, drift: config.drift ?? 0, silent: false, loops: config.loops ?? false))
    }

    func callSound(_ sound: CallSound) throws -> any SoundSource {
        let s = make(FileSource(file: config.others, clock: time, speed: config.speed ?? 1, drift: 0, silent: config.silent ?? false, loops: config.loops ?? false))
        s.refuses = callSoundRefuses
        return s
    }

    private func make(_ s: FileSource) -> FileSource { sources.append(s); return s }

    func microphonePermission(ask: Bool) async -> RecorderPermission { config.permission ?? .granted }
    func soundPermission(ask: Bool) async -> RecorderPermission { config.soundPermission ?? config.permission ?? .granted }
}

@MainActor
final class FileSource: SoundSource {
    nonisolated static let piecesPerSecond = 20.0

    private let samples: [Float]
    private let rate: Double
    private let clock: StandInClock
    private let speed: Double
    private let drift: Double
    private let silent: Bool
    private let loops: Bool
    private var task: Task<Void, Never>?
    private var playing: UUID?
    private let stall = OSAllocatedUnfairLock(initialState: 0.0)
    private var sound: (@Sendable (Sound) -> Void)?
    private(set) var news: (@Sendable (SourceNews) -> Void)?
    private(set) var began: Double?
    private(set) var starts = 0
    var refuses: RecorderProblem?
    private(set) var refusals = 0
    var hangs = false

    init(file: String?, clock: StandInClock, speed: Double, drift: Double, silent: Bool, loops: Bool) {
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
        endTask()
        if let refuses { refusals += 1; throw refuses }
        guard let sound, !hangs else { return }
        starts += 1
        let playing = UUID()
        self.playing = playing
        let now = clock.waits(for: playing)
        let began = began ?? now
        self.began = began
        let piece = Int(rate / Self.piecesPerSecond)
        let real = rate * (1 + drift / 1e6)
        task = Task.detached { [samples, rate, clock, speed, silent, loops, stall] in
            var at = Int((now - began) * real)
            while !Task.isCancelled {
                let end = began + Double(at + piece) / real
                while case let wait = (end - clock.now()) / speed, wait > 0 {
                    try? await Task.sleep(for: .seconds(max(wait, 0.001)))
                    if Task.isCancelled { return }
                }
                let late = stall.withLock { seconds in
                    defer { seconds = 0 }
                    return seconds
                }
                if late > 0 { try? await Task.sleep(for: .seconds(late)); if Task.isCancelled { return } }
                var s = [Float](repeating: 0, count: piece)
                if !silent, !samples.isEmpty {
                    for i in 0..<piece {
                        let k = loops ? (at + i) % samples.count : at + i
                        if k < samples.count { s[i] = samples[k] }
                    }
                }
                sound(Sound(samples: s, rate: rate, host: began + Double(at) / real))
                clock.delivered(playing, upTo: end)
                at += piece
            }
        }
    }

    private func endTask() {
        task?.cancel()
        if let playing { clock.waitsNoLonger(for: playing) }
        (task, playing) = (nil, nil)
    }

    func deliversLate(byRealSeconds seconds: Double) { stall.withLock { $0 = seconds } }

    func stop() {
        endTask()
        (sound, news) = (nil, nil)
    }

    func say(_ n: SourceNews) { news?(n) }
}
