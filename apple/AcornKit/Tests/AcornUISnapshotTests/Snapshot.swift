import SwiftUI
import Testing
@testable import AcornUI
#if canImport(UIKit)
import UIKit
#else
import AppKit
#endif

/// Renders views to PNG files for visual review (not pixel comparison).
/// Output: $ACORN_SNAPSHOT_DIR or /tmp/acorn-snapshots/<platform>/<name>-<light|dark>.png
enum Snapshot {
    static var platform: String {
        #if os(iOS)
        return "ios"
        #else
        return "macos"
        #endif
    }

    static var outputDir: URL {
        let base = ProcessInfo.processInfo.environment["ACORN_SNAPSHOT_DIR"] ?? "/tmp/acorn-snapshots"
        let url = URL(fileURLWithPath: base).appendingPathComponent(platform)
        try? FileManager.default.createDirectory(at: url, withIntermediateDirectories: true)
        return url
    }

    enum Schemes { case light, dark, both }

    /// Hosts the view in a real window (so List, ScrollView, TextField render)
    /// and writes PNGs.
    @MainActor
    static func record<V: View>(_ name: String, size: CGSize, schemes: Schemes = .both, settle: Double = 0.35, @ViewBuilder _ view: () -> V) async {
        let content = view()
        let list: [ColorScheme] = schemes == .light ? [.light] : schemes == .dark ? [.dark] : [.light, .dark]
        for scheme in list {
            let rooted = content
                .environment(\.colorScheme, scheme)
                .frame(width: size.width, height: size.height)
                .background { if AcornTheme.current.isTranslucent { GlassStandIn() } else { AcornColor.canvas } }
            if let png = await render(rooted, size: size, scheme: scheme, settle: settle) {
                let url = outputDir.appendingPathComponent("\(name)-\(scheme == .dark ? "dark" : "light").png")
                try? png.write(to: url)
            }
        }
    }

    /// Pure SwiftUI drawing via ImageRenderer (blobs, icon artwork).
    @MainActor
    static func renderPure<V: View>(_ view: V, size: CGSize, scale: CGFloat = 2) -> Data? {
        let r = ImageRenderer(content: view.frame(width: size.width, height: size.height))
        r.scale = scale
        #if canImport(UIKit)
        return r.uiImage?.pngData()
        #else
        guard let cg = r.cgImage else { return nil }
        return NSBitmapImageRep(cgImage: cg).representation(using: .png, properties: [:])
        #endif
    }

    /// Yields the main actor so `.task` work and SwiftUI updates can run.
    @MainActor
    static func spin(_ seconds: Double) async {
        try? await Task.sleep(for: .seconds(seconds))
    }

    #if canImport(UIKit)
    @MainActor
    static func render<V: View>(_ view: V, size: CGSize, scheme: ColorScheme, settle: Double) async -> Data? {
        // Needs a host app: a window only renders when attached to a scene.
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
        return image.pngData()
    }
    #else
    @MainActor
    static func render<V: View>(_ view: V, size: CGSize, scheme: ColorScheme, settle: Double) async -> Data? {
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
        return rep.representation(using: .png, properties: [:])
    }
    #endif
}
