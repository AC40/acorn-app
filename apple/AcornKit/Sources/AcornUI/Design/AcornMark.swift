import AcornTangram
import SwiftUI

/// The Acorn mark: the tangram acorn in the colors of the app icon. The one
/// drawing of it, used in onboarding, settings, the lock screen, the menu bar
/// window and the app icon.
public struct AcornMark: View {
    static let look = TangramLook(shape: .acorn, colors: ["#E8A061", "#A9592B", "#F6D7AE"].compactMap(TangramColor.init(hex:)), seed: 2)
    public var showsFace: Bool

    public init(showsFace: Bool = true) { self.showsFace = showsFace }

    public var body: some View {
        Canvas { gc, size in
            let side = min(size.width, size.height), scale = gc.environment.displayScale
            var figure = TangramFigure(look: Self.look)
            figure.showsEyes = showsFace
            gc.withCGContext { c in
                c.translateBy(x: (size.width - side) / 2, y: (size.height - side) / 2)
                figure.draw(in: c, side: side, scale: scale)
            }
        }
        .aspectRatio(1, contentMode: .fit)
        .accessibilityLabel("Acorn")
    }
}

#if os(macOS)
/// The acorn in one color for the menu bar. The system tints it.
@MainActor enum AcornGlyph {
    static let plain = image(dot: false), waiting = image(dot: true)

    private static func image(dot: Bool) -> NSImage {
        let side = 18.0, drawn = 20.5 // the tangram keeps room for its shadow, which a glyph does not have
        let image = NSImage(size: NSSize(width: side, height: side), flipped: true) { _ in
            guard let c = NSGraphicsContext.current?.cgContext else { return false }
            func stamp(_ path: CGPath, gap: Double) {
                // Clears a line around the shape, so that it stands apart from what is behind.
                c.setBlendMode(.clear)
                c.setLineWidth(gap * 2)
                c.setLineJoin(.round)
                c.addPath(path)
                c.drawPath(using: .fillStroke)
                c.setBlendMode(.normal)
                c.setFillColor(.black)
                c.addPath(path)
                c.fillPath()
            }
            c.saveGState()
            c.translateBy(x: (side - drawn) / 2, y: (side - drawn) / 2 + 0.5)
            for path in TangramFigure(look: AcornMark.look).outlines(side: drawn) { stamp(path, gap: 0.45) }
            c.restoreGState()
            if dot { stamp(CGPath(ellipseIn: CGRect(x: side - 6.5, y: 0.5, width: 6, height: 6), transform: nil), gap: 1.2) }
            return true
        }
        image.isTemplate = true
        return image
    }
}
#endif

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
                    AcornMark()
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
