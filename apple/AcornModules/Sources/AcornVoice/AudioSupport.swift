@preconcurrency import AVFoundation
import Foundation

/// Audio levels for the UI (LiveKit has its own `AudioLevel`).
public enum VoiceLevel {
    /// Root mean square of the first channel, in dBFS (-160 for silence).
    public static func rmsDecibels(_ buffer: AVAudioPCMBuffer) -> Float {
        rmsDecibels(buffer, from: 0, count: Int(buffer.frameLength))
    }

    public static func rmsDecibels(_ buffer: AVAudioPCMBuffer, from start: Int, count: Int) -> Float {
        let n = min(count, Int(buffer.frameLength) - start)
        guard n > 0 else { return -160 }
        var sum: Double = 0
        if let data = buffer.floatChannelData {
            let p = data[0] + start
            for i in 0..<n { let v = Double(p[i]); sum += v * v }
        } else if let data = buffer.int16ChannelData {
            let p = data[0] + start
            for i in 0..<n { let v = Double(p[i]) / 32768; sum += v * v }
        } else if let data = buffer.int32ChannelData {
            let p = data[0] + start
            for i in 0..<n { let v = Double(p[i]) / 2_147_483_648; sum += v * v }
        } else {
            return -160
        }
        let rms = (sum / Double(n)).squareRoot()
        return rms > 0 ? Float(20 * log10(rms)) : -160
    }

    /// Maps dBFS to 0...1 for UI. -55 dB and below is 0, -12 dB and above is 1, with a soft curve.
    public static func normalized(_ db: Float, floor: Float = -55, ceiling: Float = -12) -> Double {
        let x = Double((db - floor) / (ceiling - floor))
        let clamped = min(max(x, 0), 1)
        return pow(clamped, 1.4)
    }
}
