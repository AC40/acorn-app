@preconcurrency import AVFoundation
import Foundation
@testable import AcornRecorder

/// A folder that goes away with the test.
final class Scratch: Sendable {
    let url: URL
    let store: RecordingStore
    init() {
        url = FileManager.default.temporaryDirectory.appending(path: "acornrecorder-\(UUID().uuidString)")
        try! FileManager.default.createDirectory(at: url, withIntermediateDirectories: true)
        store = RecordingStore(directory: url.appending(path: "Recordings"))
    }
    deinit { try? FileManager.default.removeItem(at: url) }
}

func sine(_ hz: Double, seconds: Double, rate: Double = 48000, loud: Double = 0.3) -> [Float] {
    (0..<Int(seconds * rate)).map { Float(loud * sin(2 * .pi * hz * Double($0) / rate)) }
}

func read(_ url: URL) throws -> [Float] {
    // As a player does: AVAudioFile does not know the exact end.
    let asset = AVURLAsset(url: url)
    let r = try AVAssetReader(asset: asset)
    let o = AVAssetReaderTrackOutput(track: asset.tracks(withMediaType: .audio)[0], outputSettings: [
        AVFormatIDKey: kAudioFormatLinearPCM, AVLinearPCMBitDepthKey: 32, AVLinearPCMIsFloatKey: true, AVLinearPCMIsNonInterleaved: false, AVLinearPCMIsBigEndianKey: false,
    ])
    r.add(o)
    r.startReading()
    var out: [Float] = []
    while let s = o.copyNextSampleBuffer(), let b = s.dataBuffer { try b.withContiguousStorage { out += $0.bindMemory(to: Float.self) } }
    return out
}

func rms(_ x: some Collection<Float>) -> Double {
    x.isEmpty ? 0 : (x.reduce(0.0) { $0 + Double($1 * $1) } / Double(x.count)).squareRoot()
}

/// How often the wave goes up through zero in a second.
func pitch(_ x: ArraySlice<Float>, rate: Double = 48000) -> Double {
    var n = 0
    for (a, b) in zip(x, x.dropFirst()) where a < 0 && b >= 0 { n += 1 }
    return Double(n) * rate / Double(x.count)
}

func wav(_ samples: [Float], rate: Double = 48000, to url: URL) throws {
    let f = AVAudioFormat(commonFormat: .pcmFormatFloat32, sampleRate: rate, channels: 1, interleaved: false)!
    let file = try AVAudioFile(forWriting: url, settings: f.settings)
    try file.write(from: PCM.buffer(samples, f)!)
}

func words(_ text: String, from: Double, step: Double = 0.3) -> [HeardWord] {
    text.split(separator: " ").enumerated().map { HeardWord(raw: ($0.offset == 0 ? "" : " ") + $0.element, start: from + Double($0.offset) * step, end: from + Double($0.offset) * step + 0.25) }
}

@MainActor
func until(_ seconds: Double = 30, _ done: () -> Bool) async -> Bool {
    let end = Date().addingTimeInterval(seconds)
    while Date() < end { if done() { return true }; try? await Task.sleep(for: .milliseconds(20)) }
    return done()
}
