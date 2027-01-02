import AcornUI
import AppKit
import SwiftUI

@MainActor extension Command {
    private enum AtSpot: String, CaseIterable { case click, hover }

    static var input: [Command] {
        [
            Command("type", "put a text into the message field (focus and type-ahead)") { f in
                let text = try f.text()
                return { typeAhead(text) }
            },
            Command("text", "replace the text of the message field (deletes up to 80 characters first)") { f in
                let text = try f.text(), delete = try Key("delete")
                return {
                    for _ in 0..<80 { delete.send(to: Shots.main) }
                    typeAhead(text)
                }
            },
            Command("keys", options: ["window"], "type a text key by key into the first responder") { f in
                let keys = try f.text().map { try Key($0 == "\n" ? "return" : String($0)) }, which = try f.window()
                return { for key in keys { key.send(to: try Shots.window(which)) } }
            },
            Command("key", options: ["mods", "window"], "a key press sent to the window's first responder: one character or\n" + Key.named.keys.sorted().joined(separator: ", ")
                + ";\n\"mods\":[" + Key.Mod.allCases.map { "\"\($0.rawValue)\"" }.joined(separator: ",") + "]") { f in
                let key = try Key(f.text(), mods: f.texts("mods") ?? []), which = try f.window()
                return { key.send(to: try Shots.window(which)) }
            },
            Command("shortcut", options: ["mods", "window"], "a key press through the app's own key handler; prints whether it took it") { f in
                let name = try f.text(), key = try Key(name, mods: f.texts("mods") ?? []), which = try f.window()
                return {
                    let w = try Shots.window(which)
                    print("shortcut", name, MacShortcuts.handle(key.event(.keyDown, in: w), app: Shots.app, in: w) ? "handled" : "not handled")
                }
            },
            Command("hold", options: ["window"], "one modifier goes down and stays down: command or option (none: up)") { f in
                let name = try f.text(), which = try f.window()
                guard let flags = name == "none" ? [] : Key.Mod(rawValue: name)?.flag else { throw Problem("no modifier \"\(name)\"") }
                return { MacShortcuts.flagsChanged(flags, app: Shots.app, in: try Shots.window(which)) }
            },
            plain("undo", "what Edit › Undo does (there is no menu here, so ⌘Z goes nowhere)") {
                guard let u = Shots.main.undoManager, u.canUndo else { throw Problem("nothing to undo") }
                print("undo", u.undoActionName)
                u.undo()
            },
            Command("click", options: ["count", "window"], "click at a point of the window, from its top left: [x,y] (\"count\":2: a double-click)") { f in
                let p = try f.point(), count = try f.whole("count") ?? 1, which = try f.window()
                return { try await Pointer.click(p, in: Shots.window(which), count: count) }
            },
            plain("titleCorners", "click the four corners of the area where the chat's title lights up under the pointer;\nfails when one of them does not switch the side panel") {
                try await Pointer.clickTitleCorners(in: Shots.main)
            },
            Command("hover", options: ["window"], "the pointer at a point, for the views only") { f in
                let p = try f.point(), which = try f.window()
                return { Pointer.hover(p, in: try Shots.window(which)) }
            },
            Command("drag", options: ["window", "ms"], "press, move and let go: [x1,y1,x2,y2]. Selects text and moves the line between\ncolumns (SwiftUI drag gestures do not hear it). \"ms\": the moves arrive one by one in that time,\nas from a hand, and the window lays itself out between them") { f in
                let p = try f.numbers(4), which = try f.window(), ms = try f.number("ms") ?? 0
                return { try Pointer.drag(CGPoint(x: p[0], y: p[1]), CGPoint(x: p[2], y: p[3]), in: Shots.window(which), over: ms) }
            },
            Command("at", options: ["do", "dx", "dy"], "click (\"do\":\"hover\": point at) these words of a message, wherever they are,\nor so many points beside them") { f in
                let words = try f.text(), what: AtSpot = try f.one("do") ?? .click
                let dx = try f.number("dx") ?? 0, dy = try f.number("dy") ?? 0
                return {
                    guard let found = Pointer.spot(of: words) else { throw Problem("not on screen: \(words)") }
                    let p = CGPoint(x: found.x + dx, y: found.y + dy)
                    print("at", words, Int(p.x), Int(p.y))
                    switch what {
                    case .click: try await Pointer.click(p, in: Shots.main)
                    case .hover: Pointer.hover(p, in: Shots.main)
                    }
                }
            },
            Command("rightClick", options: ["choose"], "print the menu of a right-click on these words of a message, without opening it;\n\"choose\": the item to use") { f in
                let words = try f.text(), title = try f.text("choose")
                return { try Pointer.menu(at: words, choose: title) }
            },
            Command("scroll", options: ["window", "every"], "scroll the longest page of the window (\"every\":true: all columns) to that point") { f in
                let y = try f.number(), which = try f.window(), every = try f.flag("every") ?? false
                return { try scroll(to: y, in: Shots.window(which), every: every) }
            },
            Command("scrollBy", "scroll the thread by so many points, as a wheel does") { f in
                let by = try f.number()
                return { try await wheel(by) }
            },
            Command("glide", "scroll the longest page for so many seconds and print how long a frame took") { f in
                let seconds = try f.number()
                return { try await glide(seconds) }
            },
            Command("paste", options: ["times"], "paste a text (from a clipboard of our own), as many times") { f in
                let text = try f.text(), times = try f.whole("times") ?? 1
                return { try paste(String(repeating: text, count: times), as: .string) }
            },
            Command("pasteFile", "paste a file next to the script") { f in
                let name = try f.text()
                return { try paste(Shots.folder.appendingPathComponent(name).absoluteString, as: .fileURL) }
            },
            Command("dragOver", options: ["files"], "hold files (next to the script) over a point") { f in
                let p = try f.point(), files = try f.texts("files") ?? []
                return { _ = try DropTarget.hold(p, files: files) }
            },
            Command("drop", options: ["files"], "drop them there") { f in
                let p = try f.point(), files = try f.texts("files") ?? []
                return {
                    let d = try DropTarget.hold(p, files: files)
                    print("dropped", d.view.prepareForDragOperation(d.info), d.view.performDragOperation(d.info))
                    d.view.concludeDragOperation(d.info)
                    DropTarget.held = nil
                }
            },
            plain("dragOut", "the held files leave the window again") { DropTarget.leave() },
        ]
    }

