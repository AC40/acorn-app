#if os(macOS)
import AppKit
import ApplicationServices
import CoreGraphics
import Foundation
@preconcurrency import ScreenCaptureKit

// Background mode (STATUS.md D23): bots work inside one app without moving the
// user's pointer, taking keyboard focus or bringing windows to the front.
// - ui_tree / ui_press / ui_set_value use the Accessibility API on the app's
//   elements (AXPress, AXValue), not synthetic mouse events.
// - window_screenshot captures one window with ScreenCaptureKit, even when it is
//   behind other windows.
// - key / type with an `app` post events to that app's process only.

/// A running app that a background action targets.
struct TargetApp: Sendable {
    var name: String
    var bundleId: String?
    var pid: pid_t

    /// Finds a running app by name ("Notes"), bundle id ("com.apple.Notes") or pid ("4711").
    /// The `app` param as text: bots send a pid as a string or as a number.
    static func ref(_ p: [String: JSONValue]) -> String? {
        if let s = p["app"]?.stringValue { return s }
        if let n = p["app"]?.intValue { return String(n) }
        return nil
    }

    @MainActor
    static func resolve(_ raw: String?) throws -> TargetApp {
        let ref = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !ref.isEmpty else {
            throw ComputerError.invalid("Give app: the name, bundle id or pid of a running app (see list_apps).")
        }
        let apps = NSWorkspace.shared.runningApplications
        func make(_ a: NSRunningApplication) -> TargetApp {
            TargetApp(name: a.localizedName ?? a.bundleIdentifier ?? "pid \(a.processIdentifier)",
                      bundleId: a.bundleIdentifier, pid: a.processIdentifier)
        }
        if let pid = Int32(ref) {
            if let a = apps.first(where: { $0.processIdentifier == pid }) { return make(a) }
            if pid == getpid() { return TargetApp(name: ProcessInfo.processInfo.processName, bundleId: Bundle.main.bundleIdentifier, pid: pid) }
        }
        let lower = ref.lowercased()
        let stripped = lower.hasSuffix(".app") ? String(lower.dropLast(4)) : lower
        if let a = apps.first(where: { $0.bundleIdentifier?.lowercased() == lower }) ?? apps.first(where: {
            $0.localizedName?.lowercased() == stripped
        }) ?? apps.first(where: {
            $0.activationPolicy == .regular && ($0.localizedName?.lowercased().hasPrefix(stripped) ?? false)
        }) {
            return make(a)
        }
        throw ComputerError(.notFound, "\"\(ref)\" is not running on this Mac.",
                            hint: "Start it without bringing it to the front with open {target: \"\(ref)\", background: true}, then try again. list_apps shows the open apps.")
    }
}

/// One element in a `ui_tree` result.
struct UINode: Sendable, Equatable {
    var id: String
    var depth: Int
    var role: String
    var subrole: String?
    var title: String?
    var label: String?
    var value: String?
    var identifier: String?
    var placeholder: String?
    var enabled: Bool?
    var focused: Bool?
    var frame: CGRect?
    var actions: [String]
    var settable: Bool

    var json: JSONValue {
        var o: [String: JSONValue] = ["id": .string(id), "depth": .int(depth), "role": .string(Self.shortRole(role))]
        if let subrole { o["subrole"] = .string(Self.shortRole(subrole)) }
        if let title, !title.isEmpty { o["title"] = .string(title) }
        if let label, !label.isEmpty { o["label"] = .string(label) }
        if let value, !value.isEmpty { o["value"] = .string(value) }
        if let identifier, !identifier.isEmpty { o["identifier"] = .string(identifier) }
        if let placeholder, !placeholder.isEmpty { o["placeholder"] = .string(placeholder) }
        if enabled == false { o["enabled"] = false }
        if focused == true { o["focused"] = true }
        if let frame {
            o["frame"] = ["x": .int(Int(frame.minX)), "y": .int(Int(frame.minY)),
                          "width": .int(Int(frame.width)), "height": .int(Int(frame.height))]
        }
        let acts = actions.map(Self.shortAction).filter { !$0.isEmpty }
        if !acts.isEmpty { o["actions"] = .array(acts.map(JSONValue.string)) }
        if settable { o["editable"] = true }
        return .object(o)
    }

