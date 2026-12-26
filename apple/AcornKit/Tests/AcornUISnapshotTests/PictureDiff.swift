import CoreGraphics
import Foundation
import ImageIO
import UniformTypeIdentifiers

/// The pixels of a picture: sRGB, four bytes each, the fourth unused.
nonisolated struct Picture: Equatable, Sendable {
    var width: Int, height: Int
    var bytes: [UInt8]

    init(width: Int, height: Int, gray: UInt8 = 255) {
        self.width = width
        self.height = height
        bytes = [UInt8](repeating: gray, count: width * height * 4)
    }

    init?(_ image: CGImage) {
        self.init(width: image.width, height: image.height)
        let drawn = bytes.withUnsafeMutableBytes { p in
            Self.context(p.baseAddress, image.width, image.height).map { $0.draw(image, in: CGRect(x: 0, y: 0, width: image.width, height: image.height)) } != nil
        }
        guard drawn else { return nil }
    }

    init?(png url: URL) {
        guard let source = CGImageSourceCreateWithURL(url as CFURL, nil), let image = CGImageSourceCreateImageAtIndex(source, 0, nil) else { return nil }
        self.init(image)
    }

    private static func context(_ data: UnsafeMutableRawPointer?, _ w: Int, _ h: Int) -> CGContext? {
        CGContext(data: data, width: w, height: h, bitsPerComponent: 8, bytesPerRow: w * 4, space: CGColorSpace(name: CGColorSpace.sRGB)!,
                  bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue)
    }

    /// With 64 instead of 256 steps for each color. Soft light then takes half
    /// the space, and only a change of less than 2 % can get lost.
    var coarser: Picture {
        var out = self
        out.bytes.withUnsafeMutableBytes { p in
            // A pixel at a time: the tests run without the compiler's speed.
            for at in stride(from: 0, to: p.count, by: 4) {
                let v = p.loadUnaligned(fromByteOffset: at, as: UInt32.self)
                p.storeBytes(of: v & 0xFCFC_FCFC | (v >> 6) & 0x0303_0303, toByteOffset: at, as: UInt32.self)
            }
        }
        return out
    }

    var png: Data? {
        var copy = bytes
        let image = copy.withUnsafeMutableBytes { Self.context($0.baseAddress, width, height)?.makeImage() }
        let data = NSMutableData()
        guard let image, let out = CGImageDestinationCreateWithData(data, UTType.png.identifier as CFString, 1, nil) else { return nil }
        // No filter: for flat pages with text that is a third smaller than what the system picks.
        let plain = [kCGImagePropertyPNGDictionary: [kCGImagePropertyPNGCompressionFilter: 0x08]]
        CGImageDestinationAddImage(out, image, plain as CFDictionary)
        return CGImageDestinationFinalize(out) ? data as Data : nil
    }

    mutating func fill(x: Range<Int>, y: Range<Int>, _ r: UInt8, _ g: UInt8, _ b: UInt8) {
        for v in y where v >= 0 && v < height {
            for u in x where u >= 0 && u < width {
                let i = (v * width + u) * 4
                bytes[i] = r; bytes[i + 1] = g; bytes[i + 2] = b
            }
        }
    }

    mutating func put(_ other: Picture, x: Int) {
        for y in 0..<min(height, other.height) {
            let from = y * other.width * 4, to = (y * width + x) * 4
            bytes.replaceSubrange(to..<(to + other.width * 4), with: other.bytes[from..<(from + other.width * 4)])
        }
    }
}

