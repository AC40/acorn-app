@preconcurrency import AVFoundation
import Accelerate
import Foundation

package struct Sound: Sendable {
    package var samples: [Float]
    package var rate: Double
    package var host: Double?

    package init(samples: [Float], rate: Double, host: Double?) {
        self.samples = samples
        self.rate = rate
        self.host = host
    }
}

package struct HostClock: Sendable {
    package var now: @Sendable () -> Double
    package init(now: @escaping @Sendable () -> Double) { self.now = now }
    package static let real = HostClock { AVAudioTime.seconds(forHostTime: mach_absolute_time()) }
}

package final class Track {
    package static let rate = 48_000.0
    static let jump = 0.06 * rate

    private var start = 0
    package private(set) var end = 0
    private var samples: [Float] = []
    private var converter: RateConverter?
    private var source = 0.0
    private var stretch = Stretch()
    private var smoothed = 0.0
    private var fresh = true
    private var suspicious = 0
    private var rate = RateMeter()

    package init() {}

    package func add(_ sound: Sound, at position: Double) {
        guard !sound.samples.isEmpty, sound.rate > 0 else { return }
        let from = rate.real(declared: sound.rate, count: sound.samples.count, position: position / Self.rate)
        if from != source {
            source = from
            converter = from == Self.rate ? nil : RateConverter(from: from, to: Self.rate)
            fresh = true
        }
        var skip = 0
        let error = position - Double(end) - stretch.waiting
        if fresh {
            skip = place(error)
        } else if abs(error) > Self.jump {
            suspicious += 1
            if suspicious >= 2 { skip = place(error) }
        } else {
            suspicious = 0
            let seconds = Double(sound.samples.count) / from
            smoothed += (error - smoothed) * min(1, seconds / 2)
        }
        var input = sound.samples
        if skip > 0 {
            let n = Int((Double(skip) * from / Self.rate).rounded())
            if n >= input.count { fresh = true; return }
            input.removeFirst(n)
        }
        if let converter { input = converter.convert(input) }
        let correction = abs(smoothed) < 0.5 ? 0 : max(-0.002, min(0.002, smoothed / (Self.rate * 10)))
        let out = stretch.process(input, step: 1 - correction)
        samples.append(contentsOf: out)
        end += out.count
    }

    private func place(_ error: Double) -> Int {
        fresh = false
        suspicious = 0
        smoothed = 0
        stretch = Stretch()
        converter?.reset()
        if error > 0 {
            let n = Int(error.rounded())
            samples.append(contentsOf: repeatElement(0, count: n))
            end += n
            return 0
        }
        return Int((-error).rounded())
    }

    package func take(to: Int) -> [Float] {
        let n = max(0, to - start)
        guard n > 0 else { return [] }
        var out = Array(samples.prefix(n))
        samples.removeFirst(out.count)
        if out.count < n {
            out.append(contentsOf: repeatElement(0, count: n - out.count))
            end = to
            fresh = true
        }
        start = to
        return out
    }

    package func reset(at position: Int) {
        samples = []
        start = position
        end = position
        fresh = true
        rate = RateMeter()
    }
}

private final class RateConverter {
    let from: Double
    private let to: Double
    private let converter: AVAudioConverter
    private let input: AVAudioFormat
    private let output: AVAudioFormat

    init?(from: Double, to: Double) {
        guard let i = AVAudioFormat(commonFormat: .pcmFormatFloat32, sampleRate: from, channels: 1, interleaved: false),
              let o = AVAudioFormat(commonFormat: .pcmFormatFloat32, sampleRate: to, channels: 1, interleaved: false),
              let c = AVAudioConverter(from: i, to: o) else { return nil }
        c.primeMethod = .none
        (self.from, self.to, converter, input, output) = (from, to, c, i, o)
    }

    func reset() { converter.reset() }

    func convert(_ samples: [Float]) -> [Float] {
        guard let from = PCM.buffer(samples, input),
              let to = AVAudioPCMBuffer(pcmFormat: output, frameCapacity: AVAudioFrameCount((Double(samples.count) * self.to / self.from).rounded(.up)) + 64) else { return [] }
        PCM.run(converter, from, to)
        return PCM.samples(to)
    }
}