    /// One compact line for the bot: `w0.2.1 button "Save" (press)`.
    var line: String {
        var parts = [String(repeating: "  ", count: depth) + id, Self.shortRole(role)]
        if let t = title, !t.isEmpty { parts.append("\"\(Self.clip(t))\"") }
        if let l = label, !l.isEmpty, l != title { parts.append("label=\"\(Self.clip(l))\"") }
        if let v = value, !v.isEmpty, v != title { parts.append("value=\"\(Self.clip(v))\"") }
        if let p = placeholder, !p.isEmpty { parts.append("placeholder=\"\(Self.clip(p))\"") }
        if let i = identifier, !i.isEmpty { parts.append("#\(i)") }
        var flags: [String] = actions.map(Self.shortAction).filter { !$0.isEmpty }
        if settable { flags.append("editable") }
        if enabled == false { flags.append("disabled") }
        if focused == true { flags.append("focused") }
        if !flags.isEmpty { parts.append("(" + flags.joined(separator: ", ") + ")") }
        return parts.joined(separator: " ")
    }

    static func clip(_ s: String, _ max: Int = 80) -> String {
        let one = s.replacingOccurrences(of: "\n", with: " ")
        return one.count > max ? String(one.prefix(max - 1)) + "…" : one
    }

    static func shortRole(_ r: String) -> String {
        r.hasPrefix("AX") ? String(r.dropFirst(2)).lowercased() : r
    }

    static func shortAction(_ a: String) -> String {
        switch a {
        case kAXPressAction: return "press"
        case kAXConfirmAction: return "confirm"
        case kAXPickAction: return "pick"
        case kAXShowMenuAction: return "menu"
        case kAXIncrementAction: return "increment"
        case kAXDecrementAction: return "decrement"
        case "AXOpen": return "open"
        default: return ""
        }
    }

    /// Roles that are only layout and carry nothing to act on or read.
    var isNoise: Bool {
        let layout: Set<String> = ["AXGroup", "AXSplitGroup", "AXScrollArea", "AXLayoutArea", "AXLayoutItem", "AXUnknown", "AXSplitter", "AXGrowArea"]
        let hasText = [title, label, value, identifier, placeholder].contains { ($0 ?? "").isEmpty == false }
        return layout.contains(role) && !hasText && Self.relevantActions(actions).isEmpty && !settable
    }

    static func relevantActions(_ a: [String]) -> [String] { a.filter { !shortAction($0).isEmpty } }
}

/// Accessibility access to one app's elements. Every call is IPC to that app;
/// a 3 s messaging timeout keeps a hung app from blocking the bot.
struct AXApp: @unchecked Sendable {
    let target: TargetApp
    let root: AXUIElement

    init(_ target: TargetApp) {
        self.target = target
        root = AXUIElementCreateApplication(target.pid)
        AXUIElementSetMessagingTimeout(root, 3)
    }

    /// Accessibility works for other apps only with the permission; our own windows always work.
    static func checkAllowed(_ target: TargetApp) throws {
        if target.pid != getpid() && !ComputerPermissions.accessibility {
            throw ComputerPermissions.accessibilityError()
        }
    }

    static func attr<T>(_ el: AXUIElement, _ name: String, as _: T.Type = T.self) -> T? {
        var v: CFTypeRef?
        guard AXUIElementCopyAttributeValue(el, name as CFString, &v) == .success, let v else { return nil }
        return v as? T
    }

    /// An attribute that holds another element (checked, since CF casts always "succeed").
    static func elementAttr(_ el: AXUIElement, _ name: String) -> AXUIElement? {
        var v: CFTypeRef?
        guard AXUIElementCopyAttributeValue(el, name as CFString, &v) == .success, let v,
              CFGetTypeID(v) == AXUIElementGetTypeID() else { return nil }
        return (v as! AXUIElement) // swiftlint:disable:this force_cast
    }

    static func string(_ el: AXUIElement, _ name: String) -> String? {
        var v: CFTypeRef?
        guard AXUIElementCopyAttributeValue(el, name as CFString, &v) == .success, let v else { return nil }
        if let s = v as? String { return s }
        if let n = v as? NSNumber { return n.stringValue }
        if let u = v as? URL { return u.absoluteString }
        return nil
    }

