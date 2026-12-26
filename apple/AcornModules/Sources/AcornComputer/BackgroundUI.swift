#if os(macOS)
import AppKit
import ApplicationServices
import CoreGraphics
import Foundation
@preconcurrency import ScreenCaptureKit

// Background mode (docs/DECISIONS.md D29): bots work inside one app without moving the
// user's pointer, taking keyboard focus or bringing windows to the front.
// - ui_tree / ui_press / ui_set_value use the Accessibility API on the app's
//   elements (AXPress, AXValue), not synthetic mouse events.
// - window_screenshot captures one window with ScreenCaptureKit, even when it is
//   behind other windows.
// - key / type with an `app` post events to that app's process only.

/// Runs Accessibility work on an app. For our own process AppKit answers only on the
/// main thread; other apps are plain IPC and stay off the main thread.
func withAccessibility<T: Sendable>(_ target: TargetApp, _ body: @escaping @Sendable (AXApp) throws -> T) async throws -> T {
    if target.pid == getpid() { return try await MainActor.run { try body(AXApp(target)) } }
    // Works for other apps only with the permission.
    guard ComputerPermissions.accessibility else { throw ComputerPermissions.accessibilityError() }
    return try body(AXApp(target))
}

extension ComputerExecutor {
    /// `ui_tree {app, window?, maxDepth?, maxNodes?}`.
    func uiTree(app: String, window: Int?, maxDepth: Int, maxNodes: Int) async throws -> JSONValue {
        let target = try await self.target(app)
        let r = try await withAccessibility(target) { try $0.tree(window: window, maxDepth: maxDepth, maxNodes: maxNodes) }
        var text = r.nodes.map(\.line).joined(separator: "\n")
        if r.truncated { text += "\n[more elements not shown; pass window, maxDepth or maxNodes to narrow or widen]" }
        if r.windowCount == 0 { text = "\(target.name) has no open windows. " + text }
        return ["app": .string(target.name), "bundleId": target.bundleId.map(JSONValue.string) ?? .null,
                "pid": .int(Int(target.pid)), "windows": .int(r.windowCount), "truncated": .bool(r.truncated),
                "text": .string(text), "nodes": .array(r.nodes.map(\.json))]
    }

    /// `ui_press {app, element | query+role?, action?}`: presses a button, menu item, checkbox, link...
    func uiPress(app: String, _ ref: ComputerCommand.ElementRef, action: UIAction?) async throws -> JSONValue {
        let target = try await self.target(app)
        try await checkStillAllowed()
        return try await withAccessibility(target) { ax in
            let (el, node) = try ax.locate(ref)
            if node.enabled == false {
                throw ComputerError(.failed, "\(node.line.trimmingCharacters(in: .whitespaces)) is disabled.")
            }
            guard let action = (action.map { [$0] } ?? [.press, .confirm, .pick, .open]).first(where: node.actions.contains) else {
                let names = node.actions.map(\.rawValue).joined(separator: ", ")
                throw ComputerError(.failed, "\(node.id) (\(UINode.shortRole(node.role))) can't be pressed\(names.isEmpty ? "" : "; it supports: \(names)").",
                                    hint: "Press its parent or a child instead (see ui_tree), or use key with app for a keyboard shortcut.")
            }
            let err = AXUIElementPerformAction(el, action.name as CFString)
            guard err == .success else {
                throw ComputerError(.failed, "\(target.name) refused \(action.rawValue) on \(node.id) (Accessibility error \(err.rawValue)).")
            }
            return ["ok": true, "app": .string(target.name), "element": .string(node.id),
                    "pressed": .string(node.title ?? node.label ?? node.value ?? UINode.shortRole(node.role)),
                    "action": .string(action.rawValue)]
        }
    }

    /// `ui_set_value {app, element | query+role?, text}`: fills a text field (or sets a checkbox/slider)
    /// without keystrokes. The value is never echoed back.
    func uiSetValue(app: String, _ ref: ComputerCommand.ElementRef, text: String) async throws -> JSONValue {
        let target = try await self.target(app)
        try await checkStillAllowed()
        return try await withAccessibility(target) { ax in
            let (el, node) = try ax.locate(ref)
            // Checkboxes, switches and radio buttons rarely accept a new AXValue;
            // press them when they are not already in the wanted state.
            if ["AXCheckBox", "AXRadioButton", "AXSwitch"].contains(node.role) {
                let on = ["1", "true", "on", "yes", "checked"].contains(text.lowercased())
                let isOn = (AXApp.value(el, kAXValueAttribute) as? NSNumber)?.intValue == 1
                if isOn != on {
                    let err = AXUIElementPerformAction(el, kAXPressAction as CFString)
                    guard err == .success else {
                        throw ComputerError(.failed, "\(target.name) did not let Acorn change \(node.id) (Accessibility error \(err.rawValue)).",
                                            hint: "Try ui_press on it instead.")
                    }
                }
                return ["ok": true, "app": .string(target.name), "element": .string(node.id), "checked": .bool(on)]
            }
            guard AXApp.isSettable(el, kAXValueAttribute) else {
                throw ComputerError(.failed, "\(node.id) (\(UINode.shortRole(node.role))) is not editable.",
                                    hint: "Find the text field itself with ui_tree (it is marked editable).")
            }
            var value: CFTypeRef = text as CFString
            if node.role == "AXSlider" {
                guard let d = Double(text) else { throw ComputerError.invalid("A slider needs a number.") }
                value = NSNumber(value: d)
            }
            // Some fields only accept a value while focused; focusing an element inside
            // a background window does not activate the app.
            _ = AXUIElementSetAttributeValue(el, kAXFocusedAttribute as CFString, kCFBooleanTrue)
            let err = AXUIElementSetAttributeValue(el, kAXValueAttribute as CFString, value)
            guard err == .success else {
                throw ComputerError(.failed, "\(target.name) refused the new value for \(node.id) (Accessibility error \(err.rawValue)).",
                                    hint: "Use type with app to send it as keystrokes instead.")
            }
            return ["ok": true, "app": .string(target.name), "element": .string(node.id), "characters": .int(text.count)]
        }
    }