    private static func typeAhead(_ text: String) {
        Shots.app.composerTypeAhead = text
        Shots.app.composerFocusToken += 1
    }

    /// Into the message field only: it reads the clipboard we name. Any other
    /// text field would read the Mac's own clipboard, which is the user's.
    /// (Never `sendAction(to:)`: a view without `paste` throws, and an
    /// exception through a running Swift job breaks the process later on.)
    private static func paste(_ text: String, as type: NSPasteboard.PasteboardType) throws {
        let board = ComposerPasteboard.current
        board.clearContents()
        board.setString(text, forType: type)
        guard let view = Shots.main.firstResponder as? NSTextView, view.accessibilityIdentifier() == "composer.text" else {
            throw Problem("not pasted; the keyboard is in \(Shots.main.firstResponder.map { "\(Swift.type(of: $0))" } ?? "nothing")")
        }
        view.paste(nil)
    }

    private static func longest(_ all: [NSScrollView]) throws -> NSScrollView {
        guard let s = all.max(by: { ($0.documentView?.frame.height ?? 0) < ($1.documentView?.frame.height ?? 0) }) else { throw Problem("nothing to scroll") }
        return s
    }

    private static func scroll(to y: Double, in w: NSWindow, every: Bool) throws {
        let found = Shots.views(NSScrollView.self, in: w).filter { $0.frame.width > 300 }
        let one = try longest(found)
        for s in every ? found : [one] {
            guard let doc = s.documentView else { continue }
            let most = max(0, doc.frame.height - s.contentView.bounds.height)
            let top = min(y, most)
            s.contentView.scroll(to: NSPoint(x: 0, y: doc.isFlipped ? top : most - top))
            s.reflectScrolledClipView(s.contentView)
        }
    }

