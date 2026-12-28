@preconcurrency import AVFoundation
import Foundation

public final class Meter: @unchecked Sendable {
    private let lock = NSLock()
    private let curve: Double
    private var value: Double = 0

    public init(curve: Double = 1) { self.curve = curve }

    public func hear(_ buffer: AVAudioPCMBuffer) {
        let n = Int(buffer.frameLength)
        guard n > 0 else { return }
        var sum: Float = 0
        if let data = buffer.floatChannelData {
            for i in 0..<n { sum += data[0][i] * data[0][i] }
        } else if let data = buffer.int16ChannelData {
            for i in 0..<n { let v = Float(data[0][i]) / 32768; sum += v * v }
        } else { return }
        let db = 10 * log10(max(sum / Float(n), 1e-10))
        let level = pow(Double(min(max((db + 55) / 43, 0), 1)), curve)
        lock.withLock { value = max(level, value * 0.7) }
    }

    public func read() -> Double {
        lock.withLock {
            defer { value *= 0.85 }
            return value
        }
    }
}
