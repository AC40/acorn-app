#if DEBUG || ACORN_DRIVER
import AppKit
import ApplicationServices
import AcornKit
import AcornUI

/// A test driver inside the Mac app, for debug builds only.
///
/// macOS lets a process read its own accessibility tree, post events to its
/// own queue and capture its own windows without the Accessibility or Screen
/// Recording permission. So a script can drive the real app on a Mac where
/// nobody can click "Allow": start the app with `ACORN_DRIVER_DIR=<folder>`,
/// write one JSON command to `<folder>/cmd.json`, read `<folder>/out.txt`.
/// See `apple/Tools/macdrive.sh`. Release builds do not contain this file.
final class UIDriver {
    static let shared = UIDriver()
    private var dir = URL(fileURLWithPath: "/tmp")
    private var timer: Timer?
    private var eventNumber = 1
    private var lastTree: [String: Node] = [:]

    static func startIfRequested() {
        guard let d = ProcessInfo.processInfo.environment["ACORN_DRIVER_DIR"], !d.isEmpty else { return }
        shared.dir = URL(fileURLWithPath: (d as NSString).expandingTildeInPath)
        try? FileManager.default.createDirectory(at: shared.dir, withIntermediateDirectories: true)
        let t = Timer(timeInterval: 0.04, repeats: true) { _ in MainActor.assumeIsolated { shared.poll() } }
        RunLoop.main.add(t, forMode: .common)
        shared.timer = t
        try? "\(getpid())".write(to: shared.dir.appendingPathComponent("pid"), atomically: true, encoding: .utf8)
        shared.watchLaunch()
    }

    // MARK: Timing

    /// Milliseconds from the start of the process to the first time each
    /// launch step was true (`{"cmd":"launch"}` reports them).
    private var marks: [(String, Double)] = []
    private var launchTimer: Timer?

    private static let processStart: Date = {
        var mib = [CTL_KERN, KERN_PROC, KERN_PROC_PID, getpid()]
        var info = kinfo_proc()
        var size = MemoryLayout<kinfo_proc>.stride
        guard sysctl(&mib, 4, &info, &size, nil, 0) == 0 else { return Date() }
        let tv = info.kp_proc.p_starttime
        return Date(timeIntervalSince1970: Double(tv.tv_sec) + Double(tv.tv_usec) / 1e6)
    }()

    private func mark(_ name: String) {
        guard !marks.contains(where: { $0.0 == name }) else { return }
        marks.append((name, Date().timeIntervalSince(Self.processStart) * 1000))
    }

    private func watchLaunch() {
        mark("app-init")
        let t = Timer(timeInterval: 0.002, repeats: true) { _ in
            MainActor.assumeIsolated {
                let d = UIDriver.shared
                if NSApp.windows.contains(where: { $0.isVisible && $0.frame.width > 300 }) { d.mark("window-visible") }
                if let store = MacAppDelegate.app?.store {
                    if !store.bots.isEmpty { d.mark("bot-list-has-data") }
                    if store.streamState == .connected { d.mark("server-live") }
                    if store.hasLoaded { d.mark("store-loaded") }
                }
                if Date().timeIntervalSince(UIDriver.processStart) > 20 { d.launchTimer?.invalidate() }
            }
        }
        RunLoop.main.add(t, forMode: .common)
        launchTimer = t
    }

    private func launchReport() -> String {
        "ok " + marks.map { String(format: "%@=%.0fms", $0.0, $0.1) }.joined(separator: " ")
    }

    /// `{"cmd":"open-timed","handle":"qa-bot"}`: selects a bot and reports how
    /// long it took until its thread had items and the next frame was drawn.
    private var openResult: String?
    private var openTimer: Timer?
    private func openTimed(_ c: [String: Any]) throws -> String {
        guard let app = MacAppDelegate.app, let store = app.store else { throw Fail("no store") }
        guard let handle = c["handle"] as? String, let bot = store.bots.first(where: { $0.handle == handle }) else { throw Fail("no such bot") }
        let thread = store.thread(for: bot)
        let cached = thread.loaded
        let count = thread.items.count
        let start = Date()
        app.selection = .bot(bot.id)
        openResult = nil
        openTimer?.invalidate()
        let t = Timer(timeInterval: 0.002, repeats: true) { _ in
            MainActor.assumeIsolated {
                let waited = Date().timeIntervalSince(start)
                guard thread.loaded && !thread.items.isEmpty || waited > 10 else { return }
                UIDriver.shared.openTimer?.invalidate()
                UIDriver.shared.openTimer = nil
                let data = Date().timeIntervalSince(start) * 1000
                // After the items are in the model: one more pass of the main
                // queue and a flush, which is when the frame with them is committed.
                DispatchQueue.main.async {
                    CATransaction.flush()
                    DispatchQueue.main.async {
                        let drawn = Date().timeIntervalSince(start) * 1000
                        UIDriver.shared.openResult = String(format: "ok %@ items=%d cached=%@ hadItems=%d data=%.0fms drawn=%.0fms",
                                                            handle, thread.items.count, cached ? "yes" : "no", count, data, drawn)
                    }
                }
            }
        }
        RunLoop.main.add(t, forMode: .common)
        openTimer = t
        return "ok started"
    }