    private static func wheel(_ by: Double) async throws {
        guard let s = Shots.views(NSScrollView.self, in: Shots.main).filter({ ($0.documentView?.frame.height ?? 0) > $0.frame.height })
            .max(by: { $0.frame.width * $0.frame.height < $1.frame.width * $1.frame.height }) else { throw Problem("nothing to scroll") }
        print("scrollBy \(by): \(Int(s.contentView.bounds.origin.y)) of \(Int(s.documentView?.frame.height ?? 0))")
        var rest = by
        while abs(rest) >= 1 {
            let part = max(-60, min(60, rest))
            rest -= part
            if let e = CGEvent(scrollWheelEvent2Source: nil, units: .pixel, wheelCount: 1, wheel1: Int32(-part), wheel2: 0, wheel3: 0), let event = NSEvent(cgEvent: e) {
                s.scrollWheel(with: event)
            }
            try await Task.sleep(for: .milliseconds(12))
        }
        print("scrolled to \(Int(s.contentView.bounds.origin.y))")
    }

    private static func glide(_ seconds: Double) async throws {
        let main = Shots.main!
        let sv = try longest(Shots.views(NSScrollView.self, in: main).filter { !$0.isHiddenOrHasHiddenAncestor })
        var took: [Double] = []
        let start = CACurrentMediaTime(), from = sv.contentView.bounds.origin.y
        var y = from
        repeat {
            let t = CACurrentMediaTime()
            y += 60
            sv.contentView.scroll(to: NSPoint(x: 0, y: y))
            sv.reflectScrolledClipView(sv.contentView)
            main.layoutIfNeeded()
            main.displayIfNeeded()
            CATransaction.flush()
            took.append((CACurrentMediaTime() - t) * 1000)
            try await Task.sleep(for: .milliseconds(8))
        } while CACurrentMediaTime() - start < seconds
        took.sort()
        print(String(format: "glide %.0f to %.0f of %.0f pt, %d frames, p50 %.1f ms, p95 %.1f ms, max %.1f ms", from, sv.contentView.bounds.origin.y, sv.documentView?.frame.height ?? 0,
                     took.count, took[took.count / 2], took[took.count * 95 / 100], took.last!))
    }
}

struct Key {
    enum Mod: String, CaseIterable {
        case shift, option, command, control
        var flag: NSEvent.ModifierFlags {
            switch self {
            case .shift: .shift
            case .option: .option
            case .command: .command
            case .control: .control
            }
        }
    }

    static let named: [String: (chars: String, code: UInt16)] = [
        "up": ("\u{F700}", 126), "down": ("\u{F701}", 125), "left": ("\u{F702}", 123), "right": ("\u{F703}", 124),
        "pageUp": ("\u{F72C}", 116), "pageDown": ("\u{F72D}", 121), "home": ("\u{F729}", 115), "end": ("\u{F72B}", 119),
        "return": ("\r", 36), "tab": ("\t", 48), "escape": ("\u{1B}", 53), "delete": ("\u{7F}", 51), "space": (" ", 49),
    ]

    private let chars: String
    private let code: UInt16
    private var flags: NSEvent.ModifierFlags = []

    init(_ name: String, mods: [String] = []) throws {
        guard let key = Self.named[name] ?? (name.count == 1 ? (name, 0) : nil) else { throw Problem("no key \"\(name)\"") }
        (chars, code) = key
        for m in mods {
            guard let mod = Mod(rawValue: m) else { throw Problem("no modifier \"\(m)\"") }
            flags.insert(mod.flag)
        }
    }

    @MainActor func event(_ type: NSEvent.EventType, in w: NSWindow) -> NSEvent {
        NSEvent.keyEvent(with: type, location: .zero, modifierFlags: flags, timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: w.windowNumber,
                         context: nil, characters: chars, charactersIgnoringModifiers: chars, isARepeat: false, keyCode: code)!
    }

