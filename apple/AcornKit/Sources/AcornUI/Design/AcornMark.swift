import AcornTangram
import SwiftUI

/// The Acorn mark: a plump acorn with a textured cap and a tiny face.
/// Used in onboarding, About, the menu bar and to render the app icon.
public struct AcornMark: View {
    public var showsFace: Bool
    public var monochrome: Bool

    public init(showsFace: Bool = true, monochrome: Bool = false) {
        self.showsFace = showsFace
        self.monochrome = monochrome
    }

    public var body: some View {
        Canvas { gc, size in
            AcornMarkRenderer(showsFace: showsFace, monochrome: monochrome).draw(in: &gc, rect: CGRect(origin: .zero, size: size))
        }
        .aspectRatio(1, contentMode: .fit)
        .accessibilityLabel("Acorn")
    }
}

public struct AcornMarkRenderer {
    public var showsFace = true
    public var monochrome = false

    public init(showsFace: Bool = true, monochrome: Bool = false) {
        self.showsFace = showsFace
        self.monochrome = monochrome
    }

    func p(_ x: Double, _ y: Double, _ r: CGRect) -> CGPoint { CGPoint(x: r.minX + x * r.width, y: r.minY + y * r.height) }

    public func nutPath(_ r: CGRect) -> Path {
        var nut = Path()
        nut.move(to: p(0.215, 0.47, r))
        nut.addCurve(to: p(0.5, 0.945, r), control1: p(0.19, 0.74, r), control2: p(0.36, 0.90, r))
        nut.addCurve(to: p(0.785, 0.47, r), control1: p(0.64, 0.90, r), control2: p(0.81, 0.74, r))
        nut.closeSubpath()
        return nut
    }

    public func capPath(_ r: CGRect) -> Path {
        var cap = Path()
        cap.move(to: p(0.135, 0.495, r))
        cap.addCurve(to: p(0.5, 0.185, r), control1: p(0.105, 0.31, r), control2: p(0.29, 0.185, r))
        cap.addCurve(to: p(0.865, 0.495, r), control1: p(0.71, 0.185, r), control2: p(0.895, 0.31, r))
        cap.addCurve(to: p(0.135, 0.495, r), control1: p(0.66, 0.565, r), control2: p(0.34, 0.565, r))
        cap.closeSubpath()
        return cap
    }

    public func stemPath(_ r: CGRect) -> Path {
        var stem = Path()
        stem.move(to: p(0.475, 0.205, r))
        stem.addCurve(to: p(0.585, 0.065, r), control1: p(0.48, 0.14, r), control2: p(0.53, 0.085, r))
        stem.addCurve(to: p(0.62, 0.10, r), control1: p(0.61, 0.058, r), control2: p(0.63, 0.08, r))
        stem.addCurve(to: p(0.53, 0.215, r), control1: p(0.57, 0.13, r), control2: p(0.54, 0.17, r))
        stem.closeSubpath()
        return stem
    }

