#if os(macOS)
import Accelerate
import AppKit
import SwiftUI

public struct Snapshot {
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

    public func looksLike(_ other: Snapshot) -> Bool {
        points.count == other.points.count && vDSP.maximumMagnitude(vDSP.subtract(points, other.points)) <= 8
    }
}
#endif
