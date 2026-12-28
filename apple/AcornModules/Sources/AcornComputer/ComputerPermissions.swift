#if os(macOS)
import AppKit
import ApplicationServices
import CoreGraphics
import Foundation

public enum ComputerPermissions {
    public enum Pane: String, Sendable {
        case screenRecording = "Privacy_ScreenCapture"
        case accessibility = "Privacy_Accessibility"

        var settingsURL: URL {
            URL(string: "x-apple.systempreferences:com.apple.preference.security?\(rawValue)")!
        }
    }

    public static var screenRecording: Bool { CGPreflightScreenCaptureAccess() }

    public static var accessibility: Bool { AXIsProcessTrusted() }

    @discardableResult
    public static func requestScreenRecording() -> Bool {
        CGRequestScreenCaptureAccess()
    }

    @discardableResult
    public static func requestAccessibility() -> Bool {
        let options = ["AXTrustedCheckOptionPrompt": true] as CFDictionary
        return AXIsProcessTrustedWithOptions(options)
    }

    @MainActor
    public static func openSettings(_ pane: Pane) {
        NSWorkspace.shared.open(pane.settingsURL)
    }

    static func screenRecordingError() -> ComputerError {
        ComputerError(.screenRecordingDenied,
                      "Screenshots need the Screen Recording permission, which is off for Acorn on this Mac.",
                      hint: "Ask the user to turn on Acorn in System Settings > Privacy & Security > Screen & System Audio Recording, then restart Acorn.")
    }

    static func accessibilityError() -> ComputerError {
        ComputerError(.accessibilityDenied,
                      "Clicking, typing and key presses need the Accessibility permission, which is off for Acorn on this Mac.",
                      hint: "Ask the user to turn on Acorn in System Settings > Privacy & Security > Accessibility.")
    }
}
#endif
