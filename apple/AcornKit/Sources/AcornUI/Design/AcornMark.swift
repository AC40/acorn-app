import AcornTangram
import SwiftUI

/// The Acorn mark: the tangram acorn in the colors of the app icon. The one
/// drawing of it, used in onboarding, settings, the lock screen, the menu bar
/// window and the app icon.
struct AcornMark: View {
    static let look = AppIconChoice.acorn.mark
    var showsFace: Bool
    /// Other colors only for the other app icons.
    var look = Self.look

    init(showsFace: Bool = true) { self.showsFace = showsFace }

    init(look: TangramLook) {
        showsFace = true
        self.look = look
    }

    var body: some View {
        Canvas { gc, size in
            let side = min(size.width, size.height), scale = gc.environment.displayScale
            var figure = TangramFigure(look: look)
            figure.showsEyes = showsFace
            gc.withCGContext { c in
                c.translateBy(x: (size.width - side) / 2, y: (size.height - side) / 2)
                figure.draw(in: c, side: side, scale: scale)
            }
        }
        .aspectRatio(1, contentMode: .fit)
        .accessibilityLabel("Acorn")
        .accessibilityAddTraits(.isImage)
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
/// acorn bot on a tile, cream unless another icon was chosen.
struct AcornAppIcon: View {
    enum Style { case iOS, macOS }
    var style: Style = .iOS
    var choice: AppIconChoice = .acorn

    var body: some View {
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
                    LinearGradient(colors: choice.tile.colors, startPoint: choice.tile.start, endPoint: choice.tile.end)
                    RadialGradient(colors: [choice.tile.shine, choice.tile.shine.opacity(0)], center: UnitPoint(x: 0.3, y: 0.18), startRadius: 0, endRadius: tile * 0.7)
                    // The tangram draws its own shadow on the ground and keeps room around
                    // itself. Larger than the tile, the acorn fills 87 % of its height.
                    AcornMark(look: choice.mark)
                        .frame(width: tile * 1.03, height: tile * 1.03)
                        .offset(y: tile * 0.006)
                }
                .frame(width: tile, height: tile)
                .clipShape(RoundedRectangle(cornerRadius: style == .macOS ? tile * 0.225 : 0, style: .continuous))
                .overlay {
                    if style == .macOS {
                        RoundedRectangle(cornerRadius: tile * 0.225, style: .continuous).strokeBorder(choice.isDark ? Color.white.opacity(0.12) : Color.black.opacity(0.08), lineWidth: max(1, side * 0.002))
                    }
                }
            }
            .frame(width: geo.size.width, height: geo.size.height)
        }
    }
}
