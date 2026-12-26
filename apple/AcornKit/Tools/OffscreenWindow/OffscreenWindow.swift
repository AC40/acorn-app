import AppKit

/// A real window far off screen, in a process that never activates: a person
/// works on the Mac that draws it.
@MainActor public enum OffscreenWindow {
    public static let origin = NSPoint(x: -32000, y: -32000)
    public static let style: NSWindow.StyleMask = [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView]

    /// Fills a new window and orders it in, behind everything.
    public static func place(_ w: NSWindow, content: NSViewController, size: CGSize, toolbar: Bool) {
        w.styleMask = style
        w.contentViewController = content
        // Closed and replaced windows (settings tabs) must not be freed by
        // AppKit while Swift still holds them, nor animate on close.
        w.isReleasedWhenClosed = false
        w.animationBehavior = .none
        if toolbar {
            w.toolbar = NSToolbar(identifier: "main")
            w.toolbarStyle = .unified
            w.titleVisibility = .hidden
        }
        w.titlebarAppearsTransparent = toolbar
        w.setContentSize(size)
        w.setFrameOrigin(origin)
        w.orderBack(nil)
    }

    private typealias CaptureFn = @convention(c) (CGRect, UInt32, UInt32, UInt32) -> Unmanaged<CGImage>?

    /// The window as the window server draws it. For our own windows this
    /// needs no Screen Recording permission.
    public static func capture(_ w: NSWindow) -> CGImage? {
        guard let sym = dlsym(UnsafeMutableRawPointer(bitPattern: -2), "CGWindowListCreateImage") else { return nil }
        // CGRectNull + including window + bounds ignore framing, best resolution.
        return unsafeBitCast(sym, to: CaptureFn.self)(.null, 8, UInt32(w.windowNumber), 1 | 8)?.takeRetainedValue()
    }

    public static func write(_ image: CGImage, to url: URL) throws {
        guard let data = NSBitmapImageRep(cgImage: image).representation(using: .png, properties: [:]) else { throw CocoaError(.fileWriteUnknown) }
        try data.write(to: url)
    }
}