    @MainActor func send(to w: NSWindow) {
        let down = event(.keyDown, in: w)
        if w === Shots.main, w.attachedSheet == nil, MacShortcuts.handle(down, app: Shots.app, in: w) { return }
        if flags.contains(.command), w.performKeyEquivalent(with: down) { return }
        w.sendEvent(down)
        w.sendEvent(event(.keyUp, in: w))
    }
}

@MainActor enum Pointer {
    static func click(_ p: CGPoint, in w: NSWindow, count: Int = 1) async throws {
        let down = mouse(.leftMouseDown, p, in: w)
        if let root = w.contentView?.superview, let field = root.hitTest(root.convert(down.locationInWindow, from: nil)) as? NSTextView, field.isEditable {
            w.makeFirstResponder(field)
        }
        for n in 1...max(1, count) {
            // A switch waits for the release in the queue before the press returns.
            NSApp.postEvent(mouse(.leftMouseUp, p, in: w, count: n), atStart: false)
            w.sendEvent(mouse(.leftMouseDown, p, in: w, count: n))
            if let e = NSApp.nextEvent(matching: .leftMouseUp, until: .now, inMode: .default, dequeue: true) { w.sendEvent(e) }
            try await Task.sleep(for: .milliseconds(30))
        }
    }

    private static func slowClick(_ p: CGPoint, in w: NSWindow) async throws {
        w.sendEvent(mouse(.leftMouseDown, p, in: w))
        try await Task.sleep(for: .milliseconds(20))
        w.sendEvent(mouse(.leftMouseUp, p, in: w))
        try await Task.sleep(for: .milliseconds(450))
    }

    static func pressSidebarButton(in w: NSWindow) throws {
        guard let button = w.toolbar?.items.first(where: { $0.itemIdentifier.rawValue.hasSuffix("toggleSidebar") })?.view else { throw Problem("no sidebar button in the toolbar") }
        let area = areaThatLightsUp(button, in: w), middle = CGPoint(x: area.midX, y: area.midY)
        w.sendEvent(mouse(.leftMouseDown, middle, in: w))
        w.sendEvent(mouse(.leftMouseUp, middle, in: w))
    }

    private static func barButtonsThatLightUp(in w: NSWindow) -> [NSView] {
        func all(_ v: NSView) -> [NSView] { [v] + v.subviews.flatMap(all) }
        guard let frame = w.contentView?.superview else { return [] }
        return all(frame).filter { v in
            String(describing: type(of: v)).contains("ToolbarItemHostingView") && v.trackingAreas.contains { $0.options.contains(.inVisibleRect) }
        }
    }

    private static func areaThatLightsUp(_ button: NSView, in w: NSWindow) -> CGRect {
        let r = button.convert(button.bounds, to: nil)
        return CGRect(x: r.minX, y: w.frame.height - r.maxY, width: r.width, height: r.height)
    }

    private static var sidePanelState: [Bool] { [Shots.app.showsSidePanel, Shots.app.floatsDetails] }

    static func clickTitleCorners(in w: NSWindow) async throws {
        for button in barButtonsThatLightUp(in: w) {
            let before = sidePanelState, whole = areaThatLightsUp(button, in: w)
            try await slowClick(CGPoint(x: whole.midX, y: whole.midY), in: w)
            guard sidePanelState != before else { continue }
            var taken: [String] = []
            let corners: [(String, (CGRect) -> CGPoint)] = [
                ("top left", { CGPoint(x: $0.minX, y: $0.minY) }), ("top right", { CGPoint(x: $0.maxX, y: $0.minY) }),
                ("bottom left", { CGPoint(x: $0.minX, y: $0.maxY) }), ("bottom right", { CGPoint(x: $0.maxX, y: $0.maxY) }),
            ]
            for (name, corner) in corners {
                let was = sidePanelState, lit = areaThatLightsUp(button, in: w)
                try await slowClick(corner(lit.insetBy(dx: 1, dy: 1)), in: w)
                print("title lights up in", Int(lit.minX), Int(lit.minY), Int(lit.width), Int(lit.height), name, sidePanelState != was ? "took the click" : "DEAD")
                if sidePanelState != was { taken.append(name) }
            }
            if taken.count < 4 { throw Problem("the title lights up in its corners, but only these take a click: \(taken)") }
            return
        }
        throw Problem("no button of the toolbar switches the side panel")
    }

