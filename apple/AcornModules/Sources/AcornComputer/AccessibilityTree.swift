#if os(macOS)
import AppKit
import ApplicationServices
import Foundation

/// A running app that a background action targets.
struct TargetApp: Sendable {
    var name: String
    var bundleId: String?
    var pid: pid_t

    /// Finds a running app by name ("Notes"), bundle id ("com.apple.Notes") or pid ("4711").
    /// Never Acorn itself (unless a check tool says so): a bot could press "Allow"
    /// on the card that asks the user about this very bot.
    @MainActor
    static func resolve(_ ref: String, allowsOwnProcess: Bool) throws -> TargetApp {
        let own = TargetApp(name: ProcessInfo.processInfo.processName, bundleId: Bundle.main.bundleIdentifier, pid: getpid())
        let found = ref == String(own.pid) ? own : try find(ref)
        if found.pid == own.pid || (found.bundleId != nil && found.bundleId == own.bundleId) {
            guard allowsOwnProcess else { throw ownAppError() }
        }
        return found
    }

    static func ownAppError() -> ComputerError {
        ComputerError(.actionNotAllowed, "Bots can't use Acorn's own windows.", hint: "Ask the user to do this step.")
    }

    @MainActor
    private static func find(_ ref: String) throws -> TargetApp {
        let apps = NSWorkspace.shared.runningApplications
        let lower = ref.lowercased()
        let stripped = lower.hasSuffix(".app") ? String(lower.dropLast(4)) : lower
        guard let a = apps.first(where: { String($0.processIdentifier) == ref }) ?? apps.first(where: {
            $0.bundleIdentifier?.lowercased() == lower
        }) ?? apps.first(where: {
            $0.localizedName?.lowercased() == stripped
        }) ?? apps.first(where: {
            $0.activationPolicy == .regular && ($0.localizedName?.lowercased().hasPrefix(stripped) ?? false)
        }) else {
            throw ComputerError(.notFound, "\"\(ref)\" is not running on this Mac.",
                                hint: "Start it without bringing it to the front with open {target: \"\(ref)\", background: true}, then try again. Open apps: \(AppActions.runningApps().map(\.name).joined(separator: ", ")).")
        }
        return TargetApp(name: a.localizedName ?? a.bundleIdentifier ?? "pid \(a.processIdentifier)",
                         bundleId: a.bundleIdentifier, pid: a.processIdentifier)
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
    var actions: [UIAction]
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
            o["frame"] = ["x": .number(frame.minX.rounded()), "y": .number(frame.minY.rounded()),
                          "width": .number(frame.width.rounded()), "height": .number(frame.height.rounded())]
        }
        if !actions.isEmpty { o["actions"] = .array(actions.map { .string($0.rawValue) }) }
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
        var flags = actions.map(\.rawValue)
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

    /// Roles that are only layout and carry nothing to act on or read.
    var isNoise: Bool {
        let layout: Set<String> = ["AXGroup", "AXSplitGroup", "AXScrollArea", "AXLayoutArea", "AXLayoutItem", "AXUnknown", "AXSplitter", "AXGrowArea"]
        let hasText = [title, label, value, identifier, placeholder].contains { ($0 ?? "").isEmpty == false }
        return layout.contains(role) && !hasText && actions.isEmpty && !settable
    }
}

/// Accessibility access to one app's elements. Every call is IPC to that app.
struct AXApp: @unchecked Sendable {
    let target: TargetApp
    let root: AXUIElement

    init(_ target: TargetApp) {
        self.target = target
        root = AXUIElementCreateApplication(target.pid)
        _ = Self.patience
    }

    /// An app that hangs blocks each call for 3 s at most. Set on one element it
    /// counts for that element only; on the system-wide one it counts for all.
    private static let patience = AXUIElementSetMessagingTimeout(AXUIElementCreateSystemWide(), 3)

    static func value(_ el: AXUIElement, _ name: String) -> CFTypeRef? {
        var v: CFTypeRef?
        return AXUIElementCopyAttributeValue(el, name as CFString, &v) == .success ? v : nil
    }

    /// Several attributes in one call to the app. What an element does not have is left out.
    static func values(_ el: AXUIElement, _ names: [String]) -> [String: CFTypeRef] {
        var list: CFArray?
        guard AXUIElementCopyMultipleAttributeValues(el, names as CFArray, [], &list) == .success,
              let list = list as? [CFTypeRef], list.count == names.count else { return [:] }
        return Dictionary(uniqueKeysWithValues: zip(names, list).filter { _, v in
            // An attribute that failed comes as its error.
            !(CFGetTypeID(v) == AXValueGetTypeID() && AXValueGetType(v as! AXValue) == .axError) // swiftlint:disable:this force_cast
        })
    }

    /// An attribute that holds another element (checked, since CF casts always "succeed").
    static func elementAttr(_ el: AXUIElement, _ name: String) -> AXUIElement? {
        guard let v = value(el, name), CFGetTypeID(v) == AXUIElementGetTypeID() else { return nil }
        return (v as! AXUIElement) // swiftlint:disable:this force_cast
    }

    static func string(_ el: AXUIElement, _ name: String) -> String? { value(el, name).flatMap(string) }

