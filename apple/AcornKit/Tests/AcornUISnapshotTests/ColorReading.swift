import SwiftUI

/// A color as it is drawn in a light or dark window. The parts go from 0 to 1.
nonisolated struct ColorReading {
    var red, green, blue, alpha: Double

    init(_ color: Color, dark: Bool = false) {
        #if os(macOS)
        var c = NSColor.clear
        NSAppearance(named: dark ? .darkAqua : .aqua)!.performAsCurrentDrawingAppearance { c = NSColor(color).usingColorSpace(.sRGB)! }
        (red, green, blue, alpha) = (c.redComponent, c.greenComponent, c.blueComponent, c.alphaComponent)
        #else
        var r: CGFloat = 0, g: CGFloat = 0, b: CGFloat = 0, a: CGFloat = 0
        UIColor(color).resolvedColor(with: UITraitCollection(userInterfaceStyle: dark ? .dark : .light)).getRed(&r, green: &g, blue: &b, alpha: &a)
        (red, green, blue, alpha) = (r, g, b, a)
        #endif
    }

    private init(_ red: Double, _ green: Double, _ blue: Double) { (self.red, self.green, self.blue, alpha) = (red, green, blue, 1) }

    /// Laid over an opaque color.
    func over(_ base: ColorReading) -> ColorReading {
        func mix(_ a: Double, _ b: Double) -> Double { a * alpha + b * (1 - alpha) }
        return ColorReading(mix(red, base.red), mix(green, base.green), mix(blue, base.blue))
    }

    /// The contrast of two opaque colors, as WCAG counts it: 1 to 21.
    func contrast(to other: ColorReading) -> Double {
        let (x, y) = (luminance, other.luminance)
        return (max(x, y) + 0.05) / (min(x, y) + 0.05)
    }

    private var luminance: Double {
        func linear(_ v: Double) -> Double { v <= 0.04045 ? v / 12.92 : pow((v + 0.055) / 1.055, 2.4) }
        return 0.2126 * linear(red) + 0.7152 * linear(green) + 0.0722 * linear(blue)
    }

    /// `#RRGGBB`, without the alpha.
    var hex: String { "#" + [red, green, blue].map { String(format: "%02X", Int(($0 * 255).rounded())) }.joined() }
}