    static func children(_ el: AXUIElement) -> [AXUIElement] {
        attr(el, kAXChildrenAttribute, as: [AXUIElement].self) ?? []
    }

    static func frame(_ el: AXUIElement) -> CGRect? {
        var pos = CGPoint.zero, size = CGSize.zero
        guard let p: AXValue = axValue(el, kAXPositionAttribute), AXValueGetValue(p, .cgPoint, &pos),
              let s: AXValue = axValue(el, kAXSizeAttribute), AXValueGetValue(s, .cgSize, &size) else { return nil }
        return CGRect(origin: pos, size: size)
    }

    private static func axValue(_ el: AXUIElement, _ name: String) -> AXValue? {
        var v: CFTypeRef?
        guard AXUIElementCopyAttributeValue(el, name as CFString, &v) == .success, let v,
              CFGetTypeID(v) == AXValueGetTypeID() else { return nil }
        return (v as! AXValue) // swiftlint:disable:this force_cast
    }

    static func actions(_ el: AXUIElement) -> [String] {
        var names: CFArray?
        guard AXUIElementCopyActionNames(el, &names) == .success, let list = names as? [String] else { return [] }
        return list
    }

    static func isSettable(_ el: AXUIElement, _ name: String) -> Bool {
        var settable = DarwinBoolean(false)
        return AXUIElementIsAttributeSettable(el, name as CFString, &settable) == .success && settable.boolValue
    }

    /// The app's windows, front first. Throws when the app gives no Accessibility answer.
    func windows() throws -> [AXUIElement] {
        var v: CFTypeRef?
        let err = AXUIElementCopyAttributeValue(root, kAXWindowsAttribute as CFString, &v)
        switch err {
        case .success:
            let wins = (v as? [AXUIElement]) ?? []
            // While the Mac is locked (or the display sleeps), macOS answers with the
            // app element in place of every window and child.
            if let first = wins.first, Self.string(first, kAXRoleAttribute) == kAXApplicationRole as String {
                throw ComputerError(.failed, "macOS is not giving access to \(target.name)'s windows right now. This happens while the Mac is locked or its display sleeps.",
                                    hint: "Try again after the user unlocks the Mac. Shell, files and AppleScript still work.")
            }
            return wins
        case .apiDisabled: throw ComputerPermissions.accessibilityError()
        case .cannotComplete:
            throw ComputerError(.timeout, "\(target.name) did not answer (it may be busy or still starting).", hint: "Wait a moment and try again.")
        default:
            throw ComputerError(.failed, "\(target.name) gives no access to its windows (Accessibility error \(err.rawValue)).",
                                hint: "Some apps don't support Accessibility. Use applescript or shell for this app instead.")
        }
    }

    func node(_ el: AXUIElement, id: String, depth: Int) -> UINode {
        let role = Self.string(el, kAXRoleAttribute) ?? "AXUnknown"
        let label = Self.string(el, kAXDescriptionAttribute) ?? Self.string(el, kAXHelpAttribute)
        var value = Self.string(el, kAXValueAttribute)
        // Never read back what is in a password field.
        let subrole = Self.string(el, kAXSubroleAttribute)
        if subrole == kAXSecureTextFieldSubrole, let v = value, !v.isEmpty { value = String(repeating: "•", count: min(v.count, 8)) }
        return UINode(id: id, depth: depth, role: role, subrole: subrole,
                      title: Self.string(el, kAXTitleAttribute), label: label, value: value,
                      identifier: Self.string(el, kAXIdentifierAttribute),
                      placeholder: Self.string(el, kAXPlaceholderValueAttribute),
                      enabled: Self.attr(el, kAXEnabledAttribute, as: Bool.self),
                      focused: Self.attr(el, kAXFocusedAttribute, as: Bool.self),
                      frame: Self.frame(el), actions: Self.actions(el),
                      settable: Self.isSettable(el, kAXValueAttribute) && ["AXTextField", "AXTextArea", "AXComboBox", "AXSearchField", "AXSlider", "AXCheckBox"].contains(role))
    }

