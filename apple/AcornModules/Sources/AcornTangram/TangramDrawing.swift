import CoreGraphics
import Foundation

public struct TangramColor: Hashable, Sendable {
    public var r, g, b: Double
    public init(_ r: Double, _ g: Double, _ b: Double) { self.r = r; self.g = g; self.b = b }

    public init?(hex: String) {
        let s = hex.trimmingCharacters(in: .whitespaces).drop { $0 == "#" }
        guard s.count == 6, let v = UInt32(s, radix: 16) else { return nil }
        self.init(Double(v >> 16 & 255) / 255, Double(v >> 8 & 255) / 255, Double(v & 255) / 255)
    }

    public var hex: String {
        func part(_ v: Double) -> Int { Int((max(0, min(1, v)) * 255).rounded()) }
        return String(format: "#%02X%02X%02X", part(r), part(g), part(b))
    }

    static let deep = TangramColor(0.12, 0.08, 0.09)
    static let white = TangramColor(1, 1, 1)
    static let amber = TangramColor(1, 0.67, 0.08)

    func mixed(_ o: TangramColor, _ m: Double) -> TangramColor { TangramColor(r + (o.r - r) * m, g + (o.g - g) * m, b + (o.b - b) * m) }

    func cg(_ alpha: Double = 1) -> CGColor { CGColor(srgbRed: r, green: g, blue: b, alpha: alpha) }

    public static func theme(from c: TangramColor) -> [TangramColor] {
        let light = 0.3 * c.r + 0.59 * c.g + 0.11 * c.b
        let mid = light > 0.72 ? c.mixed(.deep, light - 0.72) : light < 0.4 ? c.mixed(.white, (0.55 - light) * 0.9) : c
        var dark = mid.mixed(.deep, 0.36)
        dark = TangramColor(dark.r + (c.r - light) * 0.18, dark.g + (c.g - light) * 0.18, dark.b + (c.b - light) * 0.18)
        return [mid, dark, mid.mixed(.white, 0.58)]
    }
}

extension TangramFigure {
    public func draw(in c: CGContext, side: Double, scale: Double) { draw(in: c, side: side, scale: scale, shadows: nil) }

    public func outlines(side: Double) -> [CGPath] {
        let k = side / 2 / radius
        return order.filter { pieces[$0.rawValue].isSeen }.map { tile in
            let path = CGMutablePath()
            path.addLines(between: Tile.corners[tile.rawValue].map(pieces[tile.rawValue].at.place).map {
                CGPoint(x: side / 2 + ($0.x - center.x) * k, y: side / 2 - ($0.y - center.y) * k)
            })
            path.closeSubpath()
            return path
        }
    }

