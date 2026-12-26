#if os(macOS)
import AppKit
import ApplicationServices
import CoreGraphics
import Foundation

/// macOS privacy permissions that computer use needs, with request helpers and
/// deep links into System Settings.
public enum ComputerPermissions {
    public enum Pane: String, Sendable {
        case screenRecording = "Privacy_ScreenCapture"
        case accessibility = "Privacy_Accessibility"

        /// Deep link to the pane in System Settings > Privacy & Security.
        var settingsURL: URL {
            URL(string: "x-apple.systempreferences:com.apple.preference.security?\(rawValue)")!
        }
    }

    /// Screen Recording is granted (screenshots work). Never shows a prompt.
    public static var screenRecording: Bool { CGPreflightScreenCaptureAccess() }

    /// Accessibility is granted (click, type, keys, scroll work). Never shows a prompt.
    public static var accessibility: Bool { AXIsProcessTrusted() }

    /// Shows the system prompt for Screen Recording (once per app; later calls just return the state).
    /// The grant takes effect after the app restarts.
    @discardableResult
    public static func requestScreenRecording() -> Bool {
        CGRequestScreenCaptureAccess()
    }

    /// Shows the system prompt for Accessibility, which offers to open System Settings.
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