    private static func string(_ v: CFTypeRef) -> String? {
        if let s = v as? String { return s }
        if let n = v as? NSNumber { return n.stringValue }
        if let u = v as? URL { return u.absoluteString }
        return nil
    }

    static func children(_ el: AXUIElement) -> [AXUIElement] {
        value(el, kAXChildrenAttribute) as? [AXUIElement] ?? []
    }

    private static func frame(_ position: CFTypeRef?, _ size: CFTypeRef?) -> CGRect? {
        var p = CGPoint.zero, s = CGSize.zero
        guard let position, let size, CFGetTypeID(position) == AXValueGetTypeID(), CFGetTypeID(size) == AXValueGetTypeID(),
              AXValueGetValue(position as! AXValue, .cgPoint, &p), AXValueGetValue(size as! AXValue, .cgSize, &s),
              [p.x, p.y, s.width, s.height].allSatisfy(\.isFinite) else { return nil } // swiftlint:disable:this force_cast
        return CGRect(origin: p, size: s)
    }

    static func actions(_ el: AXUIElement) -> [UIAction] {
        var names: CFArray?
        guard AXUIElementCopyActionNames(el, &names) == .success, let list = names as? [String] else { return [] }
        return list.compactMap(UIAction.init(name:))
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

    private static let shown = [kAXRoleAttribute, kAXSubroleAttribute, kAXTitleAttribute, kAXDescriptionAttribute, kAXHelpAttribute, kAXValueAttribute,
                                kAXIdentifierAttribute, kAXPlaceholderValueAttribute, kAXEnabledAttribute, kAXFocusedAttribute, kAXPositionAttribute, kAXSizeAttribute]
    private static let editable: Set<String> = ["AXTextField", "AXTextArea", "AXComboBox", "AXSearchField", "AXSlider", "AXCheckBox"]

    func node(_ el: AXUIElement, id: String, depth: Int) -> UINode {
        let v = Self.values(el, Self.shown)
        func text(_ name: String) -> String? { v[name].flatMap(Self.string) }
        let role = text(kAXRoleAttribute) ?? "AXUnknown", subrole = text(kAXSubroleAttribute)
        var value = text(kAXValueAttribute)
        // Never read back what is in a password field.
        if subrole == kAXSecureTextFieldSubrole { value = value.map { String(repeating: "•", count: min($0.count, 8)) } }
        return UINode(id: id, depth: depth, role: role, subrole: subrole, title: text(kAXTitleAttribute),
                      label: text(kAXDescriptionAttribute) ?? text(kAXHelpAttribute), value: value,
                      identifier: text(kAXIdentifierAttribute), placeholder: text(kAXPlaceholderValueAttribute),
                      enabled: v[kAXEnabledAttribute] as? Bool, focused: v[kAXFocusedAttribute] as? Bool,
                      frame: Self.frame(v[kAXPositionAttribute], v[kAXSizeAttribute]), actions: Self.actions(el),
                      settable: Self.editable.contains(role) && Self.isSettable(el, kAXValueAttribute))
    }

    /// Walks the windows (or one window) depth first. Ids are paths: `w0.3.1` is the
    /// second child of the fourth child of the front window. Layout-only groups are
    /// left out of the list but still count in the path.
    func tree(window: Int?, maxDepth: Int, maxNodes: Int) throws -> (nodes: [UINode], truncated: Bool, windowCount: Int) {
        let wins = try windows()
        var out: [UINode] = []
        var truncated = false
        var ancestors: [AXUIElement] = [root]
        func walk(_ el: AXUIElement, _ id: String, _ depth: Int) throws {
            try Task.checkCancellation()
            if out.count >= maxNodes { truncated = true; return }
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
                try walk(c, "\(id).\(i)", depth + 1)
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
        for i in indices { try walk(wins[i], "w\(i)", 0) }
        // The menu bar is useful for commands but long: only its top items.
        if window == nil, let bar = Self.elementAttr(root, kAXMenuBarAttribute), out.count < maxNodes {
            for (i, item) in Self.children(bar).enumerated() where out.count < maxNodes {
                try Task.checkCancellation()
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

    func locate(_ ref: ComputerCommand.ElementRef) throws -> (AXUIElement, UINode) {
        switch ref {
        case .id(let id):
            let el = try element(id: id)
            return (el, node(el, id: id, depth: 0))
        case .query(let query, let role, let window):
            return try find(query: query, role: role, window: window)
        }
    }

    /// Finds the best element whose title, label, value, identifier or placeholder matches `query`.
    /// Exact (case-insensitive) matches win over "contains"; an optional role narrows it.
    private func find(query: String, role: String?, window: Int?) throws -> (AXUIElement, UINode) {
        let (nodes, _, _) = try tree(window: window, maxDepth: 30, maxNodes: 4000)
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
            list.first { !$0.actions.isEmpty || $0.settable } ?? list.first
        }
        guard let hit = rank(exact) ?? rank(partial) else {
            throw ComputerError(.notFound, "No element matching \"\(query)\"\(role.map { " with role \($0)" } ?? "") in \(target.name).",
                                hint: "Call ui_tree to see what the window contains.")
        }
        return (try element(id: hit.id), hit)
    }
}
#endif