    func draw(in c: CGContext, side: Double, scale: Double, shadows: TangramShadows?) {
        let k = side / 2 / radius, small = side < 44, pixel = 1 / max(1, scale)
        let space = CGColorSpace(name: CGColorSpace.sRGB)!
        func gradient(_ colors: [CGColor], _ stops: [CGFloat], from y0: Double, to y1: Double) {
            guard let g = CGGradient(colorsSpace: space, colors: colors as CFArray, locations: stops) else { return }
            c.drawLinearGradient(g, start: CGPoint(x: 0, y: y0), end: CGPoint(x: 0, y: y1), options: [.drawsBeforeStartLocation, .drawsAfterEndLocation])
        }
        c.saveGState()
        defer { c.restoreGState() }
        c.setLineJoin(.round)
        if side >= 100 {
            c.saveGState()
            c.translateBy(x: side / 2, y: side * 0.95)
            c.scaleBy(x: 1, y: 0.13)
            let dark = TangramColor(0.16, 0.10, 0.04)
            if let g = CGGradient(colorsSpace: space, colors: [dark.cg(0.17), dark.cg(0)] as CFArray, locations: [0, 1]) {
                c.drawRadialGradient(g, startCenter: .zero, startRadius: 0, endCenter: .zero, endRadius: side * 0.36, options: [])
            }
            c.restoreGState()
        }
        c.translateBy(x: side / 2 - center.x * k, y: side / 2 + center.y * k)
        let lean = tilt * 0.1, wall = CGPoint(x: lean.x * 0.5 * k, y: 0.13 * k)

        for (z, tile) in order.enumerated() where pieces[tile.rawValue].isSeen {
            let i = tile.rawValue, depth = Double(z + 4 - order.count) * 0.7
            var p = pieces[i].at
            p.x -= lean.x * depth
            p.y -= lean.y * depth
            let place = p.place
            func at(_ q: SIMD2<Double>) -> CGPoint { let v = place(q); return CGPoint(x: v.x * k, y: -v.y * k) }
            let points = Tile.corners[i].map(at)
            let face = CGMutablePath()
            face.addLines(between: points)
            face.closeSubpath()

            let light = 0.055 * cos(p.angle * 2 - 0.8)
            let own = Pose.alertDot.contains(tile) && amber > 0.01 ? shades[i].mixed(.amber, amber) : shades[i]
            let color = light > 0 ? own.mixed(.white, light) : own.mixed(.deep, -light)

            c.saveGState()
            if shadows == nil, k * scale > 75 {
                c.translateBy(x: wall.x, y: wall.y)
                c.setShadow(offset: .zero, blur: 0.34 * k * scale, color: TangramColor(0.12, 0.07, 0.03).cg(0.42))
                c.setFillColor(color.mixed(.deep, 0.4).cg())
                c.addPath(face)
                c.fillPath()
                c.restoreGState()
                c.saveGState()
            }
            c.translateBy(x: wall.x, y: wall.y + 0.06 * k)
            let co = cos(p.angle) * p.size, sn = sin(p.angle) * p.size
            c.concatenate(CGAffineTransform(a: co * k, b: -sn * k, c: -p.flip * sn * k, d: -p.flip * co * k, tx: p.x * k, ty: -p.y * k))
            if let shadows, !small { shadows.draw(i, in: c) } else if k * scale <= 75 { TangramShadows.paint(i, in: c, steps: small ? 1 : 8) }
            c.restoreGState()

            c.setFillColor(color.mixed(.deep, 0.4).cg())
            for (j, a) in points.enumerated() {
                var a = a, b = points[(j + 1) % points.count]
                if (b.x - a.x) * wall.y < (b.y - a.y) * wall.x { swap(&a, &b) }
                c.move(to: a)
                c.addLine(to: b)
                c.addLine(to: CGPoint(x: b.x + wall.x, y: b.y + wall.y))
                c.addLine(to: CGPoint(x: a.x + wall.x, y: a.y + wall.y))
                c.closePath()
            }
            c.fillPath()

            c.saveGState()
            c.addPath(face)
            c.clip()
            let box = face.boundingBox
            gradient([color.mixed(.white, 0.17).cg(), color.mixed(.deep, 0.035).cg()], [0, 1], from: box.minY, to: box.maxY)
            c.restoreGState()
            if !small {
                c.setStrokeColor(color.mixed(.white, 0.62).cg(0.75))
                c.setLineWidth(max(pixel, 0.02 * k))
                c.addPath(face)
                c.strokePath()
            }

            for (j, e) in eyes.enumerated() where showsEyes && e.tile == i && e.shown > 0 {
                var q = at(SIMD2(e.u, e.v))
                q.x += gaze.x * 0.07 * k
                q.y -= gaze.y * 0.07 * k
                c.saveGState()
                c.addPath(face)
                c.clip()
                c.translateBy(x: q.x, y: q.y)
                drawEye(in: c, size: side / 2 * 0.092 * (small ? 1.22 : 1) * eyeLook.size * eyeSize, shown: e.shown,
                        side: j == 0 ? -1 : 1, color: color, small: small, gradient: { gradient($0, $1, from: $2, to: $3) })
                c.restoreGState()
            }
        }
    }

    private func eyePath(_ size: Double, open: Double, side: Double, y: Double = 0) -> CGPath {
        let n = 20, e = eyeLook
        var top: [CGPoint] = [], bottom: [CGPoint] = []
        for i in 0...n {
            let x = -cos(Double(i) / Double(n) * .pi), h = max(0, 1 - x * x).squareRoot()
            let mid = e.bend * (1 - x * x) - e.bend * 0.45, w = 0.25 * pow(h, 0.7)
            let low = max(-h, e.lower), high = max(min(h, e.upper - e.slope * x * side), low)
            top.append(CGPoint(x: x * size, y: -(mid + w + (high - mid - w) * open) * size + y))
            bottom.append(CGPoint(x: x * size, y: -(mid - w + (low - mid + w) * open) * size + y))
        }
        let path = CGMutablePath()
        path.addLines(between: top + bottom.reversed())
        path.closeSubpath()
        return path
    }

