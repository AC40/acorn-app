#if os(macOS)
import AppKit
import CoreGraphics
import Foundation
@preconcurrency import ScreenCaptureKit
import UniformTypeIdentifiers

enum ScreenCapture {
    /// Geometry of the main display (the one with the menu bar).
    static func mainDisplayGeometry() -> ScreenGeometry {
        let id = CGMainDisplayID()
        let bounds = CGDisplayBounds(id)
        var scale = 1.0
        if let mode = CGDisplayCopyDisplayMode(id), bounds.width > 0 {
            scale = Double(mode.pixelWidth) / bounds.width
        }
        return ScreenGeometry(displayBounds: bounds, backingScale: scale)
    }

    /// The displays and windows that can be captured.
    static func content(withoutDesktop: Bool, onScreenOnly: Bool) async throws -> SCShareableContent {
        guard ComputerPermissions.screenRecording else { throw ComputerPermissions.screenRecordingError() }
        do {
            return try await SCShareableContent.excludingDesktopWindows(withoutDesktop, onScreenWindowsOnly: onScreenOnly)
        } catch {
            throw ComputerError(.screenRecordingDenied, "macOS refused the screenshot: \(error.localizedDescription)",
                                hint: ComputerPermissions.screenRecordingError().hint)
        }
    }

    /// In the order a person sees them, as `ui_tree` counts them. Hidden ones come last.
    static func frontFirst(_ windows: [SCWindow]) -> [SCWindow] {
        let list = CGWindowListCopyWindowInfo([.optionOnScreenOnly, .excludeDesktopElements], kCGNullWindowID) as? [[String: Any]] ?? []
        let order = list.compactMap { $0[kCGWindowNumber as String] as? CGWindowID }
        let front = order.compactMap { id in windows.first { $0.windowID == id } }
        return front + windows.filter { !order.contains($0.windowID) }
    }

    /// Captures the main display at the screenshot size, without the given windows (our overlays).
    static func captureMainDisplay(geometry: ScreenGeometry, excludingWindowIDs: Set<CGWindowID>) async throws -> CGImage {
        let content = try await content(withoutDesktop: false, onScreenOnly: true)
        let mainID = CGMainDisplayID()
        // Coordinates belong to the main display, so a picture of another one would mislead.
        guard let display = content.displays.first(where: { $0.displayID == mainID }) else {
            throw ComputerError(.failed, "The main display was not found to capture.")
        }
        let excluded = content.windows.filter { excludingWindowIDs.contains($0.windowID) }
        let filter = SCContentFilter(display: display, excludingWindows: excluded)
        let config = SCStreamConfiguration()
        let size = geometry.imageSize
        config.width = size.width
        config.height = size.height
        config.showsCursor = true
        config.scalesToFit = true
        config.captureResolution = .best
        do {
            return try await SCScreenshotManager.captureImage(contentFilter: filter, configuration: config)
        } catch {
            throw ComputerError(.failed, "The screenshot failed: \(error.localizedDescription)")
        }
    }

    static func pngData(_ image: CGImage) throws -> Data {
        let data = NSMutableData()
        guard let dest = CGImageDestinationCreateWithData(data, UTType.png.identifier as CFString, 1, nil) else {
            throw ComputerError(.failed, "Could not encode the screenshot.")
        }
        CGImageDestinationAddImage(dest, image, nil)
        guard CGImageDestinationFinalize(dest) else { throw ComputerError(.failed, "Could not encode the screenshot.") }
        return data as Data
    }
}
#endif
