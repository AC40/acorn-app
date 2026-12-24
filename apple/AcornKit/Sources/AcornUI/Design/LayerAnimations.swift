import SwiftUI

// Animations that run for as long as a bot works, drawn with Core Animation
// layers and not with SwiftUI.
//
// A SwiftUI view that changes at every frame (`TimelineView`) makes SwiftUI
// update the window it is in. In the main window that means measuring every
// message of the open thread again, 30 times per second: measured at 40% of a
// CPU core while a bot worked, and 28% for two idle blobs. The system's
// render server plays a layer animation, so the app does nothing per frame.
// See also `PulseRing` (Components.swift) and `TangramHost` (AcornTangram).

/// A platform view that knows whether it is shown in dark mode.
class LayerHostView: PlatformView {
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
        var env = EnvironmentValues()
        env.colorScheme = isDark ? .dark : .light
        return color.resolve(in: env).cgColor
    }
}

/// Three dots that hop one after the other.
struct TypingDotsLayer: PlatformRepresentable {
    var color: Color

    final class Host: LayerHostView {
        var color = Color.gray
        private let dots = (0..<3).map { _ in CALayer() }
        private var shownDark: Bool?

        override func prepare() {
            super.prepare()
            for d in dots { rootLayer?.addSublayer(d) }
        }

        override func refresh() {
            guard window != nil else { return }
            CATransaction.begin()
            CATransaction.setDisableActions(true)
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
            CATransaction.commit()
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
                group.animations = [fade, hop]
                group.duration = 1.57
                group.repeatCount = .infinity
                group.isRemovedOnCompletion = false
                group.beginTime = now + Double(i) * 0.175
                d.opacity = 0.35
                d.add(group, forKey: "hop")
            }
        }
    }

    private func make() -> Host {
        let v = Host()
        v.color = color
        v.prepare()
        return v
    }

    #if os(macOS)
    func makeNSView(context: Context) -> Host { make() }
    func updateNSView(_ v: Host, context: Context) { v.color = color; v.refresh() }
    #else
    func makeUIView(context: Context) -> Host { make() }
    func updateUIView(_ v: Host, context: Context) { v.color = color; v.refresh() }
    #endif
}

/// A bright copy of a text, seen only through a band that moves across it.
/// Put it over the same text in a dim colour to get a moving shine.
struct ShineLayer: PlatformRepresentable {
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
            CATransaction.begin()
            CATransaction.setDisableActions(true)
            bright.frame = bounds
            band.frame = bright.bounds
            CATransaction.commit()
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

    private func make() -> Host {
        let v = Host()
        v.prepare()
        update(v)
        return v
    }

    private func update(_ v: Host) {
        v.text = text
        v.font = font
        v.color = color
        v.refresh()
    }

    #if os(macOS)
    func makeNSView(context: Context) -> Host { make() }
    func updateNSView(_ v: Host, context: Context) { update(v) }
    #else
    func makeUIView(context: Context) -> Host { make() }
    func updateUIView(_ v: Host, context: Context) { update(v) }
    #endif
}
