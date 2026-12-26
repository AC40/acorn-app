import AcornBlob
import SwiftUI

// Animations that run for as long as a bot works, drawn with Core Animation
// layers and not with SwiftUI.
//
// A SwiftUI view that changes at every frame (`TimelineView`) makes SwiftUI
// update the window it is in. In the main window that means measuring every
// message of the open thread again, 30 times per second: measured at 40% of a
// CPU core while a bot worked, and 28% for two idle blobs. The system's
// render server plays a layer animation, so the app does nothing per frame.
// A repeating SwiftUI animation (`.repeatForever`) is no way out: it takes
// hold of every layout change of the same moment and repeats that too.
// See also `TangramHost` (AcornTangram).

#if os(macOS)
typealias PlatformView = NSView
typealias PlatformRepresentable = NSViewRepresentable
#else
typealias PlatformView = UIView
typealias PlatformRepresentable = UIViewRepresentable
#endif

/// A view that is one `LayerHostView`: it says how to fill it, the rest is here.
protocol LayerView: PlatformRepresentable {
    associatedtype Host: LayerHostView
    func update(_ host: Host)
}

extension LayerView {
    private func makeHost() -> Host {
        let host = Host(frame: .zero)
        host.prepare()
        update(host)
        return host
    }

    #if os(macOS)
    func makeNSView(context: Context) -> Host { makeHost() }
    func updateNSView(_ host: Host, context: Context) { update(host) }
    #else
    func makeUIView(context: Context) -> Host { makeHost() }
    func updateUIView(_ host: Host, context: Context) { update(host) }
    #endif
}

/// A platform view that knows whether it is shown in dark mode.
class LayerHostView: PlatformView {
    override required init(frame: CGRect) { super.init(frame: frame) }
    @available(*, unavailable) required init?(coder: NSCoder) { fatalError() }

    var isDark: Bool {
        #if os(macOS)
        return effectiveAppearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
        #else
        return traitCollection.userInterfaceStyle == .dark
        #endif
    }

    var pixelScale: CGFloat {
        #if os(macOS)
        return window?.backingScaleFactor ?? 2
        #else
        return window?.screen.scale ?? 2
        #endif
    }

    var rootLayer: CALayer? { layer }

    func prepare() {
        #if os(macOS)
        wantsLayer = true
        layer?.masksToBounds = false
        #else
        isUserInteractionEnabled = false
        backgroundColor = .clear
        #endif
    }

    /// Called when the size, the window or the appearance changed. Core
    /// Animation drops the animations of a layer that left the screen, so
    /// subclasses start them again here.
    func refresh() {}

    #if os(macOS)
    override func layout() { super.layout(); refresh() }
    override func viewDidMoveToWindow() { super.viewDidMoveToWindow(); refresh() }
    override func viewDidChangeEffectiveAppearance() { super.viewDidChangeEffectiveAppearance(); refresh() }
    #else
    override func layoutSubviews() { super.layoutSubviews(); refresh() }
    override func didMoveToWindow() { super.didMoveToWindow(); refresh() }
    override func traitCollectionDidChange(_ previous: UITraitCollection?) { super.traitCollectionDidChange(previous); refresh() }
    #endif

    func cgColor(_ color: Color) -> CGColor {
        #if os(macOS)
        var out = CGColor.clear
        effectiveAppearance.performAsCurrentDrawingAppearance { out = NSColor(color).cgColor }
        return out
        #else
        return UIColor(color).resolvedColor(with: traitCollection).cgColor
        #endif
    }

    /// Changes layers at once: Core Animation would fade each change.
    func still(_ change: () -> Void) {
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        change()
        CATransaction.commit()
    }
}

/// A ring that grows out of a status dot and fades, again and again.
struct PulseRing: LayerView {
    var color: Color
    var dot: CGFloat

    final class Host: LayerHostView {
        var color = Color.gray
        var dot: CGFloat = 8
        private let ring = CALayer()

        override func prepare() {
            super.prepare()
            ring.opacity = 0
            rootLayer?.addSublayer(ring)
        }

