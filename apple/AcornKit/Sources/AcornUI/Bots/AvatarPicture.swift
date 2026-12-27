import AcornTangram
import CoreGraphics
import Foundation

/// A picture that the user chose, made ready for an avatar: the square in its
/// middle, small, and without what cameras write into a file, such as the place.
nonisolated struct AvatarPicture: Sendable {
    var jpeg: Data
    /// A color theme that goes with it, for the tiles.
    var colors: [String]

    /// Three pixels for each point of the usual large avatar.
    static let side = 320
    /// The server takes 60 KB.
    static let maxBytes = 48 << 10

    init?(_ data: Data) {
        guard let image = ImageMarkup.decode(data, maxSide: 1600), let square = Self.square(image, side: Self.side) else { return nil }
        guard let jpeg = [0.8, 0.65, 0.5, 0.3].lazy.compactMap({ ImageMarkup.encode(square, jpeg: true, quality: $0) }).first(where: { $0.count <= Self.maxBytes }) else { return nil }
        self.jpeg = jpeg
        colors = Self.colors(square)
    }

    private static func context(_ side: Int) -> CGContext? {
        CGContext(data: nil, width: side, height: side, bitsPerComponent: 8, bytesPerRow: side * 4, space: CGColorSpace(name: CGColorSpace.sRGB)!,
                  bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue)
    }

    private static func square(_ image: CGImage, side: Int) -> CGImage? {
        guard image.width > 0, image.height > 0, let c = context(side) else { return nil }
        // Behind a picture with clear parts, such as a logo.
        c.setFillColor(CGColor(srgbRed: 1, green: 1, blue: 1, alpha: 1))
        c.fill(CGRect(x: 0, y: 0, width: side, height: side))
        let k = Double(side) / Double(min(image.width, image.height)), w = Double(image.width) * k, h = Double(image.height) * k
        c.interpolationQuality = .high
        c.draw(image, in: CGRect(x: (Double(side) - w) / 2, y: (Double(side) - h) / 2, width: w, height: h))
        return c.makeImage()
    }

    /// The strongest color of the picture, as a theme. A gray picture gives a gray one.
    static func colors(_ image: CGImage) -> [String] {
        let n = 32
        guard let c = context(n) else { return [] }
        c.interpolationQuality = .medium
        c.draw(image, in: CGRect(x: 0, y: 0, width: n, height: n))
        guard let bytes = c.data?.assumingMemoryBound(to: UInt8.self) else { return [] }
        // Twelve kinds of color, and all together for a picture without one.
        var sums = [(r: Double, g: Double, b: Double, weight: Double)](repeating: (0, 0, 0, 0), count: 13)
        for i in 0..<(n * n) {
            let r = Double(bytes[i * 4]) / 255, g = Double(bytes[i * 4 + 1]) / 255, b = Double(bytes[i * 4 + 2]) / 255
            let high = max(r, g, b), spread = high - min(r, g, b)
            func add(_ k: Int, _ w: Double) { sums[k] = (sums[k].r + r * w, sums[k].g + g * w, sums[k].b + b * w, sums[k].weight + w) }
            add(12, 1)
            guard spread > 0.08 else { continue }
            let hue = high == r ? (g - b) / spread : high == g ? 2 + (b - r) / spread : 4 + (r - g) / spread
            add(Int((hue + 6).truncatingRemainder(dividingBy: 6) * 2) % 12, spread)
        }
        let best = sums[..<12].max { $0.weight < $1.weight }!, pick = best.weight > Double(n * n) * 0.02 ? best : sums[12]
        return TangramColor.theme(from: TangramColor(pick.r / pick.weight, pick.g / pick.weight, pick.b / pick.weight)).map(\.hex)
    }
}
