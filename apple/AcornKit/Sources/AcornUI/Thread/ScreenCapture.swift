#if os(macOS)
import AppKit
@preconcurrency import ScreenCaptureKit
import SwiftUI

@MainActor
public enum ScreenGrab {
    enum Kind: String, Identifiable, Sendable {
        case window, area
        var id: String { rawValue }
        var title: String { self == .window ? String(localized: "Capture a Window") : String(localized: "Capture Part of the Screen") }
    }

    public static var previewAllowed: Bool?
    public static var previewPicture: CGImage?

    static var isAllowed: Bool { previewAllowed ?? CGPreflightScreenCaptureAccess() }

    static func request() { if previewAllowed == nil { _ = CGRequestScreenCaptureAccess() } }

    static func openSettings() {
        guard let url = URL(string: "x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture") else { return }
        NSWorkspace.shared.open(url)
    }

    static func arguments(_ kind: Kind, to path: String) -> [String] {
        ["-i", "-o", "-x", kind == .window ? "-w" : "-s", "-t", "png", path]
    }

    static func take(_ kind: Kind) async throws -> Data? {
        let url = FileManager.default.temporaryDirectory.appendingPathComponent("acorn-capture-\(UUID().uuidString).png")
        defer { try? FileManager.default.removeItem(at: url) }
        let p = Process()
        p.executableURL = URL(fileURLWithPath: "/usr/sbin/screencapture")
        p.arguments = arguments(kind, to: url.path)
        try await withCheckedThrowingContinuation { (c: CheckedContinuation<Void, any Error>) in
            p.terminationHandler = { _ in c.resume() }
            do { try p.run() } catch {
                p.terminationHandler = nil
                c.resume(throwing: AcornError(code: "capture", message: String(localized: "Couldn't start the screenshot."), hint: String(localized: "Take it with ⇧⌘4 and drop the file here.")))
            }
        }
        return try? Data(contentsOf: url)
    }

    static func takeDisplay(under point: NSPoint, without panels: [CGWindowID]) async throws -> Data {
        guard let screen = NSScreen.containing(point), let id = screen.displayID else { throw failed }
        let image = try await picture(of: id, scale: screen.backingScaleFactor, without: panels)
        guard let data = await Task.detached(operation: { ImageMarkup.encode(image, jpeg: false) }).value else { throw failed }
        return data
    }

    static func picture(of display: CGDirectDisplayID, scale: CGFloat, without panels: [CGWindowID]) async throws -> CGImage {
        if let previewPicture { return previewPicture }
        let content: SCShareableContent, image: CGImage
        do {
            content = try await SCShareableContent.excludingDesktopWindows(false, onScreenWindowsOnly: true)
            guard let shown = content.displays.first(where: { $0.displayID == display }) else { throw failed }
            let own = content.windows.filter { $0.owningApplication?.processID == getpid() }
                .map { CoveringWindow(id: $0.windowID, layer: $0.windowLayer, frame: $0.frame) }
            let left = CoveringWindow.belonging(to: panels, in: own)
            let config = SCStreamConfiguration(), size = pixels(of: CGDisplayBounds(display).size, scale: scale)
            config.width = size.width
            config.height = size.height
            config.showsCursor = false
            config.captureResolution = .best
            image = try await SCScreenshotManager.captureImage(
                contentFilter: SCContentFilter(display: shown, excludingWindows: content.windows.filter { left.contains($0.windowID) }), configuration: config)
        } catch { throw failed }
        guard image.width > 1, image.height > 1 else { throw failed }
        return image
    }

    nonisolated static func pixels(of size: CGSize, scale: CGFloat) -> (width: Int, height: Int) {
        (Int((size.width * scale).rounded()), Int((size.height * scale).rounded()))
    }

    static var failed: AcornError {
        AcornError(code: "capture", message: String(localized: "macOS gave no picture of the screen."),
                   hint: String(localized: "Check in System Settings › Privacy & Security › Screen & System Audio Recording that Acorn is on, then try again."))
    }

    static func name(at date: Date = Date()) -> String {
        "Screenshot " + date.formatted(.verbatim("\(hour: .twoDigits(clock: .twentyFourHour, hourCycle: .zeroBased)).\(minute: .twoDigits).\(second: .twoDigits)",
                                                 timeZone: .current, calendar: .current)) + ".png"
    }
}

nonisolated struct CoveringWindow: Equatable, Sendable {
    var id: CGWindowID
    var layer: Int
    var frame: CGRect

    static func belonging(to panels: [CGWindowID], in own: [CoveringWindow]) -> Set<CGWindowID> {
        let covering = own.filter { panels.contains($0.id) }
        return Set(own.filter { w in covering.contains { w.layer >= $0.layer && w.frame.intersects($0.frame) } }.map(\.id))
    }
}

