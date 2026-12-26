#if os(macOS) // The pictures are made with AppKit.
import Accelerate
import AppKit
import SwiftUI

/// What a view looks like, for tests that compare two views. With
/// `ACORN_RENDER_DIR` it is also written there as a PNG, to look at.
public struct Snapshot {
    /// Red, green, blue and alpha of each point, 0 to 255.
    private let points: [Float]

    @MainActor
    public init<V: View>(of view: V, size: CGSize, name: String) throws {
        let renderer = ImageRenderer(content: view.frame(width: size.width, height: size.height))
        renderer.scale = 2
        guard let image = renderer.cgImage else { throw CocoaError(.fileWriteUnknown) }
        let width = Int(size.width), height = Int(size.height)
        var pixels = [UInt8](repeating: 0, count: width * height * 4)
        try pixels.withUnsafeMutableBytes { raw in
            guard let c = CGContext(data: raw.baseAddress, width: width, height: height, bitsPerComponent: 8, bytesPerRow: width * 4,
                                    space: CGColorSpace(name: CGColorSpace.sRGB)!, bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue) else {
                throw CocoaError(.fileWriteUnknown)
            }
            c.draw(image, in: CGRect(x: 0, y: 0, width: width, height: height))
        }
        points = vDSP.integerToFloatingPoint(pixels, floatingPointType: Float.self)
        if let folder = ProcessInfo.processInfo.environment["ACORN_RENDER_DIR"] {
            guard let png = NSBitmapImageRep(cgImage: image).representation(using: .png, properties: [:]) else { throw CocoaError(.fileWriteUnknown) }
            try FileManager.default.createDirectory(atPath: folder, withIntermediateDirectories: true)
            try png.write(to: URL(fileURLWithPath: folder).appending(path: "\(name).png"))
        }
    }

    /// Whether a person sees the same. The system draws gradients and shadows
    /// a little differently each time, by up to 3 of 255.
    public func looksLike(_ other: Snapshot) -> Bool {
        points.count == other.points.count && vDSP.maximumMagnitude(vDSP.subtract(points, other.points)) <= 8
    }
}
#endif