    /// Walks the windows (or one window) depth first. Ids are paths: `w0.3.1` is the
    /// second child of the fourth child of the front window. Layout-only groups are
    /// left out of the list but still count in the path.
    func tree(window: Int?, maxDepth: Int, maxNodes: Int, isCancelled: () -> Bool) throws -> (nodes: [UINode], truncated: Bool, windowCount: Int) {
        let wins = try windows()
        var out: [UINode] = []
        var truncated = false
        var ancestors: [AXUIElement] = [root]
        func walk(_ el: AXUIElement, _ id: String, _ depth: Int) {
            if out.count >= maxNodes || isCancelled() { truncated = true; return }
            // A broken app can list an ancestor (or itself) as a child; stop there.
            if ancestors.contains(where: { CFEqual($0, el) }) { return }
            let n = node(el, id: id, depth: depth)
            if !n.isNoise || depth == 0 { out.append(n) }
            guard depth < maxDepth else {
                if !Self.children(el).isEmpty { truncated = true }
                return
            }
            ancestors.append(el)
            defer { ancestors.removeLast() }
            for (i, c) in Self.children(el).enumerated() {
                walk(c, "\(id).\(i)", depth + 1)
                if out.count >= maxNodes { truncated = true; return }
            }
        }
        let indices: [Int]
        if let window {
            guard wins.indices.contains(window) else {
                throw ComputerError.invalid("\(target.name) has \(wins.count) window\(wins.count == 1 ? "" : "s"); window \(window) does not exist.")
            }
            indices = [window]
        } else {
            indices = Array(wins.indices)
        }
        for i in indices { walk(wins[i], "w\(i)", 0) }
        // The menu bar is useful for commands but long: only its top items.
        if window == nil, let bar = Self.elementAttr(root, kAXMenuBarAttribute), out.count < maxNodes {
            for (i, item) in Self.children(bar).enumerated() where out.count < maxNodes {
                out.append(node(item, id: "m\(i)", depth: 0))
            }
        }
        return (out, truncated, wins.count)
    }

    /// Resolves an element id from `ui_tree` (`w0.3.1`, `m2`, `m2.0.4` for menu items).
    func element(id: String) throws -> AXUIElement {
        let parts = id.split(separator: ".").map(String.init)
        guard let head = parts.first, head.count >= 2, let first = Int(head.dropFirst()), first >= 0,
              head.hasPrefix("w") || head.hasPrefix("m") else {
            throw ComputerError.invalid("\"\(id)\" is not an element id. Use an id from ui_tree, like w0.3.1.")
        }
        var el: AXUIElement
        if head.hasPrefix("w") {
            let wins = try windows()
            guard wins.indices.contains(first) else { throw stale(id) }
            el = wins[first]
        } else {
            guard let bar = Self.elementAttr(root, kAXMenuBarAttribute) else { throw stale(id) }
            let items = Self.children(bar)
            guard items.indices.contains(first) else { throw stale(id) }
            el = items[first]
        }
        for p in parts.dropFirst() {
            guard let i = Int(p), i >= 0 else { throw ComputerError.invalid("\"\(id)\" is not an element id.") }
            let kids = Self.children(el)
            guard kids.indices.contains(i) else { throw stale(id) }
            el = kids[i]
        }
        return el
    }

    private func stale(_ id: String) -> ComputerError {
        ComputerError(.notFound, "Element \(id) no longer exists in \(target.name); the window changed.",
                      hint: "Call ui_tree again and use a fresh id.")
    }

    /// Finds the best element whose title, label, value, identifier or placeholder matches `query`.
    /// Exact (case-insensitive) matches win over "contains"; an optional role narrows it.
    func find(query: String, role: String?, window: Int?) throws -> (AXUIElement, UINode) {
        let (nodes, _, _) = try tree(window: window, maxDepth: 30, maxNodes: 4000, isCancelled: { Task.isCancelled })
        let q = query.lowercased()
        let wantRole = role.map { r -> String in
            let l = r.lowercased()
            return l.hasPrefix("ax") ? l : "ax" + l
        }
        func texts(_ n: UINode) -> [String] {
            [n.title, n.label, n.value, n.identifier, n.placeholder].compactMap { $0?.lowercased() }.filter { !$0.isEmpty }
        }
        let candidates = nodes.filter { n in wantRole.map { n.role.lowercased() == $0 } ?? true }
        let exact = candidates.filter { texts($0).contains(q) }
        let partial = candidates.filter { n in texts(n).contains { $0.contains(q) } }
        // Prefer elements that can be acted on.
        func rank(_ list: [UINode]) -> UINode? {
            list.first { !UINode.relevantActions($0.actions).isEmpty || $0.settable } ?? list.first
        }
        guard let hit = rank(exact) ?? rank(partial) else {
            throw ComputerError(.notFound, "No element matching \"\(query)\"\(role.map { " with role \($0)" } ?? "") in \(target.name).",
                                hint: "Call ui_tree to see what the window contains.")
        }
        return (try element(id: hit.id), hit)
    }
}

