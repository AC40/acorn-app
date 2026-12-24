#if os(macOS)
@preconcurrency import AVFoundation
import Foundation

/// For Tools/RecorderCheck: looks at the devices of the real Mac.
package enum MacCheck {
    /// The apps that use sound now, and what `CallWatcher` thinks of them.
    package static func processes() -> [String] {
        AudioProcess.all().map { p in
            "\(p.input ? "mic" : "   ") \(p.output ? "plays" : "     ") \(p.app) “\(p.name)” \(CallApps.call(app: p.app, name: p.name).map { $0.isBrowser ? "browser" : "calls" } ?? "")"
        }.sorted()
    }

    /// Plays a file; waits first until the muted tap of the parent is there.
    package static func play(_ path: String) async throws {
        let file = try AVAudioFile(forReading: URL(filePath: path))
        let engine = AVAudioEngine(), player = AVAudioPlayerNode()
        engine.attach(player)
        engine.connect(player, to: engine.mainMixerNode, format: file.processingFormat)
        // Opens the output with silence, so that this process can be tapped.
        try engine.start()
        try await Task.sleep(for: .seconds(4))
        player.play()
        await player.scheduleFile(file, at: nil)
        engine.stop()
    }

    /// Hears a second process of this program through a muted tap.
    @MainActor
    package static func tap(_ path: String) async throws -> String {
        let child = Process()
        child.executableURL = Bundle.main.executableURL
        child.arguments = ["play", path]
        try child.run()
        defer { child.terminate() }
        let source = CallSoundTap(.app("test"), test: child.processIdentifier)
        let heard = Heard()
        try source.start(sound: { heard.add($0) }, news: { _ in })
        try await Task.sleep(for: .seconds(3))
        guard source.health.playing, !source.health.waiting else { return "The second process did not open its sound." }
        while child.isRunning { try await Task.sleep(for: .milliseconds(200)) }
        source.stop()
        return heard.report()
    }

    private final class Heard: @unchecked Sendable {
        private let lock = NSLock()
        private var count = 0, rate = 0.0, peak: Float = 0, first: Double?, last = 0.0
        func add(_ s: Sound) {
            lock.withLock {
                count += s.samples.count
                rate = s.rate
                peak = max(peak, s.samples.map(abs).max() ?? 0)
                first = first ?? s.host
                last = (s.host ?? 0) + Double(s.samples.count) / s.rate
            }
        }
        func report() -> String { lock.withLock { "\(count) samples at \(rate) Hz in \(last - (first ?? 0)) s, loudest \(peak)" } }
    }
}
#endif
