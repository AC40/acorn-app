@preconcurrency import AVFoundation

/// Brings the sound of a microphone into one format. The microphone may change
/// while it runs, and with it the format that comes in. Whoever holds this lets
/// one thread at a time use it.
struct SoundConverter {
    let format: AVAudioFormat
    private var converter: AVAudioConverter?

    init(to format: AVAudioFormat) { self.format = format }

    /// Nil when there is no sound in it, or none that can be converted.
    mutating func convert(_ buffer: AVAudioPCMBuffer) -> AVAudioPCMBuffer? {
        guard buffer.frameLength > 0 else { return nil }
        if buffer.format == format { return buffer }
        if converter?.inputFormat != buffer.format {
            converter = AVAudioConverter(from: buffer.format, to: format)
            converter?.primeMethod = .none
        }
        guard let converter else { return nil }
        let size = AVAudioFrameCount((Double(buffer.frameLength) * format.sampleRate / buffer.format.sampleRate).rounded(.up)) + 16
        guard let to = AVAudioPCMBuffer(pcmFormat: format, frameCapacity: size) else { return nil }
        nonisolated(unsafe) var given = false
        nonisolated(unsafe) let from = buffer
        var failure: NSError?
        converter.convert(to: to, error: &failure) { _, status in
            if given { status.pointee = .noDataNow; return nil }
            given = true
            status.pointee = .haveData
            return from
        }
        return failure == nil && to.frameLength > 0 ? to : nil
    }
}
