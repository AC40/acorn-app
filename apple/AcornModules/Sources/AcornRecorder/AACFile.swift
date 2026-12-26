@preconcurrency import AVFoundation
import Foundation

/// One channel of sound to AAC, 64 kbit/s, in packets of 1024 samples.
package final class AACEncoder {
    static let packetSamples = 1024
    package static let bitRate = 64_000
    private let converter: AVAudioConverter
    private let input: AVAudioFormat
    private let output: AVAudioFormat

    package init() throws {
        var d = AudioStreamBasicDescription(mSampleRate: Track.rate, mFormatID: kAudioFormatMPEG4AAC, mFormatFlags: 0, mBytesPerPacket: 0, mFramesPerPacket: UInt32(Self.packetSamples), mBytesPerFrame: 0, mChannelsPerFrame: 1, mBitsPerChannel: 0, mReserved: 0)
        guard let i = AVAudioFormat(commonFormat: .pcmFormatFloat32, sampleRate: Track.rate, channels: 1, interleaved: false),
              let o = AVAudioFormat(streamDescription: &d), let c = AVAudioConverter(from: i, to: o) else {
            throw RecorderProblem.diskFailed(String(localized: "The sound could not be packed."))
        }
        c.bitRate = Self.bitRate
        (input, output, converter) = (i, o, c)
    }

    /// Samples the format puts before the first real one.
    package var priming: Int {
        let n = Int(converter.primeInfo.leadingFrames)
        return n > 0 ? n : 2112
    }

    /// Packs sound; nil closes and gives what is left.
    package func encode(_ samples: [Float]?) throws -> [Data] {
        nonisolated(unsafe) var next = try samples.map { s in
            guard let b = PCM.buffer(s, input) else { throw RecorderProblem.diskFailed(String(localized: "No memory.")) }
            return b
        }
        let ends = samples == nil
        var packets: [Data] = []
        while true {
            let out = AVAudioCompressedBuffer(format: output, packetCapacity: 64, maximumPacketSize: max(1, converter.maximumOutputPacketSize))
            var failure: NSError?
            let status = converter.convert(to: out, error: &failure) { _, status in
                if let b = next { next = nil; status.pointee = .haveData; return b }
                status.pointee = ends ? .endOfStream : .noDataNow
                return nil
            }
            if let failure { throw RecorderProblem.diskFailed(failure.localizedDescription) }
            if let d = out.packetDescriptions {
                for i in 0..<Int(out.packetCount) {
                    packets.append(Data(bytes: out.data + Int(d[i].mStartOffset), count: Int(d[i].mDataByteSize)))
                }
            }
            if status != .haveData || out.packetCount == 0 { return packets }
        }
    }

    /// A packet of silence, for a file that is shorter than the others.
    static func silence() throws -> Data {
        let e = try AACEncoder()
        let p = try e.encode([Float](repeating: 0, count: 32 * packetSamples))
        guard p.count > 8 else { throw RecorderProblem.diskFailed(String(localized: "The sound could not be packed.")) }
        return p[p.count / 2]
    }
}

/// AAC packets one after another, each with its own small header (ADTS). Such a
/// file is good up to the last whole packet, whatever happens to the app.
enum ADTS {
    static let header = 7

    static func wrap(_ packet: Data) -> Data {
        let n = packet.count + header
        // MPEG-4, no checksum; LC; 48 kHz (3); one channel.
        var d = Data([0xFF, 0xF1, 0x40 | 3 << 2, 0x40 | UInt8(n >> 11 & 3), UInt8(n >> 3 & 0xFF), UInt8(n & 7) << 5 | 0x1F, 0xFC])
        d.append(packet)
        return d
    }

    /// The packets (without headers) in a file, up to the first broken one.
    static func packets(_ d: Data) -> [Range<Int>] {
        var out: [Range<Int>] = []
        d.withUnsafeBytes { (b: UnsafeRawBufferPointer) in
            var at = 0
            while at + header <= b.count {
                guard b[at] == 0xFF, b[at + 1] & 0xF6 == 0xF0 else { break }
                let head = b[at + 1] & 1 == 1 ? 7 : 9
                let n = Int(b[at + 3] & 3) << 11 | Int(b[at + 4]) << 3 | Int(b[at + 5]) >> 5
                guard n > head, at + n <= b.count else { break }
                out.append(at + head..<at + n)
                at += n
            }
        }
        return out
    }
}

/// Writes one part while it is recorded.
final class PartWriter {
    let url: URL
    private let encoder: AACEncoder
    private let file: Int32
    private var waiting = Data()
    private var written: off_t = 0
    private var open = true

    init(url: URL) throws {
        encoder = try AACEncoder()
        self.url = url
        file = Darwin.open(url.path, O_WRONLY | O_CREAT | O_TRUNC | O_CLOEXEC, 0o600)
        if file < 0 { throw RecorderProblem.disk(NSError(domain: NSPOSIXErrorDomain, code: Int(errno))) }
        FileCare.protect(url)
    }

    deinit { if open { Darwin.close(file) } }

    var priming: Int { encoder.priming }

    func add(_ samples: [Float]) throws {
        for p in try encoder.encode(samples) { waiting.append(ADTS.wrap(p)) }
        // About a second.
        if waiting.count >= 8000 { try flush() }
    }

    func flush() throws {
        guard !waiting.isEmpty else { return }
        var done = 0
        while done < waiting.count {
            let n = waiting.withUnsafeBytes { Darwin.write(file, $0.baseAddress! + done, waiting.count - done) }
            if n < 0 {
                let code = errno
                if code == EINTR { continue }
                // No half packet: what was good stays good, and this can be tried again.
                ftruncate(file, written)
                lseek(file, written, SEEK_SET)
                throw RecorderProblem.disk(NSError(domain: NSPOSIXErrorDomain, code: Int(code)))
            }
            done += n
        }
        written += off_t(done)
        waiting.removeAll(keepingCapacity: true)
    }

    /// So that a power cut loses seconds, not minutes.
    func sync() { fsync(file) }

    func close() throws {
        defer { if open { Darwin.close(file); open = false } }
        for p in try encoder.encode(nil) { waiting.append(ADTS.wrap(p)) }
        try flush()
        fsync(file)
    }
}

enum FileCare {
    /// On the iPhone: files can be written while it is locked (after the first
    /// unlock since it started).
    static func protect(_ url: URL) {
        #if os(iOS)
        try? FileManager.default.setAttributes([.protectionKey: FileProtectionType.completeUntilFirstUserAuthentication], ofItemAtPath: url.path)
        #endif
    }

    /// Free bytes for something the user wants now.
    static func free(at url: URL) -> Int64 {
        let v = try? url.resourceValues(forKeys: [.volumeAvailableCapacityKey, .volumeAvailableCapacityForImportantUsageKey])
        let plain = Int64(v?.volumeAvailableCapacity ?? 0)
        return max(plain, v?.volumeAvailableCapacityForImportantUsage ?? 0)
    }
}