/// Runs Accessibility work. For our own process AppKit answers only on the main
/// thread; other apps are plain IPC and stay off the main thread.
func axRun<T: Sendable>(_ target: TargetApp, _ body: @escaping @Sendable () throws -> T) async throws -> T {
    if target.pid == getpid() { return try await MainActor.run { try body() } }
    return try body()
}

extension ComputerExecutor {
    /// `ui_tree {app, window?, maxDepth?, maxNodes?}`.
    func uiTree(_ p: [String: JSONValue]) async throws -> JSONValue {
        let target = try await MainActor.run { try TargetApp.resolve(TargetApp.ref(p)) }
        try AXApp.checkAllowed(target)
        let maxDepth = min(max(p["maxDepth"]?.intValue ?? 25, 1), 60)
        let maxNodes = min(max(p["maxNodes"]?.intValue ?? 400, 10), 3000)
        let window = p["window"]?.intValue
        let r = try await axRun(target) {
            try AXApp(target).tree(window: window, maxDepth: maxDepth, maxNodes: maxNodes, isCancelled: { Task.isCancelled })
        }
        try Task.checkCancellation()
        var text = r.nodes.map(\.line).joined(separator: "\n")
        if r.truncated { text += "\n[more elements not shown; pass window, maxDepth or maxNodes to narrow or widen]" }
        if r.windowCount == 0 { text = "\(target.name) has no open windows. " + text }
        return ["app": .string(target.name), "bundleId": target.bundleId.map(JSONValue.string) ?? .null,
                "pid": .int(Int(target.pid)), "windows": .int(r.windowCount), "truncated": .bool(r.truncated),
                "text": .string(text), "nodes": .array(r.nodes.map(\.json))]
    }

    /// Resolves `element` (an id) or `query` (+ `role`) to an element.
    private static func locate(_ ax: AXApp, _ p: [String: JSONValue]) throws -> (AXUIElement, UINode) {
        if let id = p["element"]?.stringValue, !id.isEmpty {
            let el = try ax.element(id: id)
            return (el, ax.node(el, id: id, depth: 0))
        }
        if let q = p["query"]?.stringValue, !q.isEmpty {
            return try ax.find(query: q, role: p["role"]?.stringValue, window: p["window"]?.intValue)
        }
        throw ComputerError.invalid("Give element (an id from ui_tree, like w0.3.1) or query (text on the element, like \"Save\").")
    }

    /// `ui_press {app, element | query+role?, action?}`: presses a button, menu item, checkbox, link...
    func uiPress(_ p: [String: JSONValue]) async throws -> JSONValue {
        let target = try await MainActor.run { try TargetApp.resolve(TargetApp.ref(p)) }
        try AXApp.checkAllowed(target)
        try await checkStillAllowedForUI()
        return try await axRun(target) { try Self.press(AXApp(target), p) }
    }