    private func drawEye(in c: CGContext, size: Double, shown: Double, side: Double, color: TangramColor, small: Bool,
                         gradient: ([CGColor], [CGFloat], Double, Double) -> Void) {
        let e = eyeLook
        if e.cross > 0.5 {
            let r = size * 0.8 * (e.cross * 2 - 1) * shown
            c.setLineWidth(size * 0.46)
            c.setStrokeColor(color.mixed(.deep, 0.86).cg())
            c.move(to: CGPoint(x: -r, y: -r)); c.addLine(to: CGPoint(x: r, y: r))
            c.move(to: CGPoint(x: r, y: -r)); c.addLine(to: CGPoint(x: -r, y: r))
            c.strokePath()
            return
        }
        let r = size * (1 - e.cross * 1.6) * min(1, shown * 2.5), open = e.open * blink * shown
        guard r > 0 else { return }
        let hole = eyePath(r, open: open, side: side)
        if small {
            c.setFillColor(color.mixed(.deep, 0.88).cg())
            c.addPath(hole)
            c.fillPath()
            return
        }
        c.setStrokeColor(color.mixed(.white, 0.7).cg(0.9))
        c.setLineWidth(r * 0.13)
        c.addPath(eyePath(r, open: open, side: side, y: r * 0.07))
        c.strokePath()
        c.addPath(hole)
        c.clip()
        gradient([color.mixed(.deep, 0.88).cg(), color.mixed(.deep, 0.86).cg(), color.mixed(.deep, 0.62).cg()], [0, 0.55, 1], -r, r)
        if open > 0.35 {
            let m = min(1, (open - 0.35) * 2.5)
            func dot(_ x: Double, _ y: Double, _ d: Double, _ color: CGColor) {
                c.setFillColor(color)
                c.fillEllipse(in: CGRect(x: x - d, y: y - d, width: d * 2, height: d * 2))
            }
            dot(-r * 0.26 + gaze.x * r * 0.42, -r * 0.3 - gaze.y * r * 0.4, r * 0.27, color.mixed(.white, 0.92).cg(m))
            dot(r * 0.3 + gaze.x * r * 0.3, r * 0.38 - gaze.y * r * 0.3, r * 0.12, color.mixed(.white, 0.6).cg(0.75 * m))
        }
        c.addRect(CGRect(x: -r * 2, y: -r * 2, width: r * 4, height: r * 4))
        c.addPath(eyePath(r, open: open, side: side, y: r * 0.24))
        c.setFillColor(color.mixed(.deep, 0.36).cg())
        c.fillPath(using: .evenOdd)
    }
}

final class TangramShadows {
    private static let reach = 0.24, margin = 0.3
    private let images: [CGImage?]

    init(unit: Double) {
        images = Tile.corners.indices.map { i in
            let box = Self.box(i)
            guard let c = CGContext(data: nil, width: Int((box.width * unit).rounded(.up)), height: Int((box.height * unit).rounded(.up)), bitsPerComponent: 8, bytesPerRow: 0,
                                    space: CGColorSpace(name: CGColorSpace.sRGB)!, bitmapInfo: CGImageAlphaInfo.premultipliedFirst.rawValue | CGBitmapInfo.byteOrder32Little.rawValue) else { return nil }
            c.scaleBy(x: Double(c.width) / box.width, y: Double(c.height) / box.height)
            c.translateBy(x: -box.minX, y: -box.minY)
            Self.paint(i, in: c, steps: 10)
            return c.makeImage()
        }
    }

    private static func box(_ tile: Int) -> CGRect {
        let corners = Tile.corners[tile], low = corners.reduce(corners[0], pointwiseMin) - margin, size = corners.reduce(corners[0], pointwiseMax) + margin - low
        return CGRect(x: low.x, y: low.y, width: size.x, height: size.y)
    }

    func draw(_ tile: Int, in c: CGContext) {
        guard let image = images[tile] else { return }
        c.interpolationQuality = .low
        c.draw(image, in: Self.box(tile))
    }

    /// A few wide, thin layers. Core Graphics' own blur costs far more.
    static func paint(_ tile: Int, in c: CGContext, steps: Int) {
        let ink = TangramColor(0.12, 0.07, 0.03).cg(steps == 1 ? 0.09 : 0.24 / Double(steps))
        let path = CGMutablePath()
        path.addLines(between: Tile.corners[tile].map { CGPoint(x: $0.x, y: $0.y) })
        path.closeSubpath()
        c.setLineJoin(.round)
        c.setFillColor(ink)
        c.setStrokeColor(ink)
        for j in 1...steps {
            c.setLineWidth(steps == 1 ? Self.reach : 2 * Self.reach * Double(j) / Double(steps))
            c.addPath(path)
            c.drawPath(using: .fillStroke)
        }
    }
}

final class TangramCanvas {
    let pixels: Int
    private let side: Double
    private let scale: Double
    private let context: CGContext
    private let shadows: TangramShadows?

    init?(side: Double, scale: Double) {
        pixels = Int((side * scale).rounded())
        self.side = side
        self.scale = scale
        guard pixels > 0, let c = CGContext(data: nil, width: pixels, height: pixels, bitsPerComponent: 8, bytesPerRow: 0, space: CGColorSpace(name: CGColorSpace.sRGB)!,
                                            bitmapInfo: CGImageAlphaInfo.premultipliedFirst.rawValue | CGBitmapInfo.byteOrder32Little.rawValue) else { return nil }
        context = c
        shadows = side < 44 ? nil : TangramShadows(unit: Double(pixels) / 5)
        c.translateBy(x: 0, y: CGFloat(pixels))
        c.scaleBy(x: scale, y: -scale)
    }

    func image(_ figure: TangramFigure) -> CGImage? {
        context.clear(CGRect(x: 0, y: 0, width: side, height: side))
        figure.draw(in: context, side: side, scale: scale, shadows: shadows)
        return context.makeImage()
    }
}