extension NSScreen {
    static func containing(_ point: NSPoint) -> NSScreen? {
        index(of: point, in: screens.map(\.frame)).map { screens[$0] } ?? main
    }

    nonisolated static func index(of point: NSPoint, in frames: [NSRect]) -> Int? {
        frames.firstIndex { NSMouseInRect(point, $0, false) }
    }

    var displayID: CGDirectDisplayID? { deviceDescription[NSDeviceDescriptionKey("NSScreenNumber")] as? CGDirectDisplayID }
}

struct ScreenAccessNote: View {
    var close: () -> Void

    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            Image(systemName: "lock.fill").font(.acornBody).foregroundStyle(AcornColor.accent).padding(.top, 1).accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 4) {
                Text("Let Acorn take screenshots").font(.acornBody.weight(.semibold)).foregroundStyle(AcornColor.ink)
                Text("macOS asks for your permission first. Turn on Acorn in System Settings › Privacy & Security › Screen & System Audio Recording, then reopen Acorn. A picture goes nowhere until you send it.")
                    .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                Button("Open System Settings") {
                    ScreenGrab.request()
                    ScreenGrab.openSettings()
                }
                .buttonStyle(.acornSecondary(small: true)).padding(.top, 6)
                .accessibilityIdentifier("quick.screenSettings")
            }
            Spacer(minLength: 0)
            Button(action: close) { Image(systemName: "xmark") }
                .buttonStyle(.acornIcon(size: 22))
                .help("Close").accessibilityLabel("Close the message")
        }
        .padding(12)
        .acornSurface(AcornColor.control, radius: Radius.m)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("quick.screenAccess")
    }
}

struct ScreenAccessSheet: View {
    var kind: ScreenGrab.Kind
    var onAllowed: () -> Void
    var onReopen: () -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var asked = false

    var body: some View {
        VStack(alignment: .leading, spacing: 18) {
            HStack(spacing: 14) {
                Image(systemName: "macwindow.badge.plus").font(.system(size: 24, weight: .regular)).foregroundStyle(AcornColor.accent)
                    .frame(width: 52, height: 52).background(AcornColor.accentSoft, in: Circle())
                VStack(alignment: .leading, spacing: 3) {
                    Text("Let Acorn take screenshots").font(.acornTitle).foregroundStyle(AcornColor.ink)
                    Text("macOS asks for your permission before an app may see other windows.")
                        .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                }
            }
            VStack(alignment: .leading, spacing: 0) {
                step(1, String(localized: "Open System Settings › Privacy & Security › Screen & System Audio Recording."))
                RowDivider(inset: 44)
                step(2, String(localized: "Turn on Acorn in the list."))
                RowDivider(inset: 44)
                step(3, String(localized: "Reopen Acorn. Your draft stays in the message field."))
            }
            .acornSurface(radius: Radius.l)
            Label("Acorn takes a picture only when you choose a window or an area yourself. It goes into your draft, and nowhere until you send it.",
                  systemImage: "lock.fill")
                .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
            HStack(spacing: 10) {
                Button("Not Now") { dismiss() }.buttonStyle(.acornSecondary(small: true)).keyboardShortcut(.cancelAction)
                Spacer()
                if asked {
                    Button("Reopen Acorn") { onReopen() }.buttonStyle(.acornSecondary(small: true))
                        .accessibilityIdentifier("capture.reopen")
                }
                Button("Open System Settings") {
                    ScreenGrab.request()
                    ScreenGrab.openSettings()
                    asked = true
                }
                .buttonStyle(.acornPrimary(small: true)).keyboardShortcut(.defaultAction)
                .accessibilityIdentifier("capture.settings")
            }
        }
        .padding(24)
        .frame(width: 480)
        .background(AcornColor.canvas)
        .accessibilityIdentifier("capture.permission")
        .onReceive(NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)) { _ in
            guard ScreenGrab.isAllowed else { return }
            dismiss()
            onAllowed()
        }
    }

    private func step(_ n: Int, _ text: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 12) {
            Text("\(n)").font(.acornCallout.weight(.bold)).foregroundStyle(AcornColor.accent).frame(width: 20)
            Text(text).font(.acornBody).foregroundStyle(AcornColor.ink).fixedSize(horizontal: false, vertical: true)
        }
        .padding(.horizontal, 12).padding(.vertical, 10)
        .accessibilityElement(children: .combine)
    }
}
#endif