    /// `window_screenshot {app, title? | window?}`: one window, even when covered by others.
    func windowScreenshot(app: String, _ ref: ComputerCommand.WindowRef?) async throws -> JSONValue {
        let target = try await self.target(app)
        let content = try await ScreenCapture.content(withoutDesktop: true, onScreenOnly: false)
        let all = content.windows
            .filter { $0.owningApplication?.processID == target.pid && $0.windowLayer == 0 && $0.frame.width > 40 && $0.frame.height > 40 }
        guard !all.isEmpty else {
            throw ComputerError(.notFound, "\(target.name) has no window to capture.",
                                hint: "Open one with ui_press on a menu item, key {keys: \"cmd+n\", app: \"\(target.name)\"} or applescript.")
        }
        let wins = ScreenCapture.frontFirst(all)
        let pick = try AppWindow.pick(ref, from: wins.map { AppWindow(title: $0.title ?? "", isOnScreen: $0.isOnScreen, area: $0.frame.width * $0.frame.height) }, of: target.name)
        let window = wins[pick]
        let filter = SCContentFilter(desktopIndependentWindow: window)
        let config = SCStreamConfiguration()
        let geometry = ScreenGeometry(displayBounds: CGRect(origin: .zero, size: window.frame.size), backingScale: Double(filter.pointPixelScale))
        let size = geometry.imageSize
        config.width = max(size.width, 1)
        config.height = max(size.height, 1)
        config.showsCursor = false
        config.scalesToFit = true
        config.ignoreShadowsSingleWindow = true
        let image: CGImage
        do {
            image = try await SCScreenshotManager.captureImage(contentFilter: filter, configuration: config)
        } catch {
            throw ComputerError(.failed, "The window screenshot failed: \(error.localizedDescription)")
        }
        let png = try ScreenCapture.pngData(image)
        return ["imageBase64": .string(png.base64EncodedString()), "width": .int(image.width), "height": .int(image.height),
                "app": .string(target.name), "windowTitle": window.title.map(JSONValue.string) ?? .null,
                "windows": .int(wins.count), "onScreen": .bool(window.isOnScreen)]
    }

    /// `type {text, app}`: inserts the text at that app's focused text element through
    /// Accessibility; falls back to key events sent to the app's process.
    func typeToApp(_ text: String, app: String) async throws -> JSONValue {
        let target = try await self.target(app)
        try await checkStillAllowed()
        let inserted = try await withAccessibility(target) { ax in
            guard !text.contains("\n"), let focused = AXApp.elementAttr(ax.root, kAXFocusedUIElementAttribute),
                  AXApp.isSettable(focused, kAXSelectedTextAttribute) else { return false }
            return AXUIElementSetAttributeValue(focused, kAXSelectedTextAttribute as CFString, text as CFString) == .success
        }
        if !inserted { try await InputEvents.type(text, toPid: target.pid) }
        return ["ok": true, "app": .string(target.name), "typed": .int(text.count), "method": inserted ? "accessibility" : "events"]
    }
}

/// What tells the windows of one app apart, front first.
struct AppWindow {
    var title: String
    var isOnScreen: Bool
    var area: Double

    /// The place of the window a bot means; without a wish the largest that can be seen.
    static func pick(_ ref: ComputerCommand.WindowRef?, from windows: [AppWindow], of app: String) throws -> Int {
        let found: Int? = switch ref {
        case .title(let part): windows.firstIndex { $0.title.localizedCaseInsensitiveContains(part) }
        case .index(let i): windows.indices.contains(i) ? i : nil
        case nil: windows.indices.max { a, b in
            (windows[a].isOnScreen ? 1 : 0, windows[a].area) < (windows[b].isOnScreen ? 1 : 0, windows[b].area)
        }
        }
        guard let found else {
            throw ComputerError(.notFound, "\(app) has no such window.",
                                hint: "Its windows: " + windows.enumerated().map { "\($0) \"\($1.title)\"" }.joined(separator: ", ") + ".")
        }
        return found
    }
}
#endif
