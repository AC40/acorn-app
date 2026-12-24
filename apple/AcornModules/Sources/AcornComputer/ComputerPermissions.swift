#if os(macOS)
import AppKit
import ApplicationServices
import CoreGraphics
import Foundation

/// macOS privacy permissions that computer use needs, with request helpers and
/// deep links into System Settings.
public enum ComputerPermissions {
    public enum Pane: String, Sendable, CaseIterable {
        case screenRecording = "Privacy_ScreenCapture"
        case accessibility = "Privacy_Accessibility"
        case automation = "Privacy_Automation"
        case inputMonitoring = "Privacy_ListenEvent"
        case filesAndFolders = "Privacy_FilesAndFolders"
        case fullDiskAccess = "Privacy_AllFiles"

        public var title: String {
            switch self {
            case .screenRecording: return "Screen & System Audio Recording"
            case .accessibility: return "Accessibility"
            case .automation: return "Automation"
            case .inputMonitoring: return "Input Monitoring"
            case .filesAndFolders: return "Files & Folders"
            case .fullDiskAccess: return "Full Disk Access"
            }
        }

        /// Deep link to the pane in System Settings > Privacy & Security.
        public var settingsURL: URL {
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

    /// Whether this app may send Apple events to another app.
    public enum AutomationStatus: Sendable, Equatable {
        case granted, denied, notDetermined, appNotRunning
    }

    /// Checks (and with `ask`, prompts for) permission to control `bundleIdentifier` with AppleScript.
    /// Blocks while the prompt is open: call it off the main thread.
    public static func automation(for bundleIdentifier: String, ask: Bool) -> AutomationStatus {
        let target = NSAppleEventDescriptor(bundleIdentifier: bundleIdentifier)
        let status = AEDeterminePermissionToAutomateTarget(target.aeDesc, typeWildCard, typeWildCard, ask)
        switch status {
        case noErr: return .granted
        case OSStatus(errAEEventNotPermitted): return .denied
        case OSStatus(errAEEventWouldRequireUserConsent): return .notDetermined
        case OSStatus(procNotFound): return .appNotRunning
        default: return .denied
        }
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