    public func draw(in gc: inout GraphicsContext, rect r: CGRect) {
        let nut = nutPath(r), cap = capPath(r), stem = stemPath(r)
        if monochrome {
            gc.fill(nut, with: .foreground)
            gc.fill(cap, with: .foreground)
            gc.fill(stem, with: .foreground)
            return
        }
        let nutTop = Color(hex: "#E39A52"), nutBottom = Color(hex: "#A9592B")
        let capTop = Color(hex: "#7A5134"), capBottom = Color(hex: "#4C2E1C")

        // Nut.
        gc.fill(nut, with: .linearGradient(Gradient(colors: [nutTop, nutBottom]), startPoint: p(0.3, 0.45, r), endPoint: p(0.65, 0.95, r)))
        gc.drawLayer { l in
            l.clip(to: nut)
            let hl = p(0.36, 0.58, r)
            let hr = r.width * 0.2
            l.fill(Path(ellipseIn: CGRect(x: hl.x - hr * 0.7, y: hl.y - hr, width: hr * 1.4, height: hr * 2)),
                   with: .radialGradient(Gradient(colors: [.white.opacity(0.42), .white.opacity(0)]), center: hl, startRadius: 0, endRadius: hr))
            // Tip.
            let tip = p(0.5, 0.955, r)
            let tr = r.width * 0.028
            l.fill(Path(ellipseIn: CGRect(x: tip.x - tr, y: tip.y - tr * 1.5, width: tr * 2, height: tr * 2.2)),
                   with: .radialGradient(Gradient(colors: [Color(hex: "#6B3416").opacity(0.7), Color(hex: "#6B3416").opacity(0)]), center: tip, startRadius: 0, endRadius: tr * 1.4))
        }

        // Shadow of the cap on the nut.
        gc.drawLayer { l in
            l.clip(to: nut)
            l.addFilter(.blur(radius: r.width * 0.02))
            l.translateBy(x: 0, y: r.height * 0.03)
            l.fill(cap, with: .color(.black.opacity(0.28)))
        }

        // Stem.
        gc.fill(stem, with: .linearGradient(Gradient(colors: [Color(hex: "#6B4428"), Color(hex: "#3F2616")]), startPoint: p(0.5, 0.06, r), endPoint: p(0.55, 0.22, r)))

        // Cap with a scaled texture.
        gc.fill(cap, with: .linearGradient(Gradient(colors: [capTop, capBottom]), startPoint: p(0.5, 0.19, r), endPoint: p(0.5, 0.55, r)))
        gc.drawLayer { l in
            l.clip(to: cap)
            let step = r.width * 0.062
            var row = 0
            var y = r.minY + r.height * 0.2
            while y < r.minY + r.height * 0.58 {
                var x = r.minX + r.width * 0.08 + (row % 2 == 0 ? 0 : step / 2)
                while x < r.maxX - r.width * 0.06 {
                    var scale = Path()
                    scale.move(to: CGPoint(x: x - step * 0.42, y: y))
                    scale.addQuadCurve(to: CGPoint(x: x + step * 0.42, y: y), control: CGPoint(x: x, y: y + step * 0.62))
                    l.stroke(scale, with: .color(Color(hex: "#2E1A0F").opacity(0.33)), style: StrokeStyle(lineWidth: max(0.5, r.width * 0.007), lineCap: .round))
                    x += step
                }
                y += step * 0.62
                row += 1
            }
            let hl = p(0.38, 0.26, r)
            let hr = r.width * 0.22
            l.fill(Path(ellipseIn: CGRect(x: hl.x - hr, y: hl.y - hr * 0.5, width: hr * 2, height: hr)),
                   with: .radialGradient(Gradient(colors: [.white.opacity(0.22), .white.opacity(0)]), center: hl, startRadius: 0, endRadius: hr))
        }
        // Cap rim.
        var rim = Path()
        rim.move(to: p(0.15, 0.50, r))
        rim.addCurve(to: p(0.85, 0.50, r), control1: p(0.34, 0.575, r), control2: p(0.66, 0.575, r))
        gc.stroke(rim, with: .color(Color(hex: "#2E1A0F").opacity(0.55)), style: StrokeStyle(lineWidth: max(0.8, r.width * 0.016), lineCap: .round))

        guard showsFace else { return }
        let ink = Color(hex: "#3A1E0E")
        for dx in [-0.095, 0.095] {
            let c = p(0.5 + dx, 0.665, r)
            let w = r.width * 0.052, h = r.width * 0.074
            gc.fill(Path(ellipseIn: CGRect(x: c.x - w / 2, y: c.y - h / 2, width: w, height: h)), with: .color(ink))
            let g = w * 0.38
            gc.fill(Path(ellipseIn: CGRect(x: c.x - w * 0.28, y: c.y - h * 0.36, width: g, height: g)), with: .color(.white.opacity(0.9)))
        }
        var smile = Path()
        smile.move(to: p(0.465, 0.735, r))
        smile.addQuadCurve(to: p(0.535, 0.735, r), control: p(0.5, 0.765, r))
        gc.stroke(smile, with: .color(ink), style: StrokeStyle(lineWidth: max(0.8, r.width * 0.014), lineCap: .round))
        for dx in [-0.16, 0.16] {
            let c = p(0.5 + dx, 0.72, r)
            let cr = r.width * 0.045
            gc.fill(Path(ellipseIn: CGRect(x: c.x - cr, y: c.y - cr * 0.6, width: cr * 2, height: cr * 1.2)),
                    with: .radialGradient(Gradient(colors: [Color(hex: "#FF6B5A").opacity(0.45), .clear]), center: c, startRadius: 0, endRadius: cr))
        }
    }
}

/// The acorn bot: the tangram acorn with open eyes, in the colors of the app icon.
public struct AcornTangramMark: View {
    static let look = TangramLook(shape: .acorn, colors: ["#E8A061", "#A9592B", "#F6D7AE"].compactMap(TangramColor.init(hex:)), seed: 2)
    @Environment(\.displayScale) private var scale

    public init() {}

    public var body: some View {
        Canvas { gc, size in
            let side = min(size.width, size.height)
            gc.translateBy(x: (size.width - side) / 2, y: (size.height - side) / 2)
            gc.withCGContext { cg in TangramFigure(look: Self.look).draw(in: cg, side: side, scale: scale) }
        }
        .aspectRatio(1, contentMode: .fit)
        .accessibilityLabel("Acorn")
    }
}

/// The app icon artwork (used by the icon renderer tool and About): the
/// acorn bot on a cream tile.
public struct AcornAppIcon: View {
    public enum Style { case iOS, macOS }
    public var style: Style

    public init(style: Style = .iOS) { self.style = style }

    public var body: some View {
        GeometryReader { geo in
            let side = min(geo.size.width, geo.size.height)
            let inset = style == .macOS ? side * 0.098 : 0
            let tile = side - inset * 2
            ZStack {
                if style == .macOS {
                    RoundedRectangle(cornerRadius: tile * 0.225, style: .continuous)
                        .fill(Color.black.opacity(0.28))
                        .frame(width: tile, height: tile)
                        .blur(radius: side * 0.012)
                        .offset(y: side * 0.01)
                }
                ZStack {
                    LinearGradient(colors: [Color(hex: "#FFF4E2"), Color(hex: "#F7D9B0")], startPoint: .top, endPoint: .bottom)
                    RadialGradient(colors: [Color.white.opacity(0.75), .clear], center: UnitPoint(x: 0.3, y: 0.18), startRadius: 0, endRadius: tile * 0.7)
                    // The tangram draws its own shadow on the ground.
                    AcornTangramMark()
                        .frame(width: tile * 0.9, height: tile * 0.9)
                        .offset(y: tile * 0.015)
                }
                .frame(width: tile, height: tile)
                .clipShape(RoundedRectangle(cornerRadius: style == .macOS ? tile * 0.225 : 0, style: .continuous))
                .overlay {
                    if style == .macOS {
                        RoundedRectangle(cornerRadius: tile * 0.225, style: .continuous).strokeBorder(Color.black.opacity(0.08), lineWidth: max(1, side * 0.002))
                    }
                }
            }
            .frame(width: geo.size.width, height: geo.size.height)
        }
    }
}
