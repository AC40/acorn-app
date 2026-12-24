import CoreGraphics
import Foundation

/// Maps between screenshot pixels and global screen points.
///
/// Screenshots are of the main display, downscaled so the long edge is at most
/// `maxLongEdge` pixels (1568, the size vision models work best with). Bots give
/// click coordinates in that screenshot's pixel space; this converts them to the
/// global point coordinates CGEvent uses (origin at the top left of the main display).
public struct ScreenGeometry: Sendable, Equatable {
    public static let maxLongEdge = 1568

    /// The display in global points (as `CGDisplayBounds`).
    public var displayBounds: CGRect
    /// Native pixels per point (2 on Retina).
    public var backingScale: Double
    public var maxLongEdge: Int

    public init(displayBounds: CGRect, backingScale: Double, maxLongEdge: Int = ScreenGeometry.maxLongEdge) {
        self.displayBounds = displayBounds
        self.backingScale = backingScale
        self.maxLongEdge = maxLongEdge
    }

    /// Native pixel size of the display.
    public var nativePixelSize: (width: Int, height: Int) {
        (Int((displayBounds.width * backingScale).rounded()), Int((displayBounds.height * backingScale).rounded()))
    }

    /// Size of the screenshot image in pixels.
    public var imageSize: (width: Int, height: Int) {
        let native = nativePixelSize
        let longEdge = max(native.width, native.height)
        guard longEdge > maxLongEdge else { return native }
        let f = Double(maxLongEdge) / Double(longEdge)
        return (max(1, Int((Double(native.width) * f).rounded())), max(1, Int((Double(native.height) * f).rounded())))
    }

    /// Screenshot pixels per screen point (the `scale` in the screenshot result).
    public var imagePixelsPerPoint: Double {
        Double(imageSize.width) / displayBounds.width
    }

    /// Converts a screenshot pixel coordinate to a global screen point.
    /// Pixel centers are used, so (0,0) maps inside the first pixel; results are clamped to the display.
    public func screenPoint(imageX x: Double, imageY y: Double) -> CGPoint {
        let size = imageSize
        let sx = displayBounds.width / Double(size.width)
        let sy = displayBounds.height / Double(size.height)
        let px = displayBounds.minX + (x + 0.5) * sx
        let py = displayBounds.minY + (y + 0.5) * sy
        return CGPoint(x: min(max(px, displayBounds.minX), displayBounds.maxX - 1),
                       y: min(max(py, displayBounds.minY), displayBounds.maxY - 1))
    }

    /// Converts a global screen point to screenshot pixels.
    public func imagePoint(screen p: CGPoint) -> CGPoint {
        let size = imageSize
        return CGPoint(x: (p.x - displayBounds.minX) * Double(size.width) / displayBounds.width - 0.5,
                       y: (p.y - displayBounds.minY) * Double(size.height) / displayBounds.height - 0.5)
    }

    /// True if the coordinate is inside the screenshot (with a little tolerance for rounding).
    public func contains(imageX x: Double, imageY y: Double) -> Bool {
        let size = imageSize
        return x >= -1 && y >= -1 && x <= Double(size.width) && y <= Double(size.height)
    }
}
