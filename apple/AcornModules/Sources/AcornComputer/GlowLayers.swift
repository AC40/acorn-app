#if os(macOS)
import AppKit
import SwiftUI

/// The moving glow around a screen, played by the system's render server.
///
/// In SwiftUI each frame drew a circular gradient of the size of the screen
/// three times on the CPU: a whole core on the main thread, so all of Acorn
/// was slow. Here the app draws one soft frame once, and does nothing per frame.
struct MovingGlow: NSViewRepresentable {
    let colors: [Color]
    let stopped: Bool

    func makeNSView(context: Context) -> GlowHost {
        let host = GlowHost(frame: .zero)
        host.show(colors: colors, stopped: stopped)
        return host
    }

    func updateNSView(_ host: GlowHost, context: Context) { host.show(colors: colors, stopped: stopped) }
}

final class GlowHost: NSView {
    /// Turns behind the frame, which cuts it out.
    let gradient = CAGradientLayer()
    private let frameMask = CALayer()
    /// The two blurred lines, which breathe, and the sharp one, which does not.
    let soft = CALayer()
    private let line = CALayer()
    private var drawnSize = CGSize.zero

    override init(frame: CGRect) {
        super.init(frame: frame)
        wantsLayer = true
        gradient.type = .conic
        gradient.startPoint = CGPoint(x: 0.5, y: 0.5)
        gradient.endPoint = CGPoint(x: 1, y: 0.5)
        line.borderWidth = 1.5
        line.borderColor = .black
        line.cornerRadius = GlowBorder.cornerRadius
        line.cornerCurve = .continuous
        line.opacity = 0.9
        frameMask.addSublayer(soft)
        frameMask.addSublayer(line)
        layer?.addSublayer(gradient)
        layer?.mask = frameMask
    }

    required init?(coder: NSCoder) { nil }

    func show(colors: [Color], stopped: Bool) {
        // Core Animation counts the angle the other way round than SwiftUI.
        let circle = (colors + colors.prefix(1)).reversed()
        still {
            gradient.colors = circle.map { stopped ? Self.gray($0) : NSColor($0).cgColor }
            gradient.opacity = stopped ? 0.5 : 1
        }
    }

    override func layout() {
        super.layout()
        guard bounds.size != drawnSize, !bounds.isEmpty else { return }
        drawnSize = bounds.size
        still {
            // A square that covers the screen at every angle.
            let side = hypot(bounds.width, bounds.height)
            gradient.bounds = CGRect(x: 0, y: 0, width: side, height: side)
            gradient.position = CGPoint(x: bounds.midX, y: bounds.midY)
            for part in [frameMask, soft, line] { part.frame = bounds }
            // One pixel per point is enough for something blurred.
            soft.contents = ImageRenderer(content: GlowBorder.soft(.black).frame(width: bounds.width, height: bounds.height)).cgImage
        }
        play()
    }

    private func play() {
        let turn = CABasicAnimation(keyPath: "transform.rotation.z")
        turn.fromValue = 0
        turn.toValue = -2 * Double.pi
        turn.duration = 360 / GlowBorder.degreesPerSecond
        let breath = CABasicAnimation(keyPath: "opacity")
        breath.fromValue = GlowBorder.breath.lowerBound
        breath.toValue = GlowBorder.breath.upperBound
        breath.duration = .pi / GlowBorder.breathSpeed
        breath.autoreverses = true
        breath.timingFunction = CAMediaTimingFunction(name: .easeInEaseOut)
        for (animation, part) in [(turn, gradient), (breath, soft)] as [(CABasicAnimation, CALayer)] {
            animation.repeatCount = .infinity
            animation.isRemovedOnCompletion = false
            animation.preferredFrameRateRange = CAFrameRateRange(minimum: 15, maximum: 30, preferred: 30)
            part.add(animation, forKey: "glow")
        }
    }

    private func still(_ change: () -> Void) {
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        change()
        CATransaction.commit()
    }

    private static func gray(_ color: Color) -> CGColor {
        let c = color.resolve(in: EnvironmentValues())
        return CGColor(gray: CGFloat(0.2126 * c.red + 0.7152 * c.green + 0.0722 * c.blue), alpha: 1)
    }
}
#endif
