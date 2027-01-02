import QuartzCore

final class NewWordsMask {
    let layer = CALayer()
    static let fadeTime = 0.3
    private static let overhang: CGFloat = 40
    private let rest = CAShapeLayer()
    private var fading: [(layer: CALayer, until: Double)] = []

    init() {
        layer.addSublayer(rest)
        rest.fillColor = CGColor(gray: 0, alpha: 1)
    }

    var isDone: Bool { fading.allSatisfy { $0.until <= CACurrentMediaTime() } }

    func show(_ new: [CGRect], in size: CGSize) {
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        defer { CATransaction.commit() }
        let now = CACurrentMediaTime()
        for old in fading where old.until <= now { old.layer.removeFromSuperlayer() }
        fading.removeAll { $0.until <= now }
        layer.frame = CGRect(origin: .zero, size: size)
        for place in new {
            let word = CALayer()
            word.backgroundColor = CGColor(gray: 0, alpha: 1)
            word.frame = place.integral
            let fade = CABasicAnimation(keyPath: "opacity")
            fade.fromValue = 0
            fade.toValue = 1
            fade.duration = Self.fadeTime
            fade.timingFunction = CAMediaTimingFunction(name: .easeOut)
            word.add(fade, forKey: nil)
            layer.addSublayer(word)
            fading.append((word, now + Self.fadeTime))
        }
        let holes = CGMutablePath()
        for word in fading { holes.addRect(word.layer.frame) }
        rest.path = CGPath(rect: layer.bounds.insetBy(dx: -Self.overhang, dy: -Self.overhang), transform: nil).subtracting(holes)
    }
}
