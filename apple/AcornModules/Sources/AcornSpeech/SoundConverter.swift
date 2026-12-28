@preconcurrency import AVFoundation

struct SoundConverter {
    let format: AVAudioFormat
    private var converter: AVAudioConverter?

    init(to format: AVAudioFormat) { self.format = format }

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