/// Compares two pictures of the same view.
///
/// The edges of letters and round corners may come out a little lighter or
/// darker, so a pixel is only counted when its colour is nowhere right beside
/// its place in the other picture. A soft change of colour, or a shift by one
/// pixel, passes that test: it shows in the mean colour of small squares,
/// which edges do not move.
nonisolated struct PictureDiff: Sendable {
    static let square = 8
    /// Steps of 255 a pixel may differ from the colours around its place.
    static let edge = 20
    /// Steps of 255 the mean of a square may move.
    static let mean = 2.5
    /// Stray pixels that do not count.
    static let stray = 3

    /// Pixels (their index) with a colour that was not there.
    var pixels: [Int] = []
    /// Squares (column, row) with another mean colour.
    var squares: [(x: Int, y: Int)] = []
    var sizeChanged = false

    var isSame: Bool { !sizeChanged && pixels.count <= Self.stray && squares.isEmpty }

    var words: String {
        sizeChanged ? "another size" : "\(pixels.count) pixels and \(squares.count) squares differ"
    }

    init(_ a: Picture, _ b: Picture) {
        guard a.width == b.width, a.height == b.height else { sizeChanged = true; return }
        guard a != b else { return }
        let w = a.width, h = a.height
        a.bytes.withUnsafeBufferPointer { p in
            b.bytes.withUnsafeBufferPointer { q in
                // Most rows are the same to the last bit.
                let rows = (0..<h).filter { memcmp(p.baseAddress! + $0 * w * 4, q.baseAddress! + $0 * w * 4, w * 4) != 0 }
                for y in rows {
                    for x in 0..<w {
                        let i = (y * w + x) * 4
                        guard p[i] != q[i] || p[i + 1] != q[i + 1] || p[i + 2] != q[i + 2] else { continue }
                        if Self.isNew(p, q, x, y, w, h) || Self.isNew(q, p, x, y, w, h) { pixels.append(y * w + x) }
                    }
                }
                for sy in Set(rows.map { $0 / Self.square }).sorted() {
                    for sx in 0..<((w + Self.square - 1) / Self.square) where Self.moved(p, q, sx, sy, w, h) { squares.append((sx, sy)) }
                }
            }
        }
    }

    /// The pixel of `p` has a colour that `q` does not have around that place.
    private static func isNew(_ p: UnsafeBufferPointer<UInt8>, _ q: UnsafeBufferPointer<UInt8>, _ x: Int, _ y: Int, _ w: Int, _ h: Int) -> Bool {
        for c in 0..<3 {
            var low = 255, high = 0
            for v in max(0, y - 1)...min(h - 1, y + 1) {
                for u in max(0, x - 1)...min(w - 1, x + 1) {
                    let s = Int(q[(v * w + u) * 4 + c])
                    low = min(low, s)
                    high = max(high, s)
                }
            }
            let own = Int(p[(y * w + x) * 4 + c])
            if own < low - edge || own > high + edge { return true }
        }
        return false
    }

    private static func moved(_ p: UnsafeBufferPointer<UInt8>, _ q: UnsafeBufferPointer<UInt8>, _ sx: Int, _ sy: Int, _ w: Int, _ h: Int) -> Bool {
        let xs = (sx * square)..<min(w, (sx + 1) * square), ys = (sy * square)..<min(h, (sy + 1) * square)
        // A sliver at the edge of the picture says too little.
        guard xs.count * ys.count >= square * square / 2 else { return false }
        for c in 0..<3 {
            var sum = 0
            for y in ys { for x in xs { sum += Int(p[(y * w + x) * 4 + c]) - Int(q[(y * w + x) * 4 + c]) } }
            if Double(abs(sum)) / Double(xs.count * ys.count) > mean { return true }
        }
        return false
    }

    /// Accepted, new, and the difference: the new one pale, with red where it differs.
    func sheet(_ accepted: Picture, _ new: Picture) -> Picture {
        let gap = 12
        var out = Picture(width: accepted.width + new.width * 2 + gap * 2, height: max(accepted.height, new.height), gray: 128)
        out.put(accepted, x: 0)
        out.put(new, x: accepted.width + gap)
        var marks = new
        for i in 0..<(marks.width * marks.height) {
            let sum = (0..<3).reduce(0) { $0 + Int(new.bytes[i * 4 + $1]) }
            let pale = UInt8(180 + sum / 3 * 75 / 255)
            for c in 0..<3 { marks.bytes[i * 4 + c] = pale }
        }
        let s = Self.square
        for q in squares { marks.fill(x: (q.x * s)..<((q.x + 1) * s), y: (q.y * s)..<((q.y + 1) * s), 255, 170, 160) }
        for i in pixels { marks.fill(x: (i % new.width)..<(i % new.width + 1), y: (i / new.width)..<(i / new.width + 1), 220, 20, 20) }
        out.put(marks, x: accepted.width + new.width + gap * 2)
        return out
    }
}