        override func refresh() {
            still {
                ring.bounds = CGRect(x: 0, y: 0, width: dot, height: dot)
                ring.position = CGPoint(x: bounds.midX, y: bounds.midY)
                ring.cornerRadius = dot / 2
                ring.backgroundColor = cgColor(color).copy(alpha: 0.45)
            }
            guard window != nil, ring.animation(forKey: "pulse") == nil else { return }
            let scale = CABasicAnimation(keyPath: "transform.scale")
            scale.fromValue = 1
            scale.toValue = 2.2
            let fade = CABasicAnimation(keyPath: "opacity")
            fade.fromValue = 0.8
            fade.toValue = 0
            let group = CAAnimationGroup()
            group.animations = [scale, fade]
            group.duration = 1.3
            group.repeatCount = .infinity
            group.timingFunction = CAMediaTimingFunction(name: .easeOut)
            group.isRemovedOnCompletion = false
            ring.add(group, forKey: "pulse")
        }
    }

    func update(_ host: Host) {
        host.color = color
        host.dot = dot
        host.refresh()
    }
}

/// A turning ring for work that goes on. The system's small spinner on the
/// Mac takes no colour and cannot be seen in dark.
struct SpinnerRing: View {
    var color: Color
    var size: CGFloat
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        SpinnerLayer(color: color, turns: !reduceMotion).frame(width: size, height: size).allowsHitTesting(false)
    }
}

private struct SpinnerLayer: LayerView {
    var color: Color
    var turns: Bool

    final class Host: LayerHostView {
        var color = Color.gray
        var turns = true
        private let ring = CAShapeLayer()

        override func prepare() {
            super.prepare()
            ring.fillColor = nil
            ring.lineCap = .round
            ring.strokeEnd = 0.7
            rootLayer?.addSublayer(ring)
        }

        override func refresh() {
            let side = min(bounds.width, bounds.height), line = max(1.4, side * 0.15)
            still {
                ring.bounds = CGRect(x: 0, y: 0, width: side, height: side)
                ring.position = CGPoint(x: bounds.midX, y: bounds.midY)
                ring.lineWidth = line
                ring.path = CGPath(ellipseIn: ring.bounds.insetBy(dx: line / 2, dy: line / 2), transform: nil)
                ring.strokeColor = cgColor(color)
            }
            guard turns else { return ring.removeAnimation(forKey: "turn") }
            guard window != nil, ring.animation(forKey: "turn") == nil else { return }
            let turn = CABasicAnimation(keyPath: "transform.rotation.z")
            turn.fromValue = 0
            #if os(macOS)
            turn.toValue = -2 * Double.pi   // y points up: this is clockwise
            #else
            turn.toValue = 2 * Double.pi
            #endif
            turn.duration = 1.1
            turn.repeatCount = .infinity
            turn.isRemovedOnCompletion = false
            ring.add(turn, forKey: "turn")
        }
    }

    func update(_ host: Host) {
        host.color = color
        host.turns = turns
        host.refresh()
    }
}

/// The light that runs over a placeholder while its content loads.
struct SkeletonShimmer: LayerView {
    final class Host: LayerHostView {
        private let band = CAGradientLayer()

        override func prepare() {
            super.prepare()
            band.startPoint = CGPoint(x: 0, y: 0.5)
            band.endPoint = CGPoint(x: 1, y: 0.5)
            band.locations = [-1.6, -1.3, -1]
            rootLayer?.addSublayer(band)
        }

        override func refresh() {
            still {
                band.frame = bounds
                let surface = cgColor(AcornColor.surface)
                band.colors = [0, 0.7, 0].map { surface.copy(alpha: surface.alpha * $0) ?? surface }
            }
            guard window != nil, band.animation(forKey: "sweep") == nil else { return }
            let sweep = CABasicAnimation(keyPath: "locations")
            sweep.toValue = [1.6, 1.9, 2.2]
            sweep.duration = 1.4
            sweep.repeatCount = .infinity
            sweep.isRemovedOnCompletion = false
            // The blocks of a list appear one after the other and shine together.
            sweep.beginTime = (CACurrentMediaTime() / sweep.duration).rounded(.down) * sweep.duration
            band.add(sweep, forKey: "sweep")
        }
    }

    func update(_ host: Host) { host.refresh() }
}

/// Three dots that hop one after the other.
struct TypingDotsLayer: LayerView {
    var color: Color

    final class Host: LayerHostView {
        var color = Color.gray
        private let dots = (0..<3).map { _ in CALayer() }

