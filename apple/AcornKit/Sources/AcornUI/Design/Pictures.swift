import ImageIO
import SwiftUI
#if canImport(UIKit)
import UIKit
#else
import AppKit
#endif

/// Pictures decoded at the size they are shown, away from the main thread. A
/// 12 megapixel photo costs 48 MB at full size and 2 MB as a thumbnail.
enum Pictures {
    struct Picture: @unchecked Sendable {
        var image: Image
        var cg: CGImage?
        var pixels: CGSize
        var aspect: CGFloat { pixels.height > 0 ? pixels.width / pixels.height : 1 }
    }

    /// nil when the data is no picture the system knows.
    nonisolated static func decode(_ data: Data, maxPixel: CGFloat) -> Picture? {
        guard let source = CGImageSourceCreateWithData(data as CFData, [kCGImageSourceShouldCache: false] as CFDictionary),
              CGImageSourceGetCount(source) > 0 else { return vector(data) }
        let options: [CFString: Any] = [
            kCGImageSourceCreateThumbnailFromImageAlways: true, kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceShouldCacheImmediately: true, kCGImageSourceThumbnailMaxPixelSize: maxPixel,
        ]
        guard let cg = CGImageSourceCreateThumbnailAtIndex(source, 0, options as CFDictionary) else { return vector(data) }
        return Picture(image: Image(decorative: cg, scale: 1), cg: cg, pixels: CGSize(width: cg.width, height: cg.height))
    }

    /// SVG and the like, which ImageIO does not read (the Mac can draw them).
    nonisolated private static func vector(_ data: Data) -> Picture? {
        #if os(macOS)
        guard let ns = NSImage(data: data), ns.size.width > 0, ns.size.height > 0 else { return nil }
        return Picture(image: Image(nsImage: ns), cg: ns.cgImage(forProposedRect: nil, context: nil, hints: nil), pixels: ns.size)
        #else
        return nil
        #endif
    }

    private static let cache: NSCache<NSString, Box> = {
        let c = NSCache<NSString, Box>()
        c.totalCostLimit = 160 << 20
        return c
    }()
    private final class Box { let picture: Picture; init(_ p: Picture) { picture = p } }
    /// Kept when a picture leaves the cache, so that its place keeps its size.
    private static var aspects: [String: CGFloat] = [:]
    private static var loading: [String: Task<Picture?, Never>] = [:]

    private static func key(_ url: String, _ maxPixel: CGFloat, _ api: APIClient) -> String { "\(api.baseURL.absoluteString)|\(url)|\(Int(maxPixel))" }

    static func cached(_ url: String, maxPixel: CGFloat, api: APIClient) -> Picture? { cache.object(forKey: key(url, maxPixel, api) as NSString)?.picture }
    static func aspect(_ url: String) -> CGFloat? { aspects[url] }

    /// A picture of the server; nil when it cannot be loaded or is none.
    static func load(_ url: String, maxPixel: CGFloat, api: APIClient, keep: Bool = true) async -> Picture? {
        let key = key(url, maxPixel, api)
        if let hit = cache.object(forKey: key as NSString) { return hit.picture }
        if let running = loading[key] { return await running.value }
        let task = Task { () -> Picture? in
            guard let data = try? await api.download(serverPath: url) else { return nil }
            return await Task.detached(priority: .userInitiated) { decode(data, maxPixel: maxPixel) }.value
        }
        loading[key] = task
        let picture = await task.value
        loading[key] = nil
        if let picture, keep {
            cache.setObject(Box(picture), forKey: key as NSString, cost: Int(picture.pixels.width * picture.pixels.height * 4))
            aspects[url] = picture.aspect
        }
        return picture
    }
}
