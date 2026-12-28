import SwiftUI
import Testing
@testable import AcornUI
#if canImport(UIKit)
import UIKit
#else
import AppKit
#endif

enum Snapshot {
    static var platform: String {
        #if os(iOS)
        return "ios"
        #else
        return "macos"
        #endif
    }

    nonisolated static let folder = ProcessInfo.processInfo.environment["ACORN_SNAPSHOT_DIR"].map { URL(fileURLWithPath: $0) }

    static func output(_ name: String) throws -> URL {
        try #require(folder, "Set ACORN_SNAPSHOT_DIR").appendingPathComponent(platform).appendingPathComponent(name)
    }

    enum Schemes { case light, dark, both }

    static func record<V: View>(_ name: String, size: CGSize, schemes: Schemes = .both, settle: Double = 0.35, look: Look = Look(), settings: [String: String] = [:],
                                sourceLocation: SourceLocation = #_sourceLocation, @ViewBuilder _ view: () -> V) async {
        let list: [ColorScheme] = schemes == .light ? [.light] : schemes == .dark ? [.dark] : [.light, .dark]
        await look.hold { defaults in
            for (key, value) in settings { defaults.set(value, forKey: key) }
            let content = view()
            for scheme in list {
                let rooted = content
                    .environment(\.colorScheme, scheme)
                    .frame(width: size.width, height: size.height)
                    .background { if look.theme.isTranslucent { GlassStandIn() } else { AcornColor.canvas } }
                    .defaultAppStorage(defaults)
                let file = "\(name)-\(scheme == .dark ? "dark" : "light")"
                guard let image = await render(rooted, size: size, scheme: scheme, settle: settle) else {
                    Issue.record("\(file) is not drawn", sourceLocation: sourceLocation)
                    continue
                }
                #expect(!isBlank(image), "\(file) has one color only", sourceLocation: sourceLocation)
                #expect(throws: Never.self, sourceLocation: sourceLocation) { try save(image, as: file) }
            }
        }
    }

    static func save(_ image: CGImage, as name: String) throws {
        let url = try output(name + ".png")
        try FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
        try #require(ImageMarkup.encode(image, jpeg: false)).write(to: url)
    }

    static func isBlank(_ image: CGImage) -> Bool {
        let bytes = image.width * image.height * 4
        guard let c = CGContext(data: nil, width: image.width, height: image.height, bitsPerComponent: 8, bytesPerRow: image.width * 4,
                                space: CGColorSpace(name: CGColorSpace.sRGB)!, bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue), let data = c.data else { return true }
        c.draw(image, in: CGRect(x: 0, y: 0, width: image.width, height: image.height))
        return withExtendedLifetime(c) { memcmp(data, data + 4, bytes - 4) == 0 }
    }

    static func renderPure<V: View>(_ view: V, size: CGSize, scale: CGFloat = 1) -> CGImage? {
        let r = ImageRenderer(content: view.frame(width: size.width, height: size.height))
        r.scale = scale
        return r.cgImage
    }

    static func spin(_ seconds: Double) async {
        try? await Task.sleep(for: .seconds(seconds))
    }

    #if canImport(UIKit)
    static func render<V: View>(_ view: V, size: CGSize, scheme: ColorScheme, settle: Double) async -> CGImage? {
        let scene = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }.first
        let window = scene.map { UIWindow(windowScene: $0) } ?? UIWindow()
        window.frame = CGRect(origin: .zero, size: size)
        window.overrideUserInterfaceStyle = scheme == .dark ? .dark : .light
        let host = UIHostingController(rootView: view)
        host.view.frame = window.bounds
        window.rootViewController = host
        window.isHidden = false
        await spin(settle)
        host.view.setNeedsLayout()
        host.view.layoutIfNeeded()
        await spin(0.05)
        let format = UIGraphicsImageRendererFormat()
        format.scale = 3
        let image = UIGraphicsImageRenderer(bounds: window.bounds, format: format).image { _ in
            window.drawHierarchy(in: window.bounds, afterScreenUpdates: true)
        }
        window.isHidden = true
        return image.cgImage
    }
    #else
    static func render<V: View>(_ view: V, size: CGSize, scheme: ColorScheme, settle: Double) async -> CGImage? {
        _ = NSApplication.shared
        let host = NSHostingView(rootView: view)
        host.frame = CGRect(origin: .zero, size: size)
        let window = NSWindow(contentRect: host.frame, styleMask: [.borderless], backing: .buffered, defer: false)
        window.appearance = NSAppearance(named: scheme == .dark ? .darkAqua : .aqua)
        window.contentView = host
        host.layoutSubtreeIfNeeded()
        await spin(settle)
        host.layoutSubtreeIfNeeded()
        guard let rep = host.bitmapImageRepForCachingDisplay(in: host.bounds) else { return nil }
        host.cacheDisplay(in: host.bounds, to: rep)
        return rep.cgImage
    }
    #endif
}