    private static func mouse(_ type: NSEvent.EventType, _ p: CGPoint, in w: NSWindow, count: Int = 1) -> NSEvent {
        NSEvent.mouseEvent(with: type, location: NSPoint(x: p.x, y: w.frame.height - p.y), modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
                           windowNumber: w.windowNumber, context: nil, eventNumber: 0, clickCount: count, pressure: type == .leftMouseUp ? 0 : 1)!
    }

    static func menu(at words: String, choose title: String?) throws {
        let w = Shots.main!
        guard let p = spot(of: words) else { throw Problem("not on screen: \(words)") }
        hover(p, in: w)
        let press = mouse(.rightMouseDown, p, in: w)
        var view = w.contentView.flatMap { $0.hitTest($0.superview?.convert(press.locationInWindow, from: nil) ?? press.locationInWindow) }
        var menu: NSMenu?
        while let v = view, menu == nil {
            if !(v is NSTextView) { menu = v.menu(for: press) }
            view = v.superview
        }
        guard let menu else { throw Problem("no menu there") }
        menu.delegate?.menuNeedsUpdate?(menu)
        for i in menu.items {
            print("menu", i.isSeparatorItem ? "—" : i.title, i.submenu.map { sub in
                "palette: \(sub.presentationStyle == .palette) " + sub.items.map { "\($0.title)\($0.state == .on ? "✓" : "") \($0.image.map { $0.isTemplate ? "template" : "color" } ?? "no picture")" }.joined(separator: ", ")
            } ?? "")
        }
        guard let title else { return }
        for m in [menu] + menu.items.compactMap(\.submenu) {
            if let i = m.items.firstIndex(where: { $0.title == title }) { return m.performActionForItem(at: i) }
        }
        throw Problem("no item \(title)")
    }

    static func hover(_ p: CGPoint, in w: NSWindow) {
        let e = mouse(.mouseMoved, p, in: w)
        for v in Shots.views(NSView.self, in: w) {
            for area in v.trackingAreas {
                let inside = (area.options.contains(.inVisibleRect) ? v.visibleRect : area.rect).contains(v.convert(e.locationInWindow, from: nil))
                guard let owner = area.owner as? NSResponder else { continue }
                let key = ObjectIdentifier(area)
                if inside {
                    if entered.insert(key).inserted, let enter = crossing(.mouseEntered, e, area) { owner.mouseEntered(with: enter) }
                    if area.options.contains(.mouseMoved) { owner.mouseMoved(with: e) }
                } else if entered.remove(key) != nil, let exit = crossing(.mouseExited, e, area) { owner.mouseExited(with: exit) }
            }
        }
    }

    private static var entered: Set<ObjectIdentifier> = []

    private static func crossing(_ type: NSEvent.EventType, _ e: NSEvent, _ area: NSTrackingArea) -> NSEvent? {
        NSEvent.enterExitEvent(with: type, location: e.locationInWindow, modifierFlags: [], timestamp: e.timestamp, windowNumber: e.windowNumber, context: nil,
                               eventNumber: 0, trackingNumber: unsafeBitCast(area, to: Int.self), userData: nil)
    }

    private static var movesToCome: [NSEvent] = []

    private static func nextMove() -> Bool {
        guard !movesToCome.isEmpty else { return false }
        NSApp.postEvent(movesToCome.removeFirst(), atStart: false)
        return true
    }