    private func poll() {
        let cmd = dir.appendingPathComponent("cmd.json")
        guard let data = try? Data(contentsOf: cmd) else { return }
        try? FileManager.default.removeItem(at: cmd)
        var out: String
        do {
            guard let obj = try JSONSerialization.jsonObject(with: data) as? [String: Any] else { throw Fail("not a JSON object") }
            out = try run(obj)
        } catch let f as Fail {
            out = "ERROR " + f.message
        } catch {
            out = "ERROR \(error)"
        }
        let tmp = dir.appendingPathComponent("out.tmp")
        try? out.write(to: tmp, atomically: true, encoding: .utf8)
        try? FileManager.default.moveItem(at: tmp, to: dir.appendingPathComponent("out.txt"))
    }

    struct Fail: Error { var message: String; init(_ m: String) { message = m } }

    struct Node {
        var id: String
        var role: String
        var label: String
        var value: String
        var ident: String
        var frame: CGRect // global, top-left origin
        var enabled: Bool
        var focused: Bool
        var actions: [String]
        var element: AXUIElement
    }

    // MARK: Commands

    private func run(_ c: [String: Any]) throws -> String {
        let name = c["cmd"] as? String ?? ""
        switch name {
        case "ping": return "ok pid \(getpid()) active=\(NSApp.isActive)"
        case "activate":
            NSApp.activate(ignoringOtherApps: true)
            (NSApp.mainWindow ?? NSApp.windows.first { $0.isVisible && $0.canBecomeMain })?.makeKeyAndOrderFront(nil)
            return "ok"
        case "windows": return windowsList()
        case "tree": return try tree(c)
        case "find": return try find(c).map(line).joined(separator: "\n")
        case "click", "rightclick", "doubleclick", "hover":
            let p = try point(c)
            click(at: p, kind: name, modifiers: flags(c["mods"] as? String))
            return "ok \(name) at \(Int(p.x)),\(Int(p.y))"
        case "drag":
            guard let fx = num(c["x"]), let fy = num(c["y"]), let tx = num(c["tx"]), let ty = num(c["ty"]) else { throw Fail("drag needs x,y,tx,ty") }
            drag(from: CGPoint(x: fx, y: fy), to: CGPoint(x: tx, y: ty))
            return "ok"
        case "press":
            let n = try one(c)
            let action = c["action"] as? String ?? "AXPress"
            let err = AXUIElementPerformAction(n.element, action as CFString)
            return err == .success ? "ok pressed \(line(n))" : "ERROR \(action) failed (\(err.rawValue)) on \(line(n))"
        case "focus":
            let n = try one(c)
            let err = AXUIElementSetAttributeValue(n.element, kAXFocusedAttribute as CFString, kCFBooleanTrue)
            return err == .success ? "ok" : "ERROR focus failed (\(err.rawValue))"
        case "type":
            guard let text = c["text"] as? String else { throw Fail("type needs text") }
            return type(text, viaKeys: c["keys"] as? Bool ?? false)
        case "key":
            guard let combo = c["keys"] as? String else { throw Fail("key needs keys, e.g. cmd+k or return") }
            return try key(combo)
        case "scroll":
            let p = try point(c)
            return scroll(at: p, dx: num(c["dx"]) ?? 0, dy: num(c["dy"]) ?? 0)
        case "shot":
            guard let path = c["path"] as? String else { throw Fail("shot needs path") }
            return try shot(path: (path as NSString).expandingTildeInPath, scale: num(c["scale"]) ?? 1, window: c["window"] as? Int, full: c["full"] as? Bool ?? false)
        case "menus": return menus(NSApp.mainMenu, depth: 0)
        case "menu":
            guard let path = c["path"] as? [String] else { throw Fail("menu needs path, e.g. [\"File\",\"New Bot\"]") }
            return try menu(path)
        case "resize":
            guard let w = targetWindow(c["window"] as? Int) else { throw Fail("no window") }
            var f = w.frame
            if let x = num(c["x"]) { f.origin.x = x }
            if let ww = num(c["w"]) { f.size.width = ww }
            if let hh = num(c["h"]) { f.origin.y += f.size.height - hh; f.size.height = hh }
            if let y = num(c["y"]) { f.origin.y = (NSScreen.screens.first?.frame.height ?? 0) - y - f.size.height }
            w.setFrame(f, display: true, animate: false)
            return "ok \(Int(w.frame.width))x\(Int(w.frame.height))"
        case "appearance":
            switch c["mode"] as? String {
            case "dark": NSApp.appearance = NSAppearance(named: .darkAqua)
            case "light": NSApp.appearance = NSAppearance(named: .aqua)
            default: NSApp.appearance = nil
            }
            return "ok"
        case "defaults":
            // {"cmd":"defaults","set":{"key":value}} or {"cmd":"defaults","remove":["key"]}
            for (k, v) in c["set"] as? [String: Any] ?? [:] { UserDefaults.standard.set(v, forKey: k) }
            for k in c["remove"] as? [String] ?? [] { UserDefaults.standard.removeObject(forKey: k) }
            return "ok"
        case "stats": return stats()
        case "launch": return launchReport()
        case "open-timed": return try openTimed(c)
        case "open-result": return openResult ?? "pending"
        case "close":
            guard let w = targetWindow(c["window"] as? Int) else { throw Fail("no window") }
            w.performClose(nil)
            return "ok"
        case "quit":
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.1) { NSApp.terminate(nil) }
            // An open sheet blocks terminate; a test run must still end.
            DispatchQueue.main.asyncAfter(deadline: .now() + 1.5) { exit(0) }
            return "ok"
        default:
            throw Fail("unknown cmd \(name)")
        }
    }

    // MARK: Windows

    private var screenHeight: CGFloat { NSScreen.screens.first?.frame.height ?? 0 }

    /// Visible windows, front to back.
    private var visibleWindows: [NSWindow] {
        NSApp.orderedWindows.filter { $0.isVisible && $0.frame.width > 1 && $0.alphaValue > 0 }
    }

    private func targetWindow(_ index: Int?) -> NSWindow? {
        if let index { return visibleWindows.indices.contains(index) ? visibleWindows[index] : nil }
        return NSApp.mainWindow ?? visibleWindows.first
    }

    private func globalFrame(_ w: NSWindow) -> CGRect {
        CGRect(x: w.frame.minX, y: screenHeight - w.frame.maxY, width: w.frame.width, height: w.frame.height)
    }

    private func windowsList() -> String {
        var lines: [String] = []
        for (i, w) in visibleWindows.enumerated() {
            let f = globalFrame(w)
            var flags: [String] = []
            if w.isKeyWindow { flags.append("key") }
            if w.isMainWindow { flags.append("main") }
            if w.sheetParent != nil { flags.append("sheet") }
            if w.level != .normal { flags.append("level=\(w.level.rawValue)") }
            lines.append("\(i) #\(w.windowNumber) \(String(describing: Swift.type(of: w))) \"\(w.title)\" [\(Int(f.minX)),\(Int(f.minY)) \(Int(f.width))x\(Int(f.height))] \(flags.joined(separator: " "))")
        }
        lines.append("active=\(NSApp.isActive) firstResponder=\(NSApp.keyWindow?.firstResponder.map { String(describing: Swift.type(of: $0)) } ?? "-")")
        return lines.joined(separator: "\n")
    }

    // MARK: Accessibility tree (own process: needs no permission)

    private func attr(_ el: AXUIElement, _ name: String) -> CFTypeRef? {
        var v: CFTypeRef?
        return AXUIElementCopyAttributeValue(el, name as CFString, &v) == .success ? v : nil
    }

    private func str(_ el: AXUIElement, _ name: String) -> String {
        guard let v = attr(el, name) else { return "" }
        if let s = v as? String { return s }
        if let n = v as? NSNumber { return n.stringValue }
        return ""
    }

    private func frame(_ el: AXUIElement) -> CGRect {
        var p = CGPoint.zero, s = CGSize.zero
        if let v = attr(el, kAXPositionAttribute) { AXValueGetValue(v as! AXValue, .cgPoint, &p) }
        if let v = attr(el, kAXSizeAttribute) { AXValueGetValue(v as! AXValue, .cgSize, &s) }
        return CGRect(origin: p, size: s)
    }

    private func node(_ el: AXUIElement, id: String) -> Node {
        var names: CFArray?
        AXUIElementCopyActionNames(el, &names)
        let actions = (names as? [String] ?? []).filter { !["AXShowMenu", "AXScrollToVisible", "AXShowDefaultUI", "AXShowAlternateUI"].contains($0) }
        var label = str(el, kAXTitleAttribute)
        let desc = str(el, kAXDescriptionAttribute)
        if label.isEmpty { label = desc } else if !desc.isEmpty && desc != label { label += " / " + desc }
        var role = str(el, kAXRoleAttribute)
        let sub = str(el, kAXSubroleAttribute)
        if !sub.isEmpty && sub != "AXStandardWindow" { role += ":" + sub.replacingOccurrences(of: "AX", with: "") }
        return Node(id: id, role: role.replacingOccurrences(of: "AX", with: ""), label: label, value: str(el, kAXValueAttribute),
                    ident: str(el, kAXIdentifierAttribute), frame: frame(el),
                    enabled: (attr(el, kAXEnabledAttribute) as? Bool) ?? true,
                    focused: (attr(el, kAXFocusedAttribute) as? Bool) ?? false,
                    actions: actions, element: el)
    }

    private func line(_ n: Node) -> String {
        var s = "\(n.id) \(n.role)"
        if !n.label.isEmpty { s += " \"\(n.label.prefix(120))\"" }
        if !n.value.isEmpty { s += " value=\"\(n.value.prefix(160).replacingOccurrences(of: "\n", with: "⏎"))\"" }
        if !n.ident.isEmpty { s += " #\(n.ident)" }
        s += " [\(Int(n.frame.minX)),\(Int(n.frame.minY)) \(Int(n.frame.width))x\(Int(n.frame.height))]"
        var flags = n.actions.map { $0.replacingOccurrences(of: "AX", with: "").lowercased() }
        if !n.enabled { flags.append("disabled") }
        if n.focused { flags.append("focused") }
        if !flags.isEmpty { s += " (" + flags.joined(separator: ",") + ")" }
        return s
    }

    private func walk(_ el: AXUIElement, id: String, depth: Int, into out: inout [(Int, Node)], limit: Int) {
        guard out.count < limit, depth < 60 else { return }
        let n = node(el, id: id)
        out.append((depth, n))
        let kids = attr(el, kAXChildrenAttribute) as? [AXUIElement] ?? []
        for (i, k) in kids.enumerated() { walk(k, id: id + "." + String(i), depth: depth + 1, into: &out, limit: limit) }
    }

    private func collect(menuBar: Bool = false, limit: Int = 4000) -> [(Int, Node)] {
        let app = AXUIElementCreateApplication(getpid())
        var out: [(Int, Node)] = []
        let kids = attr(app, kAXChildrenAttribute) as? [AXUIElement] ?? []
        var w = 0
        for k in kids {
            let role = str(k, kAXRoleAttribute)
            if role == "AXMenuBar" {
                if menuBar { walk(k, id: "mb", depth: 0, into: &out, limit: limit) }
                continue
            }
            walk(k, id: "w\(w)", depth: 0, into: &out, limit: limit)
            w += 1
        }
        lastTree = Dictionary(out.map { ($0.1.id, $0.1) }, uniquingKeysWith: { a, _ in a })
        return out
    }

    /// `{"cmd":"tree","all":false,"under":"w0.3","menubar":false}`. Without `all`,
    /// only nodes that carry a label, a value, an identifier or an action.
    private func tree(_ c: [String: Any]) throws -> String {
        let all = c["all"] as? Bool ?? false
        let under = c["under"] as? String
        let nodes = collect(menuBar: c["menubar"] as? Bool ?? false)
        var lines: [String] = []
        for (depth, n) in nodes {
            if let under, !(n.id == under || n.id.hasPrefix(under + ".")) { continue }
            let interesting = !n.label.isEmpty || !n.value.isEmpty || !n.ident.isEmpty || !n.actions.isEmpty || depth == 0
            if !all && !interesting { continue }
            lines.append(String(repeating: " ", count: min(depth, 24)) + line(n))
        }
        return lines.isEmpty ? "(no accessible windows)" : lines.joined(separator: "\n")
    }

    /// Matches by `id`, or by `text` (label, value or identifier; exact first,
    /// then contains), optional `role` and `nth`.
    private func find(_ c: [String: Any]) throws -> [Node] {
        let nodes = collect(menuBar: c["menubar"] as? Bool ?? false).map(\.1)
        if let id = c["id"] as? String {
            guard let n = nodes.first(where: { $0.id == id }) else { throw Fail("no element \(id)") }
            return [n]
        }
        guard let text = (c["text"] as? String)?.lowercased() else { throw Fail("give id or text") }
        let role = (c["role"] as? String)?.lowercased()
        // The window each tree root belongs to, so elements covered by a sheet
        // or another window in front are not matched.
        var owner: [(String, NSWindow)] = []
        for n in nodes where !n.id.contains(".") || ["Sheet", "Popover", "Menu", "Window"].contains(where: { n.role.hasPrefix($0) }) {
            if let w = visibleWindows.first(where: { w in
                let f = globalFrame(w)
                return abs(f.minX - n.frame.minX) < 3 && abs(f.minY - n.frame.minY) < 3 && abs(f.width - n.frame.width) < 3
            }) { owner.append((n.id, w)) }
        }
        func own(_ id: String) -> NSWindow? {
            owner.filter { id == $0.0 || id.hasPrefix($0.0 + ".") }.max { $0.0.count < $1.0.count }?.1
        }
        let includeCovered = c["covered"] as? Bool ?? false
        let cands = nodes.filter { n in
            guard n.frame.width > 0, n.frame.height > 0 else { return false }
            if let role, !n.role.lowercased().hasPrefix(role) { return false }
            if let under = c["under"] as? String, !(n.id == under || n.id.hasPrefix(under + ".")) { return false }
            // A window with a sheet takes no clicks.
            if !includeCovered, let mine = own(n.id), mine.attachedSheet != nil { return false }
            if !includeCovered, let mine = own(n.id),
               let top = window(at: CGPoint(x: n.frame.midX, y: n.frame.midY)), top !== mine { return false }
            return true
        }
        func fields(_ n: Node) -> [String] { [n.label.lowercased(), n.value.lowercased(), n.ident.lowercased()] + n.label.lowercased().components(separatedBy: " / ") }
        var hits = cands.filter { fields($0).contains(text) }
        if hits.isEmpty { hits = cands.filter { n in fields(n).contains { $0.contains(text) } } }
        if hits.isEmpty { throw Fail("nothing matches \"\(text)\"") }
        return hits
    }

    private func one(_ c: [String: Any]) throws -> Node {
        let hits = try find(c)
        let nth = c["nth"] as? Int ?? 0
        guard hits.indices.contains(nth) else { throw Fail("only \(hits.count) match(es)") }
        // Prefer the deepest element with an action when several nest (a button and its label).
        if c["nth"] == nil, let withAction = hits.first(where: { $0.actions.contains("AXPress") }) { return withAction }
        return hits[nth]
    }

    private func point(_ c: [String: Any]) throws -> CGPoint {
        if let x = num(c["x"]), let y = num(c["y"]) { return CGPoint(x: x, y: y) }
        let n = try one(c)
        let dx = num(c["ox"]) ?? 0, dy = num(c["oy"]) ?? 0
        return CGPoint(x: n.frame.midX + dx, y: n.frame.midY + dy)
    }

    private func num(_ v: Any?) -> CGFloat? {
        if let n = v as? NSNumber { return CGFloat(truncating: n) }
        return nil
    }

    // MARK: Mouse (events go to this app's own queue)

    private func window(at global: CGPoint) -> NSWindow? {
        let p = NSPoint(x: global.x, y: screenHeight - global.y)
        return visibleWindows.first { $0.frame.contains(p) && !$0.ignoresMouseEvents }
    }

    private func post(_ type: NSEvent.EventType, at global: CGPoint, clicks: Int = 1, modifiers: NSEvent.ModifierFlags = []) {
        guard let w = window(at: global) else { return }
        let inWindow = w.convertPoint(fromScreen: NSPoint(x: global.x, y: screenHeight - global.y))
        eventNumber += 1
        let down = [.leftMouseDown, .rightMouseDown, .leftMouseDragged].contains(type)
        if let e = NSEvent.mouseEvent(with: type, location: inWindow, modifierFlags: modifiers, timestamp: ProcessInfo.processInfo.systemUptime,
                                      windowNumber: w.windowNumber, context: nil, eventNumber: eventNumber, clickCount: clicks, pressure: down ? 1 : 0) {
            NSApp.postEvent(e, atStart: false)
        }
    }

    private func after(_ s: Double, _ work: @escaping @MainActor () -> Void) {
        DispatchQueue.main.asyncAfter(deadline: .now() + s) { MainActor.assumeIsolated { work() } }
    }

    private func click(at p: CGPoint, kind: String, modifiers: NSEvent.ModifierFlags) {
        // The real pointer goes there too, so hover states are the real ones.
        CGWarpMouseCursorPosition(p)
        post(.mouseMoved, at: p)
        guard kind != "hover" else { return }
        let downType: NSEvent.EventType = kind == "rightclick" ? .rightMouseDown : .leftMouseDown
        let upType: NSEvent.EventType = kind == "rightclick" ? .rightMouseUp : .leftMouseUp
        after(0.06) { self.post(downType, at: p, modifiers: modifiers) }
        after(0.12) { self.post(upType, at: p, modifiers: modifiers) }
        if kind == "doubleclick" {
            after(0.18) { self.post(downType, at: p, clicks: 2, modifiers: modifiers) }
            after(0.24) { self.post(upType, at: p, clicks: 2, modifiers: modifiers) }
        }
    }

    private func drag(from a: CGPoint, to b: CGPoint) {
        CGWarpMouseCursorPosition(a)
        post(.mouseMoved, at: a)
        after(0.05) { self.post(.leftMouseDown, at: a) }
        let steps = 12
        for i in 1...steps {
            let t = CGFloat(i) / CGFloat(steps)
            let p = CGPoint(x: a.x + (b.x - a.x) * t, y: a.y + (b.y - a.y) * t)
            after(0.08 + Double(i) * 0.02) { CGWarpMouseCursorPosition(p); self.post(.leftMouseDragged, at: p) }
        }
        after(0.08 + Double(steps + 2) * 0.02) { self.post(.leftMouseUp, at: b) }
    }

    private func scroll(at p: CGPoint, dx: CGFloat, dy: CGFloat) -> String {
        guard let w = window(at: p), let content = w.contentView else { return "ERROR no window there" }
        CGWarpMouseCursorPosition(p)
        let inWindow = w.convertPoint(fromScreen: NSPoint(x: p.x, y: screenHeight - p.y))
        let root = content.superview ?? content
        var v = root.hitTest(root.convert(inWindow, from: nil))
        while let cur = v, !(cur is NSScrollView) { v = cur.superview }
        guard let sv = v as? NSScrollView, let doc = sv.documentView else { return "ERROR no scroll view at that point" }
        let clip = sv.contentView
        var o = clip.bounds.origin
        // dy > 0 scrolls the content down (towards later content), like a wheel.
        let flipped = doc.isFlipped
        o.y += flipped ? dy : -dy
        o.x += dx
        let maxY = max(0, doc.frame.height - clip.bounds.height + sv.contentInsets.bottom)
        o.y = min(max(o.y, -sv.contentInsets.top), maxY)
        o.x = min(max(o.x, 0), max(0, doc.frame.width - clip.bounds.width))
        clip.scroll(to: o)
        sv.reflectScrolledClipView(clip)
        return "ok offset \(Int(o.x)),\(Int(o.y)) of \(Int(doc.frame.height))"
    }

    // MARK: Keyboard

    private static let keyCodes: [String: UInt16] = [
        "return": 36, "enter": 36, "tab": 48, "space": 49, "delete": 51, "backspace": 51, "escape": 53, "esc": 53,
        "left": 123, "right": 124, "down": 125, "up": 126, "home": 115, "end": 119, "pageup": 116, "pagedown": 121, "forwarddelete": 117,
        "a": 0, "s": 1, "d": 2, "f": 3, "h": 4, "g": 5, "z": 6, "x": 7, "c": 8, "v": 9, "b": 11, "q": 12, "w": 13, "e": 14, "r": 15,
        "y": 16, "t": 17, "1": 18, "2": 19, "3": 20, "4": 21, "6": 22, "5": 23, "=": 24, "9": 25, "7": 26, "-": 27, "8": 28, "0": 29,
        "]": 30, "o": 31, "u": 32, "[": 33, "i": 34, "p": 35, "l": 37, "j": 38, "'": 39, "k": 40, ";": 41, "\\": 42, ",": 43, "/": 44,
        "n": 45, "m": 46, ".": 47, "`": 50,
    ]
    private static let specialChars: [String: String] = [
        "return": "\r", "enter": "\r", "tab": "\t", "space": " ", "delete": "\u{7F}", "backspace": "\u{7F}", "escape": "\u{1B}", "esc": "\u{1B}",
        "left": "\u{F702}", "right": "\u{F703}", "down": "\u{F701}", "up": "\u{F700}", "home": "\u{F729}", "end": "\u{F72B}",
        "pageup": "\u{F72C}", "pagedown": "\u{F72D}", "forwarddelete": "\u{F728}",
    ]

    private func flags(_ s: String?) -> NSEvent.ModifierFlags {
        var f: NSEvent.ModifierFlags = []
        for part in (s ?? "").lowercased().split(separator: "+") {
            switch part {
            case "cmd", "command": f.insert(.command)
            case "shift": f.insert(.shift)
            case "opt", "option", "alt": f.insert(.option)
            case "ctrl", "control": f.insert(.control)
            default: break
            }
        }
        return f
    }

    private func postKey(code: UInt16, chars: String, plain: String, flags: NSEvent.ModifierFlags) {
        let win = NSApp.keyWindow?.windowNumber ?? 0
        for type in [NSEvent.EventType.keyDown, .keyUp] {
            if let e = NSEvent.keyEvent(with: type, location: .zero, modifierFlags: flags, timestamp: ProcessInfo.processInfo.systemUptime,
                                        windowNumber: win, context: nil, characters: chars, charactersIgnoringModifiers: plain, isARepeat: false, keyCode: code) {
                NSApp.postEvent(e, atStart: false)
            }
        }
    }

    private func key(_ combo: String) throws -> String {
        let parts = combo.lowercased().split(separator: "+").map(String.init)
        guard let last = parts.last else { throw Fail("empty key") }
        let f = flags(parts.dropLast().joined(separator: "+"))
        guard let code = Self.keyCodes[last] else { throw Fail("unknown key \(last)") }
        let plain = Self.specialChars[last] ?? last
        var f2 = f
        if ["left", "right", "up", "down", "home", "end", "pageup", "pagedown", "forwarddelete"].contains(last) { f2.insert([.function, .numericPad]) }
        postKey(code: code, chars: f.contains(.shift) && plain.count == 1 ? plain.uppercased() : plain, plain: plain, flags: f2)
        return "ok key \(combo) keyWindow=\(NSApp.keyWindow?.title ?? "-")"
    }

    private func type(_ text: String, viaKeys: Bool) -> String {
        if !viaKeys, let tv = NSApp.keyWindow?.firstResponder as? NSTextView {
            tv.insertText(text, replacementRange: tv.selectedRange())
            return "ok typed \(text.count) characters into the focused text view"
        }
        for ch in text {
            let s = String(ch)
            let lower = s.lowercased()
            let code = ch == "\n" ? 36 : (ch == " " ? 49 : (Self.keyCodes[lower] ?? 0))
            postKey(code: code, chars: ch == "\n" ? "\r" : s, plain: ch == "\n" ? "\r" : lower, flags: s != lower ? .shift : [])
        }
        return "ok typed \(text.count) characters as key events (first responder: \(NSApp.keyWindow?.firstResponder.map { String(describing: Swift.type(of: $0)) } ?? "-"))"
    }

    // MARK: Menus

    private func menus(_ menu: NSMenu?, depth: Int) -> String {
        guard let menu else { return "" }
        menu.update()
        var lines: [String] = []
        for item in menu.items {
            if item.isSeparatorItem { continue }
            var s = String(repeating: "  ", count: depth) + item.title
            if !item.keyEquivalent.isEmpty {
                var m = ""
                if item.keyEquivalentModifierMask.contains(.control) { m += "⌃" }
                if item.keyEquivalentModifierMask.contains(.option) { m += "⌥" }
                if item.keyEquivalentModifierMask.contains(.shift) { m += "⇧" }
                if item.keyEquivalentModifierMask.contains(.command) { m += "⌘" }
                s += "  [\(m)\(item.keyEquivalent)]"
            }
            if !item.isEnabled { s += "  (disabled)" }
            if item.state == .on { s += "  ✓" }
            lines.append(s)
            if let sub = item.submenu, depth < 3 { lines.append(menus(sub, depth: depth + 1)) }
        }
        return lines.filter { !$0.isEmpty }.joined(separator: "\n")
    }

    private func menu(_ path: [String]) throws -> String {
        var menu = NSApp.mainMenu
        for (i, title) in path.enumerated() {
            menu?.update()
            guard let m = menu, let idx = m.items.firstIndex(where: { $0.title == title }) else { throw Fail("no menu item \"\(title)\"") }
            let item = m.items[idx]
            if i == path.count - 1 {
                guard item.isEnabled else { throw Fail("\"\(title)\" is disabled") }
                m.performActionForItem(at: idx)
                return "ok"
            }
            menu = item.submenu
        }
        throw Fail("empty path")
    }

    // MARK: Screenshot (own windows only: needs no permission)

    private typealias CaptureFn = @convention(c) (CGRect, UInt32, UInt32, UInt32) -> Unmanaged<CGImage>?

    private func shot(path: String, scale: CGFloat, window index: Int?, full: Bool) throws -> String {
        let wins = index.flatMap { i in visibleWindows.indices.contains(i) ? [visibleWindows[i]] : nil } ?? visibleWindows
        guard !wins.isEmpty else { throw Fail("no visible window") }
        var rect = wins.map(globalFrame).reduce(CGRect.null) { $0.union($1) }
        if full, let s = NSScreen.screens.first { rect = CGRect(origin: .zero, size: s.frame.size) }
        rect = rect.integral
        var image: CGImage?
        var how = "window server"
        if let sym = dlsym(UnsafeMutableRawPointer(bitPattern: -2), "CGWindowListCreateImage") {
            let fn = unsafeBitCast(sym, to: CaptureFn.self)
            if let index, visibleWindows.indices.contains(index) {
                image = fn(rect, 8 /* including window */, UInt32(visibleWindows[index].windowNumber), 1 | 8)?.takeRetainedValue()
            } else {
                image = fn(rect, 1 /* on screen only */, 0, 8 /* best resolution */)?.takeRetainedValue()
            }
        }
        if image == nil || image!.width < 4 {
            how = "view cache"
            image = cached(wins, in: rect)
        }
        guard let image else { throw Fail("capture failed") }
        let outW = Int(rect.width * scale), outH = Int(rect.height * scale)
        guard let ctx = CGContext(data: nil, width: outW, height: outH, bitsPerComponent: 8, bytesPerRow: 0, space: CGColorSpace(name: CGColorSpace.sRGB)!,
                                  bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue) else { throw Fail("no context") }
        ctx.interpolationQuality = .high
        ctx.draw(image, in: CGRect(x: 0, y: 0, width: outW, height: outH))
        guard let scaled = ctx.makeImage(), let data = NSBitmapImageRep(cgImage: scaled).representation(using: .png, properties: [:]) else { throw Fail("encode failed") }
        try data.write(to: URL(fileURLWithPath: path))
        return "ok \(outW)x\(outH) via \(how) origin=\(Int(rect.minX)),\(Int(rect.minY)) (add origin to image points × \(1 / scale) for click coordinates)"
    }

    private func cached(_ wins: [NSWindow], in rect: CGRect) -> CGImage? {
        let s: CGFloat = 2
        guard let ctx = CGContext(data: nil, width: Int(rect.width * s), height: Int(rect.height * s), bitsPerComponent: 8, bytesPerRow: 0,
                                  space: CGColorSpace(name: CGColorSpace.sRGB)!, bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue) else { return nil }
        for w in wins.reversed() {
            guard let view = w.contentView?.superview ?? w.contentView, let rep = view.bitmapImageRepForCachingDisplay(in: view.bounds) else { continue }
            view.cacheDisplay(in: view.bounds, to: rep)
            guard let img = rep.cgImage else { continue }
            let f = globalFrame(w)
            ctx.draw(img, in: CGRect(x: (f.minX - rect.minX) * s, y: (rect.maxY - f.maxY) * s, width: f.width * s, height: f.height * s))
        }
        return ctx.makeImage()
    }

    // MARK: Stats

    private func stats() -> String {
        var info = task_vm_info_data_t()
        var count = mach_msg_type_number_t(MemoryLayout<task_vm_info_data_t>.size / MemoryLayout<integer_t>.size)
        let kr = withUnsafeMutablePointer(to: &info) { p in
            p.withMemoryRebound(to: integer_t.self, capacity: Int(count)) { task_info(mach_task_self_, task_flavor_t(TASK_VM_INFO), $0, &count) }
        }
        var usage = rusage()
        getrusage(RUSAGE_SELF, &usage)
        let cpu = Double(usage.ru_utime.tv_sec) + Double(usage.ru_utime.tv_usec) / 1e6 + Double(usage.ru_stime.tv_sec) + Double(usage.ru_stime.tv_usec) / 1e6
        let mb = kr == KERN_SUCCESS ? Double(info.phys_footprint) / 1_048_576 : -1
        return String(format: "ok footprint=%.1fMB cpu=%.2fs uptime=%.1fs", mb, cpu, ProcessInfo.processInfo.systemUptime - UIDriver.launchedAt)
    }

    static let launchedAt = ProcessInfo.processInfo.systemUptime
}
#endif