    private static func press(_ ax: AXApp, _ p: [String: JSONValue]) throws -> JSONValue {
        let (el, node) = try locate(ax, p)
        if node.enabled == false {
            throw ComputerError(.failed, "\(node.line.trimmingCharacters(in: .whitespaces)) is disabled.")
        }
        let available = AXApp.actions(el)
        let wanted: [String]
        if let a = p["action"]?.stringValue, !a.isEmpty {
            wanted = [a.hasPrefix("AX") ? a : "AX" + a.prefix(1).uppercased() + a.dropFirst()]
        } else {
            wanted = [kAXPressAction, kAXConfirmAction, kAXPickAction, "AXOpen"]
        }
        guard let action = wanted.first(where: available.contains) else {
            let names = available.map(UINode.shortAction).filter { !$0.isEmpty }
            throw ComputerError(.failed, "\(node.id) (\(UINode.shortRole(node.role))) can't be pressed\(names.isEmpty ? "" : "; it supports: \(names.joined(separator: ", "))").",
                                hint: "Press its parent or a child instead (see ui_tree), or use key with app for a keyboard shortcut.")
        }
        let err = AXUIElementPerformAction(el, action as CFString)
        guard err == .success else {
            throw ComputerError(.failed, "\(ax.target.name) refused \(UINode.shortAction(action)) on \(node.id) (Accessibility error \(err.rawValue)).")
        }
        return ["ok": true, "app": .string(ax.target.name), "element": .string(node.id),
                "pressed": .string(node.title ?? node.label ?? node.value ?? UINode.shortRole(node.role)),
                "action": .string(UINode.shortAction(action))]
    }

    /// `ui_set_value {app, element | query+role?, text}`: fills a text field (or sets a checkbox/slider)
    /// without keystrokes. The value is never echoed back.
    func uiSetValue(_ p: [String: JSONValue]) async throws -> JSONValue {
        guard let text = (p["text"] ?? p["value"])?.stringValue else { throw ComputerError.invalid("ui_set_value needs text (the new value).") }
        guard text.count <= configuration.typeTextLimit else {
            throw ComputerError(.tooLarge, "That text is too long (\(text.count) characters, limit \(configuration.typeTextLimit)).")
        }
        let target = try await MainActor.run { try TargetApp.resolve(TargetApp.ref(p)) }
        try AXApp.checkAllowed(target)
        try await checkStillAllowedForUI()
        return try await axRun(target) { try Self.setValue(AXApp(target), p, text) }
    }

    private static func setValue(_ ax: AXApp, _ p: [String: JSONValue], _ text: String) throws -> JSONValue {
        let (el, node) = try locate(ax, p)
        // Checkboxes, switches and radio buttons rarely accept a new AXValue;
        // press them when they are not already in the wanted state.
        if ["AXCheckBox", "AXRadioButton", "AXSwitch"].contains(node.role) {
            let on = ["1", "true", "on", "yes", "checked"].contains(text.lowercased())
            var current: CFTypeRef?
            AXUIElementCopyAttributeValue(el, kAXValueAttribute as CFString, &current)
            let isOn = ((current as? NSNumber)?.intValue ?? 0) == 1
            if isOn != on {
                let err = AXUIElementPerformAction(el, kAXPressAction as CFString)
                guard err == .success else {
                    throw ComputerError(.failed, "\(ax.target.name) did not let Acorn change \(node.id) (Accessibility error \(err.rawValue)).",
                                        hint: "Try ui_press on it instead.")
                }
            }
            return ["ok": true, "app": .string(ax.target.name), "element": .string(node.id), "checked": .bool(on)]
        }
        guard AXApp.isSettable(el, kAXValueAttribute) else {
            throw ComputerError(.failed, "\(node.id) (\(UINode.shortRole(node.role))) is not editable.",
                                hint: "Find the text field itself with ui_tree (it is marked editable).")
        }
        let value: CFTypeRef
        switch node.role {
        case "AXSlider":
            guard let d = Double(text) else { throw ComputerError.invalid("A slider needs a number.") }
            value = NSNumber(value: d)
        default:
            value = text as CFString
        }
        // Some fields only accept a value while focused; focusing an element inside
        // a background window does not activate the app.
        _ = AXUIElementSetAttributeValue(el, kAXFocusedAttribute as CFString, kCFBooleanTrue)
        let err = AXUIElementSetAttributeValue(el, kAXValueAttribute as CFString, value)
        guard err == .success else {
            throw ComputerError(.failed, "\(ax.target.name) refused the new value for \(node.id) (Accessibility error \(err.rawValue)).",
                                hint: "Use type with app to send it as keystrokes instead.")
        }
        // Tell web views and custom fields that the text changed.
        _ = AXUIElementPerformAction(el, kAXConfirmAction as CFString)
        return ["ok": true, "app": .string(ax.target.name), "element": .string(node.id), "characters": .int(text.count)]
    }

