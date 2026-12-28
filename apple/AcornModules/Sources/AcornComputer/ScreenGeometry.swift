import CoreGraphics
import Foundation

public struct ScreenGeometry: Sendable, Equatable {
    public static let maxLongEdge = 1568

    public var displayBounds: CGRect
    public var backingScale: Double
    public var maxLongEdge: Int

    public init(displayBounds: CGRect, backingScale: Double, maxLongEdge: Int = ScreenGeometry.maxLongEdge) {
        self.displayBounds = displayBounds
        self.backingScale = backingScale
        self.maxLongEdge = maxLongEdge
    }

    public var nativePixelSize: (width: Int, height: Int) {
        (Int((displayBounds.width * backingScale).rounded()), Int((displayBounds.height * backingScale).rounded()))
    }

    public var imageSize: (width: Int, height: Int) {
        let native = nativePixelSize
        let longEdge = max(native.width, native.height)
        guard longEdge > maxLongEdge else { return native }
        let f = Double(maxLongEdge) / Double(longEdge)
        return (max(1, Int((Double(native.width) * f).rounded())), max(1, Int((Double(native.height) * f).rounded())))
    }

    public var imagePixelsPerPoint: Double {
        Double(imageSize.width) / displayBounds.width
    }

    public func screenPoint(imageX x: Double, imageY y: Double) -> CGPoint {
        let size = imageSize
        let sx = displayBounds.width / Double(size.width)
        let sy = displayBounds.height / Double(size.height)
        let px = displayBounds.minX + (x + 0.5) * sx
        let py = displayBounds.minY + (y + 0.5) * sy
        return CGPoint(x: min(max(px, displayBounds.minX), displayBounds.maxX - 1),
                       y: min(max(py, displayBounds.minY), displayBounds.maxY - 1))
    }

    public func contains(imageX x: Double, imageY y: Double) -> Bool {
        let size = imageSize
        return x >= -1 && y >= -1 && x <= Double(size.width) && y <= Double(size.height)
    }
}