    /// The text view tracks the mouse in its own loop: the moves and the
    /// release wait in the queue when the press arrives.
    static func drag(_ a: CGPoint, _ b: CGPoint, in w: NSWindow, over ms: Double = 0) throws {
        let down = mouse(.leftMouseDown, a, in: w)
        // To the view directly: a window that is not key drops the first press.
        guard let root = w.contentView, let view = root.hitTest(root.superview?.convert(down.locationInWindow, from: nil) ?? down.locationInWindow) else { throw Problem("nothing there to drag in") }
        let steps = max(6, Int(ms / 16))
        let moves = (1...steps).map { i in
            let t = Double(i) / Double(steps)
            return mouse(.leftMouseDragged, CGPoint(x: a.x + (b.x - a.x) * t, y: a.y + (b.y - a.y) * t), in: w)
        } + [mouse(.leftMouseUp, b, in: w)]
        if ms > 0 {
            movesToCome = moves
            let hand = Timer(timeInterval: ms / 1000 / Double(steps), repeats: true) { timer in
                if !MainActor.assumeIsolated({ nextMove() }) { timer.invalidate() }
            }
            RunLoop.main.add(hand, forMode: .common)
        } else {
            for e in moves { NSApp.postEvent(e, atStart: false) }
        }
        print("drag in", type(of: view))
        w.makeFirstResponder(view)
        view.mouseDown(with: down)
        if ms == 0 { sendMovesThatTheViewLeft(to: view) }
    }

    private static func sendMovesThatTheViewLeft(to view: NSView) {
        while let e = NSApp.nextEvent(matching: [.leftMouseDragged, .leftMouseUp], until: .now, inMode: .default, dequeue: true) {
            if e.type == .leftMouseUp { view.mouseUp(with: e) } else { view.mouseDragged(with: e) }
        }
    }

    static func spot(of words: String) -> CGPoint? {
        var spot: CGPoint?
        for t in Shots.textsOnScreen {
            let r = (t.string as NSString).range(of: words)
            guard r.location != NSNotFound, let m = t.layoutManager, let box = t.textContainer else { continue }
            let b = m.boundingRect(forGlyphRange: m.glyphRange(forCharacterRange: r, actualCharacterRange: nil), in: box).offsetBy(dx: t.textContainerOrigin.x, dy: t.textContainerOrigin.y)
            let p = t.convert(CGPoint(x: b.midX, y: b.midY), to: nil)
            spot = CGPoint(x: p.x, y: Shots.main.frame.height - p.y)
        }
        return spot
    }
}

@MainActor enum DropTarget {
    static var held: (view: NSView, info: FakeDrag)?

    static func hold(_ p: CGPoint, files: [String]) throws -> (view: NSView, info: FakeDrag) {
        let main = Shots.main!
        let info = FakeDrag(files: files.map { Shots.folder.appendingPathComponent($0) }, window: main, point: NSPoint(x: p.x, y: main.frame.height - p.y))
        guard let view = view(at: info.point, in: main) else { throw Problem("nothing takes drops there") }
        if let held, held.view !== view { leave() }
        print("drag over", type(of: view), "operation", view.draggingEntered(info).rawValue, view.draggingUpdated(info).rawValue)
        held = (view, info)
        RunLoop.main.run(until: Date(timeIntervalSinceNow: 0.3))
        print("held", view.draggingUpdated(info).rawValue)
        return (view, info)
    }

    static func leave() {
        if let held { held.view.draggingExited(held.info) }
        held = nil
    }

    private static func view(at loc: NSPoint, in w: NSWindow) -> NSView? {
        guard let root = w.contentView else { return nil }
        var v = root.hitTest(root.superview?.convert(loc, from: nil) ?? loc)
        while let view = v, view.registeredDraggedTypes.isEmpty { v = view.superview }
        if v != nil { return v }
        var found: NSView?
        func look(_ view: NSView) {
            if !view.registeredDraggedTypes.isEmpty, !view.isHidden, view.bounds.contains(view.convert(loc, from: nil)) { found = view }
            view.subviews.forEach(look)
        }
        look(root.superview ?? root)
        return found
    }
}
