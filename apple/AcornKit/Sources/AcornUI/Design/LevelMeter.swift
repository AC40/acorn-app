import AcornKit
import SwiftUI

/// How loud a recording is: five bars for the microphone, five for the others.
///
/// It asks for the levels itself and moves layers. SwiftUI hears nothing of
/// it: ten changes a second would lay out the whole window ten times.
struct LevelMeter: PlatformRepresentable {
    /// 1: the microphone. 2: the others as well.
    var shows: Int
    var levels: () -> RecordingLevels

    final class Host: LayerHostView {
        var shows = 1
        var levels: () -> RecordingLevels = { RecordingLevels() }
        private var bars: [CALayer] = []
        private var timer: Timer?
        private static let shape: [CGFloat] = [0.55, 0.85, 1, 0.8, 0.5]

        override func refresh() {
            if bars.count != shows * 5 {
                for b in bars { b.removeFromSuperlayer() }
                bars = (0..<shows * 5).map { _ in CALayer() }
                for b in bars { rootLayer?.addSublayer(b) }
            }
            CATransaction.begin()
            CATransaction.setDisableActions(true)
            let mine = cgColor(AcornColor.accent), theirs = cgColor(AcornColor.sky)
            for (i, b) in bars.enumerated() {
                b.backgroundColor = i < 5 ? mine : theirs
                b.cornerRadius = 1.5
            }
            CATransaction.commit()
            draw()
            timer?.invalidate()
            timer = nil
            guard window != nil else { return }
            let t = Timer(timeInterval: Motion.reduced ? 0.5 : 0.1, repeats: true) { [weak self] _ in MainActor.assumeIsolated { self?.draw() } }
            RunLoop.main.add(t, forMode: .common)
            timer = t
        }

        private func draw() {
            guard bounds.height > 0 else { return }
            let l = levels()
            CATransaction.begin()
            CATransaction.setAnimationDuration(0.1)
            if Motion.reduced { CATransaction.setDisableActions(true) }
            for (i, b) in bars.enumerated() {
                // Raised at the low end: quiet speech should be seen as well.
                let level = pow(CGFloat(min(1, max(0, i < 5 ? l.me : l.others))), 0.7)
                let high = max(3, bounds.height * level * Self.shape[i % 5])
                b.bounds = CGRect(x: 0, y: 0, width: 3, height: high)
                b.position = CGPoint(x: 1.5 + CGFloat(i) * 5 + (i >= 5 ? 8 : 0), y: bounds.midY)
            }
            CATransaction.commit()
        }
    }

    private func make() -> Host {
        let v = Host()
        v.shows = shows
        v.levels = levels
        v.prepare()
        return v
    }

    private func update(_ v: Host) {
        v.levels = levels
        if v.shows != shows { v.shows = shows; v.refresh() }
    }

    #if os(macOS)
    func makeNSView(context: Context) -> Host { make() }
    func updateNSView(_ v: Host, context: Context) { update(v) }
    #else
    func makeUIView(context: Context) -> Host { make() }
    func updateUIView(_ v: Host, context: Context) { update(v) }
    #endif
}

/// A dot with a ring that grows and fades: something is recorded now.
struct PulsingDot: View {
    var color: Color
    var size: CGFloat = 8
    var body: some View {
        Circle().fill(color).frame(width: size, height: size)
            .background { if !Motion.reduced { PulseRing(color: color, dot: size).frame(width: size, height: size) } }
            .accessibilityHidden(true)
    }
}
