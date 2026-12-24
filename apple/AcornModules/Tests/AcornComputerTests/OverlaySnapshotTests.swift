#if os(macOS) // AcornComputer is macOS-only; on iOS it is an empty shell.
import AcornBlob
import AppKit
import SwiftUI
import Testing
@testable import AcornComputer

@MainActor
enum Snapshot {
    static var directory: URL {
        let url = URL(fileURLWithPath: ProcessInfo.processInfo.environment["ACORN_RENDER_DIR"] ?? "/tmp/acorn-renders")
        try? FileManager.default.createDirectory(at: url, withIntermediateDirectories: true)
        return url
    }

    @discardableResult
    static func render<V: View>(_ view: V, size: CGSize, name: String) throws -> URL {
        let renderer = ImageRenderer(content: view.frame(width: size.width, height: size.height))
        renderer.scale = 2
        guard let image = renderer.cgImage,
              let data = NSBitmapImageRep(cgImage: image).representation(using: .png, properties: [:]) else {
            throw CocoaError(.fileWriteUnknown)
        }
        let url = directory.appendingPathComponent("\(name).png")
        try data.write(to: url)
        print("[render] \(url.path)")
        return url
    }
}

@Suite("Computer overlay rendering")
@MainActor
struct OverlaySnapshotTests {
    let nova = ComputerBotAppearance(name: "Nova", colors: Color.palette(["#7C5CFF", "#FF6FB5", "#FFB347"]), seed: 7)
    let finch = ComputerBotAppearance(name: "Finch", colors: Color.palette(["#16C2A3", "#3B82F6", "#A3E635"]), seed: 42)

    private func desk<V: View>(_ content: V) -> some View {
        ZStack(alignment: .top) {
            LinearGradient(colors: [Color(red: 0.16, green: 0.2, blue: 0.32), Color(red: 0.42, green: 0.3, blue: 0.45)],
                           startPoint: .topLeading, endPoint: .bottomTrailing)
            content
        }
    }

    @Test func rendersThePanelStates() throws {
        let cases: [(String, ComputerSafety)] = [
            ("computer-overlay-click", .preview(bot: nova, lastAction: .click, params: ["x": 512, "y": 300], running: true)),
            ("computer-overlay-shell", .preview(bot: finch, lastAction: .shell, params: ["command": "git status && swift build -c release 2>&1 | tail -20"])),
            ("computer-overlay-esc", .preview(bot: nova, lastAction: .type, params: ["text": "Quarterly report draft"], running: true, escapeProgress: 0.6)),
            ("computer-overlay-stopped", .preview(bot: finch, lastAction: .key, params: ["keys": "cmd+shift+t"], stopped: true)),
        ]
        for (name, safety) in cases {
            try Snapshot.render(desk(ComputerOverlayView.snapshot(safety: safety)), size: CGSize(width: 520, height: 140), name: name)
        }
    }

    @Test func rendersThePanelWithLargeText() throws {
        TextScale.current = 1.5
        defer { TextScale.current = 1 }
        for (name, stopped) in [("computer-overlay-150", false), ("computer-overlay-150-stopped", true)] {
            let safety = ComputerSafety.preview(bot: nova, lastAction: .type, params: ["text": "Quarterly report draft"], running: !stopped, stopped: stopped)
            try Snapshot.render(desk(ComputerOverlayView.snapshot(safety: safety)), size: CGSize(width: 700, height: 180), name: name)
        }
    }

    @Test func rendersTheScreenGlow() throws {
        let safety = ComputerSafety.preview(bot: nova, lastAction: .screenshot, params: [:], running: true)
        let screen = desk(
            ZStack(alignment: .top) {
                ScreenGlowView.snapshot(safety: safety)
                ComputerOverlayView.snapshot(safety: safety).padding(.top, 4)
            }
        )
        try Snapshot.render(screen, size: CGSize(width: 1280, height: 800), name: "computer-screen-glow")
    }
}
#endif
