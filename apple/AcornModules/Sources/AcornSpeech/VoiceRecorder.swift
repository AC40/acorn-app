@preconcurrency import AVFoundation
import Foundation
import Observation

/// Records the user while they teach a server their voice. The sound stays in
/// memory and is gone when the recorder is.
@MainActor
@Observable
public final class VoiceRecorder {
    public enum Phase: Equatable, Sendable {
        case idle
        /// Permission and microphone.
        case preparing
        case recording
        /// There is enough: `sound` holds it.
        case done
    }

    public private(set) var phase: Phase = .idle
    /// The microphone, 0 to 1.
    public private(set) var level: Double = 0
    /// Seconds in which it heard something louder than the room.
    public private(set) var seconds: Double = 0
    /// Why it did not start or stopped.
    public private(set) var problem: SpeechProblem?
    /// The recording as a WAV file, once it is done.
    public private(set) var sound: Data?

    /// So much speech is enough.
    public static let enough: Double = 20
    /// It gives up after this time: nobody speaks.
    static let longest: Duration = .seconds(90)

    @ObservationIgnored private let devices: AudioDevices
    @ObservationIgnored private var input: (any DictationInput)?
    @ObservationIgnored private var tape = Tape()
    @ObservationIgnored private var meter = Meter()
    @ObservationIgnored private var run = 0
    @ObservationIgnored private var watch: Task<Void, Never>?
    @ObservationIgnored private var listener: UUID?
    @ObservationIgnored private var microphone: AudioDevice?

    public init(devices: AudioDevices = .shared) { self.devices = devices }

    /// For previews and tests of the screens around it.
    public init(phase: Phase, seconds: Double = 0, level: Double = 0, problem: SpeechProblem? = nil) {
        devices = .shared
        self.phase = phase
        self.seconds = seconds
        self.level = level
        self.problem = problem
    }

    public func start() async {
        await start(devices.hardware.makeInput(for: devices))
    }

    func start(_ input: any DictationInput) async {
        guard phase == .idle || phase == .done else { return }
        run += 1
        let mine = run
        (problem, sound, seconds, level) = (nil, nil, 0, 0)
        phase = .preparing
        let tape = Tape(), meter = Meter()
        do {
            try await devices.askForMicrophone()
            guard mine == run else { return }
            try input.start { buffer in
                meter.hear(buffer)
                tape.hear(buffer)
            } onFailure: { [weak self] error in
                if let self, mine == self.run { self.end(error) }
            }
        } catch {
            input.stop()
            if mine == run { end(error) }
            return
        }
        (self.input, self.tape, self.meter) = (input, tape, meter)
        phase = .recording
        microphone = devices.resolution(.input).device ?? devices.system(.input)
        listener = devices.listen { [weak self] in self?.changeMicrophone() }
        watchOver(mine)
    }

    /// Stops and forgets what was recorded.
    public func cancel() {
        guard phase != .idle else { return }
        end(nil)
    }

    private func end(_ error: (any Error)?) {
        close()
        sound = nil
        phase = .idle
        if let error, !(error is CancellationError) {
            problem = error as? SpeechProblem ?? .microphoneFailed(error.localizedDescription)
        }
    }

    private func close() {
        run += 1
        watch?.cancel()
        devices.stopListening(listener)
        listener = nil
        input?.stop()
        input = nil
        level = 0
    }

    private func changeMicrophone() {
        let now = devices.resolution(.input).device ?? devices.system(.input)
        guard phase == .recording, now != microphone else { return }
        microphone = now
        do { try input?.restart() } catch { end(error) }
    }

    private func watchOver(_ mine: Int) {
        let began = ContinuousClock.now
        watch = Task { [weak self] in
            while !Task.isCancelled {
                try? await Task.sleep(for: .milliseconds(50))
                guard let self, mine == self.run else { return }
                let l = self.meter.read()
                if abs(l - self.level) > 0.01 { self.level = l }
                let s = self.tape.seconds
                if s != self.seconds { self.seconds = s }
                if s >= Self.enough {
                    let sound = self.tape.wav()
                    self.close()
                    self.sound = sound
                    self.phase = .done
                    return
                }
                if ContinuousClock.now - began > Self.longest {
                    self.end(SpeechProblem.nothingHeard)
                    return
                }
            }
        }
    }
}

/// The sound so far: 16 kHz, one channel, 16 bits.
final class Tape: @unchecked Sendable {
    private let lock = NSLock()
    private var samples = Data()
    private var loud: Double = 0
    private var loudest: Float = 0
    private var converter: AVAudioConverter?
    private static let rate: Double = 16000
    private let format = AVAudioFormat(commonFormat: .pcmFormatInt16, sampleRate: Tape.rate, channels: 1, interleaved: true)

    /// Seconds that were not silent. The server looks closer.
    var seconds: Double {
        lock.lock()
        defer { lock.unlock() }
        return loud
    }

    func hear(_ buffer: AVAudioPCMBuffer) {
        lock.lock()
        defer { lock.unlock() }
        guard let format, buffer.frameLength > 0 else { return }
        if converter?.inputFormat != buffer.format {
            converter = AVAudioConverter(from: buffer.format, to: format)
            converter?.primeMethod = .none
        }
        guard let converter else { return }
        let size = AVAudioFrameCount((Double(buffer.frameLength) * format.sampleRate / buffer.format.sampleRate).rounded(.up)) + 16
        guard let to = AVAudioPCMBuffer(pcmFormat: format, frameCapacity: size) else { return }
        nonisolated(unsafe) var given = false
        nonisolated(unsafe) let from = buffer
        var failure: NSError?
        converter.convert(to: to, error: &failure) { _, status in
            if given { status.pointee = .noDataNow; return nil }
            given = true
            status.pointee = .haveData
            return from
        }
        guard failure == nil, to.frameLength > 0, let data = to.int16ChannelData else { return }
        let n = Int(to.frameLength)
        samples.append(UnsafeBufferPointer(start: data[0], count: n))
        var sum: Float = 0
        for i in 0..<n { let x = Float(data[0][i]) / 32768; sum += x * x }
        let power = sum / Float(n)
        loudest = max(loudest, power)
        if power > max(loudest * 0.01, 1e-6) { loud += Double(n) / Self.rate }
    }

    func wav() -> Data {
        lock.lock()
        defer { lock.unlock() }
        var out = Data()
        func text(_ s: String) { out.append(contentsOf: s.utf8) }
        func number<T: FixedWidthInteger>(_ n: T) { withUnsafeBytes(of: n.littleEndian) { out.append(contentsOf: $0) } }
        text("RIFF"); number(UInt32(36 + samples.count)); text("WAVEfmt ")
        number(UInt32(16)); number(UInt16(1)); number(UInt16(1))
        number(UInt32(Self.rate)); number(UInt32(Self.rate) * 2); number(UInt16(2)); number(UInt16(16))
        text("data"); number(UInt32(samples.count))
        out.append(samples)
        return out
    }
}