        override func prepare() {
            super.prepare()
            for d in dots { rootLayer?.addSublayer(d) }
        }

        override func refresh() {
            guard window != nil else { return }
            still {
                let fill = cgColor(color)
                for (i, d) in dots.enumerated() {
                    d.bounds = CGRect(x: 0, y: 0, width: 6, height: 6)
                    d.cornerRadius = 3
                    d.backgroundColor = fill
                    // Three 6 pt dots with 4 pt between them, on the lower edge.
                    #if os(macOS)
                    let y: CGFloat = isFlipped ? bounds.height - 3 : 3
                    #else
                    let y: CGFloat = bounds.height - 3
                    #endif
                    d.position = CGPoint(x: 3 + CGFloat(i) * 10, y: y)
                }
            }
            guard dots[0].animation(forKey: "hop") == nil else { return }
            #if os(macOS)
            let up: CGFloat = isFlipped ? -2 : 2
            #else
            let up: CGFloat = -2
            #endif
            let now = CACurrentMediaTime()
            for (i, d) in dots.enumerated() {
                // One hop in the first half of the period, then rest.
                let fade = CAKeyframeAnimation(keyPath: "opacity")
                fade.values = [0.35, 1, 0.35, 0.35]
                let hop = CAKeyframeAnimation(keyPath: "transform.translation.y")
                hop.values = [0, up, 0, 0]
                for a in [fade, hop] {
                    a.keyTimes = [0, 0.25, 0.5, 1]
                    a.timingFunctions = [CAMediaTimingFunction(name: .easeOut), CAMediaTimingFunction(name: .easeIn), CAMediaTimingFunction(name: .linear)]
                }
                let group = CAAnimationGroup()
                group.animations = Motion.reduced ? [fade] : [fade, hop]
                group.duration = 1.57
                group.repeatCount = .infinity
                group.isRemovedOnCompletion = false
                group.beginTime = now + Double(i) * 0.175
                d.opacity = 0.35
                d.add(group, forKey: "hop")
            }
        }
    }

    func update(_ host: Host) {
        host.color = color
        host.refresh()
    }
}

/// A bright copy of a text, seen only through a band that moves across it.
/// Put it over the same text in a dim colour to get a moving shine.
struct ShineLayer: LayerView {
    var text: String
    var font: Font
    var color: Color

    final class Host: LayerHostView {
        var text = ""
        var font = Font.body
        var color = Color.primary
        private let bright = CALayer()
        private let band = CAGradientLayer()
        private var key = ""

        override func prepare() {
            super.prepare()
            band.startPoint = CGPoint(x: 0, y: 0.5)
            band.endPoint = CGPoint(x: 1, y: 0.5)
            band.colors = [CGColor(gray: 0, alpha: 0), CGColor(gray: 0, alpha: 1), CGColor(gray: 0, alpha: 0)]
            band.locations = [-0.5, -0.25, 0]
            bright.mask = band
            bright.contentsGravity = .resize
            rootLayer?.addSublayer(bright)
        }

        override func refresh() {
            guard window != nil, bounds.width > 0 else { return }
            still {
                bright.frame = bounds
                band.frame = bright.bounds
            }
            let newKey = "\(text)|\(isDark)|\(pixelScale)|\(bounds.size)"
            if newKey != key {
                key = newKey
                // The same text, drawn once by SwiftUI in the bright colour.
                let renderer = ImageRenderer(content:
                    Text(text).font(font).foregroundStyle(color).fixedSize()
                        .frame(width: bounds.width, height: bounds.height, alignment: .leading)
                        .environment(\.colorScheme, isDark ? .dark : .light))
                renderer.scale = pixelScale
                bright.contents = renderer.cgImage
            }
            guard band.animation(forKey: "sweep") == nil else { return }
            let sweep = CABasicAnimation(keyPath: "locations")
            sweep.fromValue = [-0.5, -0.25, 0]
            sweep.toValue = [1, 1.25, 1.5]
            sweep.duration = 1.8
            sweep.repeatCount = .infinity
            sweep.isRemovedOnCompletion = false
            band.add(sweep, forKey: "sweep")
        }
    }

    func update(_ host: Host) {
        host.text = text
        host.font = font
        host.color = color
        host.refresh()
    }
}