    /// `window_screenshot {app, window?}`: one window, even when covered by others.
    func windowScreenshot(_ p: [String: JSONValue]) async throws -> JSONValue {
        let target = try await MainActor.run { try TargetApp.resolve(TargetApp.ref(p)) }
        guard ComputerPermissions.screenRecording else { throw ComputerPermissions.screenRecordingError() }
        let content: SCShareableContent
        do {
            content = try await SCShareableContent.excludingDesktopWindows(true, onScreenWindowsOnly: false)
        } catch {
            throw ComputerError(.screenRecordingDenied, "macOS refused the screenshot: \(error.localizedDescription)",
                                hint: ComputerPermissions.screenRecordingError().hint)
        }
        let wins = content.windows
            .filter { $0.owningApplication?.processID == target.pid && $0.windowLayer == 0 && $0.frame.width > 40 && $0.frame.height > 40 }
        guard !wins.isEmpty else {
            throw ComputerError(.notFound, "\(target.name) has no window to capture.",
                                hint: "Open one with ui_press on a menu item, key {keys: \"cmd+n\", app: \"\(target.name)\"} or applescript.")
        }
        let wanted = p["title"]?.stringValue?.lowercased()
        let index = p["window"]?.intValue
        let window: SCWindow
        if let wanted, let w = wins.first(where: { ($0.title ?? "").lowercased().contains(wanted) }) {
            window = w
        } else if let index, wins.indices.contains(index) {
            window = wins[index]
        } else {
            // On-screen windows first, then the largest.
            window = wins.max { a, b in
                (a.isOnScreen ? 1 : 0, a.frame.width * a.frame.height) < (b.isOnScreen ? 1 : 0, b.frame.width * b.frame.height)
            }!
        }
        let filter = SCContentFilter(desktopIndependentWindow: window)
        let config = SCStreamConfiguration()
        let scale = Double(filter.pointPixelScale)
        let geometry = ScreenGeometry(displayBounds: CGRect(origin: .zero, size: window.frame.size), backingScale: scale)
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

    /// `key {keys, app}`: sends the keys to that app only (no focus change).
    func keyToApp(_ combos: [KeyCombo], app: String) async throws -> JSONValue {
        let target = try await MainActor.run { try TargetApp.resolve(app) }
        try AXApp.checkAllowed(target)
        try await checkStillAllowedForUI()
        for (i, combo) in combos.enumerated() {
            try Task.checkCancellation()
            guard combo.resolved(layout: KeyboardLayout.shared.lookup) != nil else {
                throw ComputerError.invalid("The key \"\(combo)\" can't be pressed on this keyboard. Use type for text.")
            }
            InputEvents.press(combo, toPid: target.pid)
            if i < combos.count - 1 { try await Task.sleep(for: .milliseconds(60)) }
        }
        return ["ok": true, "app": .string(target.name), "pressed": .string(combos.map(\.description).joined(separator: " "))]
    }

    /// `type {text, app}`: inserts the text at that app's focused text element through
    /// Accessibility; falls back to key events sent to the app's process.
    func typeToApp(_ text: String, app: String) async throws -> JSONValue {
        let target = try await MainActor.run { try TargetApp.resolve(app) }
        try AXApp.checkAllowed(target)
        try await checkStillAllowedForUI()
        let inserted = try await axRun(target) { () -> Bool in
            let ax = AXApp(target)
            guard !text.contains("\n"), let focused = AXApp.elementAttr(ax.root, kAXFocusedUIElementAttribute),
                  AXApp.isSettable(focused, kAXSelectedTextAttribute) else { return false }
            return AXUIElementSetAttributeValue(focused, kAXSelectedTextAttribute as CFString, text as CFString) == .success
        }
        if inserted {
            return ["ok": true, "app": .string(target.name), "typed": .int(text.count), "method": "accessibility"]
        }
        try await InputEvents.type(text, toPid: target.pid, isCancelled: { Task.isCancelled })
        return ["ok": true, "app": .string(target.name), "typed": .int(text.count), "method": "events"]
    }

    private func checkStillAllowedForUI() async throws {
        try Task.checkCancellation()
        let ok = await MainActor.run { safety.isEnabled && !safety.isStopped }
        if !ok { throw CancellationError() }
    }
}
#endif
