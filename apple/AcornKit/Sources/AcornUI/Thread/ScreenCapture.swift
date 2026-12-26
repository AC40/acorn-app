#if os(macOS)
import AppKit
import SwiftUI

/// Pictures of a window or a part of the screen for the message field, taken
/// with the system's own screenshot selection (the one of ⇧⌘4).
@MainActor
public enum ScreenGrab {
    enum Kind: String, Identifiable, Sendable {
        case window, area
        var id: String { rawValue }
        var title: String { self == .window ? String(localized: "Capture a Window") : String(localized: "Capture Part of the Screen") }
    }

    /// Off-screen checks set this; nil asks macOS.
    public static var previewAllowed: Bool?

    /// Whether macOS lets Acorn see other windows. Shows no prompt.
    static var isAllowed: Bool { previewAllowed ?? CGPreflightScreenCaptureAccess() }

    /// macOS asks once; after that Acorn is in the list of System Settings.
    static func request() { if previewAllowed == nil { _ = CGRequestScreenCaptureAccess() } }

    static func openSettings() {
        guard let url = URL(string: "x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture") else { return }
        NSWorkspace.shared.open(url)
    }

    static func arguments(_ kind: Kind, to path: String) -> [String] {
        // -i the user selects, -o a window without its shadow, -x no sound.
        ["-i", "-o", "-x", kind == .window ? "-w" : "-s", "-t", "png", path]
    }

    /// Lets the user pick; nil when they press Escape.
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

    static func name(at date: Date = Date()) -> String {
        "Screenshot " + date.formatted(.verbatim("\(hour: .twoDigits(clock: .twentyFourHour, hourCycle: .zeroBased)).\(minute: .twoDigits).\(second: .twoDigits)",
                                                 timeZone: .current, calendar: .current)) + ".png"
    }

    /// Starts a new Acorn and ends this one: macOS gives the permission only
    /// to an app that was started after it was turned on.
    static func reopen() throws {
        do { try opener(pid: ProcessInfo.processInfo.processIdentifier, path: Bundle.main.bundlePath).run() } catch {
            throw AcornError(code: "reopen", message: String(localized: "Couldn't reopen Acorn."), hint: String(localized: "Quit it with ⌘Q and open it again. Your draft stays."))
        }
        NSApp.terminate(nil)
    }

    /// Opens `path` once the process `pid` has ended. `open` before that
    /// only brings the app that is ending to the front.
    static func opener(pid: Int32, path: String, open: String = "/usr/bin/open") -> Process {
        let p = Process()
        p.executableURL = URL(fileURLWithPath: "/bin/sh")
        p.arguments = ["-c", "while /bin/kill -0 \"$0\" 2>/dev/null; do sleep 0.1; done; \"$1\" \"$2\"", String(pid), open, path]
        return p
    }
}

/// Explains the Screen Recording permission before the first capture.
struct ScreenAccessSheet: View {
    var kind: ScreenGrab.Kind
    /// The permission is there: take the picture.
    var onAllowed: () -> Void
    /// Keep the draft, Acorn is about to quit.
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
        // Back from System Settings with the switch on: go on at once.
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