package enum PCM {
    package static func buffer(_ samples: [Float], _ format: AVAudioFormat) -> AVAudioPCMBuffer? {
        guard let b = AVAudioPCMBuffer(pcmFormat: format, frameCapacity: AVAudioFrameCount(max(1, samples.count))), let to = b.floatChannelData else { return nil }
        b.frameLength = AVAudioFrameCount(samples.count)
        samples.withUnsafeBufferPointer { if let p = $0.baseAddress { to[0].update(from: p, count: samples.count) } }
        return b
    }

    package static func samples(_ buffer: AVAudioPCMBuffer) -> [Float] {
        guard let p = buffer.floatChannelData else { return [] }
        return Array(UnsafeBufferPointer(start: p[0], count: Int(buffer.frameLength)))
    }

    package static func run(_ converter: AVAudioConverter, _ from: AVAudioPCMBuffer, _ to: AVAudioPCMBuffer) {
        nonisolated(unsafe) var given = false
        nonisolated(unsafe) let from = from
        var failure: NSError?
        converter.convert(to: to, error: &failure) { _, status in
            if given { status.pointee = .noDataNow; return nil }
            given = true
            status.pointee = .haveData
            return from
        }
        if failure != nil { to.frameLength = 0 }
    }

    package static func mono(_ p: UnsafePointer<Float>, frames: Int, channels: Int, used: inout Set<Int>) -> [Float] {
        if channels == 1 { return Array(UnsafeBufferPointer(start: p, count: frames)) }
        var out = [Float](repeating: 0, count: frames)
        for c in 0..<channels {
            var peak: Float = 0
            vDSP_maxmgv(p + c, vDSP_Stride(channels), &peak, vDSP_Length(frames))
            if peak > 0.0005 { used.insert(c) }
            if peak > 0 { vDSP_vadd(out, 1, p + c, vDSP_Stride(channels), &out, 1, vDSP_Length(frames)) }
        }
        var scale = 1 / Float(max(1, used.count))
        vDSP_vsmul(out, 1, &scale, &out, 1, vDSP_Length(frames))
        return out
    }
}

struct Stretch {
    private var held: [Float] = [0]
    private var at = 1.0
    var waiting: Double { Double(held.count) - at }

    mutating func process(_ input: [Float], step: Double) -> [Float] {
        held.append(contentsOf: input)
        var out: [Float] = []
        out.reserveCapacity(input.count + 8)
        held.withUnsafeBufferPointer { x in
            let last = x.count - 2
            while true {
                let i = Int(at)
                if i >= last { break }
                let f = Float(at - Double(i))
                if f == 0 {
                    out.append(x[i])
                } else {
                    let a = x[i - 1], b = x[i], c = x[i + 1], d = x[i + 2]
                    out.append(b + 0.5 * f * (c - a + f * (2 * a - 5 * b + 4 * c - d + f * (3 * (b - c) + d - a))))
                }
                at += step
            }
        }
        let drop = min(held.count, max(0, Int(at) - 1))
        held.removeFirst(drop)
        at -= Double(drop)
        return out
    }
}

/// Some devices say another sample rate than they deliver while a headset
/// changes its mode. The time stamps tell the truth.
struct RateMeter {
    static let known: [Double] = [8000, 11025, 12000, 16000, 22050, 24000, 32000, 44100, 48000, 88200, 96000, 176_400, 192_000]
    private var declared = 0.0
    private var chosen = 0.0
    private var since: Double?
    private var count = 0
    private var guess: Double?

    mutating func real(declared d: Double, count n: Int, position: Double) -> Double {
        if d != declared { self = RateMeter(); declared = d; chosen = d }
        guard let since else { since = position; count = n; return chosen }
        let seconds = position - since
        if seconds >= 1 {
            let measured = Double(count) / seconds
            self.since = position
            count = 0
            if abs(measured / chosen - 1) < 0.03 {
                guess = nil
            } else if let near = Self.known.min(by: { abs($0 - measured) < abs($1 - measured) }), abs(near / measured - 1) < 0.015 {
                if guess == near { chosen = near; guess = nil } else { guess = near }
            } else {
                guess = nil
            }
        }
        count += n
        return chosen
    }
}
