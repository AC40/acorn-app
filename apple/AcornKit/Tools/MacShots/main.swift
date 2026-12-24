// Screenshots of the real Mac UI (window, toolbar, sidebar, pages) against a
// live server, without the user's screen: the windows sit far off screen in a
// process that never activates, input goes to the window directly (the
// pointer never moves) and pictures come from the window server for our own
// windows only (no Screen Recording permission needed).
//
//   ACORN_URL=http://server:7777 ACORN_TOKEN=… swift run MacShots script.jsonl outdir
//
// One JSON command per line:
//   {"size":[1000,700]}            main window size (points)
//   {"select":"inbox"|"routines"|"files"|"connections"|"secrets"|"bot:<name>"|"group:<name>"}
//   {"task":"<title>"}             open the background task with that title ("" closes it)
//   {"inspector":true}             show or hide the bot's side panel
//   {"theme":"acorn"|"quiet"|"glass"}   {"scheme":"light"|"dark"}
//   {"contrast":true}              Increase Contrast, for Acorn's own colours
//   {"default":["key","text"]}     set a text in UserDefaults ("" removes it), e.g. customShortcuts
//   {"library":{"pins":["tasks"],"folded":false,"more":true}}  the sidebar's Library (any of the three)
//   {"palette":true}               open the command palette
//   {"action":"find"}              run an app action (AppAction raw value), as its shortcut would
//   {"jump":"budget"}              search the selected bot's messages and open the newest hit
//   {"type":"/mo"}                 put text into the composer (focus + type-ahead)
//   {"keys":"abc"}                 type key by key into the first responder
//   {"click":[x,y]}                click at window point (top-left origin)
//                                  ("count":2 = double-click; "window":"sheet"|"popover" here
//                                  and for key and keys: into that window)
//   {"active":true}                the window acts as the key window for its own views
//                                  (taps and focus work; the system's focus stays)
//   {"undo":true}                  what Edit › Undo does (there is no menu here, so ⌘Z goes nowhere)
//   {"borderless":true}            no title bar: AppKit keeps taps from the views of a titled
//                                  window that is not on screen (buttons work in both)
//   {"hover":[x,y]}                the pointer at a window point, for the views only (the real one stays)
//   {"drag":[x1,y1,x2,y2]}         press, move and let go: selects text (SwiftUI drag gestures do not hear it)
//   {"key":"down"}                 a key press sent to the window's first responder
//                                  (up, down, pageUp, pageDown, home, end, return, tab, escape, or one character;
//                                  "mods":["shift","option","command","control"])
//   {"text":"/mo"}                 replace the composer text (deletes up to 80 characters first)
//   {"settings":"appearance"}      open the Settings window on that tab
//   {"setting":"dark"}             the first hit of the search in Settings, opened as ⌘K does
//   {"quick":"17 times 3?"}        the quick message, off screen ("bot":"Ada"; "send":true sends it; window "quick")
//   {"notificationAccess":"denied"|"notAsked"|"allowed"}  what Settings › Notifications shows as the system's answer
//   {"botSettings":"<bot name>"}   open Bot Settings for that bot ({"botSettings":""} closes it)
//                                  ("page":"brain": on that page)
//                                  ("window":"settings"|"sheet" clicks there)
//   {"scroll":400}                 scroll the page to that point ("window":"sheet": the sheet in front; "every":true: all columns)
//   {"newBot":true}                show or hide the New Bot sheet ({"shortcuts":true}: the shortcut page)
//   {"newGroup":true}              show or hide the New Group sheet
//   {"editGroup":"<group name>"}   open Edit Group for that group ({"editGroup":""} closes it)
//   {"net":"offline"|"refuse"|"hang"|"slow"|"up"} the server cannot be reached, refuses messages, lets them hang, takes 4 s for a file (for our requests only)
//   {"quote":"some words"}         quote words of the selected bot; {"quoteLines":[4,7]} lines of plan.txt in Shared
//   {"paste":"text","times":90}    paste a text (from a clipboard of our own), as many times
//   {"pasteFile":"picture.png"}    paste a file next to the script
//   {"dragOver":[x,y],"files":["a.txt"]}  hold files (next to the script) over a point; {"drop":[x,y],"files":[…]} drops them
//   {"screenAccess":false}         what macOS says about Screen Recording
//   {"unsent":true}                print the unsent messages on this device
//   click, drag, key and keys take "window":"sheet" as well
//   {"chat":"<name>","do":"pin"|"unpin"|"up"|"down"|"mute"|"unmute"|"hide"|"show"|"unread"|"read"|"snooze"|"wake"|"rename"|"delete"|"window"|"snoozeSheet"|"duplicateSheet"|"newSection"}
//                                  what the chat's menu does ("minutes": how long a snooze is, default 60)
//   {"section":"Work","bots":["Ada"]}  make a section with these chats ({"fold":"Work"} folds or opens it)
//   {"openNote":"<title>"}         click an inbox note; {"deleteNote":…}, {"snoozeNote":…}, {"unreadNote":…}
//   {"remove":"routine"|"secret"|"rule"|"memory","title":"…"}  delete it as its screen does; {"closeSheets":true}
//   {"undo":true}                  the Undo button of the toast
//   {"shortcut":"1","mods":["command"]}  a key press through the app's own key handler ("window":"chat" for the chat window)
//   {"holdCommand":true}           ⌘ goes down (false: up)
//   {"list":true}                  print the list as it is on screen
//   {"routine":"<name>"}           open a routine ("edit":true: its editor; "new": a new one; "" closes it)
//   {"selection":true}             print the sidebar selection
//   {"switch":"key","on":false}    turn one of our own settings on or off
//   {"textfit":"<label>"}          check that message texts fit their rows
//   {"apple":{"on":["mail"],"denied":["notes"],"noSend":["mail"]}}  made-up Apple data on this device, with these switches
//   {"front":false}                as if the user had gone to another app (true at the start: what is
//                                  on screen counts as seen)
//   {"scrollBy":-900}              scroll the thread by so many points, as a wheel does
//   {"visible":true}               print the first words of the texts on screen, from the top
//   {"at":"@willow","do":"click"}  click ("hover": point at) these words of a message, wherever they are
//                                  ("dx","dy": so many points beside them)
//   {"speech":{"permission":"denied"}}  made-up microphones, speakers and words (SpeechStandIn);
//                                  the keys given replace the ones of `Shots.speech`. No run of this
//                                  tool ever opens a microphone or makes a sound.
//   {"defaults":{"key":true}}      set values of any kind in UserDefaults (null removes one)
//   {"menus":true}                 print what each pop-up menu of the window offers ("window" as above)
//   {"lock":"on"|"locked"|"open"|"off"}  the app lock, with a stand-in for Touch ID (never the real question)
//   {"readable":["Ada"]}           print whether VoiceOver and other readers find these words in Acorn's
//                                  windows, and all they find in the title bars ("lock" hides them all)
//   {"share":"<text>","to":"<bot>"}  a shared item that waits for the server
//                                  ("gone":true: for a bot that is not in the list)
//   {"wait":500}                   milliseconds
//   {"frames":"fold","count":30,"every":12}  pictures every few ms for an animation (after a click)
//   {"shot":"name"}                main window → outdir/name.png ({"shot":"x","window":"settings"|"sheet"|"settingsSheet"|"popover"})
//   {"dump":true}                  print what the store holds (connections, skills, commands)
import AppKit
import SwiftUI
import AcornKit
import AcornUI
import AcornApple
import AcornFixtures
import AppleFixtures

/// The texts of our own windows, by the interface VoiceOver uses. For the own
/// process it needs no permission, and is answered on the calling thread: only
/// the main one will do, on another SwiftUI waits forever.
@MainActor enum Reader {
    static func words(_ e: AXUIElement, inBar: Bool = false, depth: Int = 0) -> (all: [String], bars: [String]) {
        func get(_ key: String) -> CFTypeRef? {
            var v: CFTypeRef?
            return AXUIElementCopyAttributeValue(e, key as CFString, &v) == .success ? v : nil
        }
        let role = get("AXRole") as? String ?? ""
        guard depth < 60, role != "AXMenuBar" else { return ([], []) }
        let bar = inBar || role == "AXToolbar"
        var all = ["AXTitle", "AXValue", "AXDescription"].compactMap { get($0) as? String }.filter { !$0.isEmpty }
        var bars = bar ? all : []
        for c in get("AXChildren") as? [AXUIElement] ?? [] {
            let inside = words(c, inBar: bar, depth: depth + 1)
            all += inside.all
            bars += inside.bars
        }
        return (all, bars)
    }
}

/// The server as our requests see it: there, away, or refusing messages.
final class SwitchTransport: HTTPTransport, @unchecked Sendable {
    private let lock = NSLock()
    private var _mode = "up"
    var mode: String {
        get { lock.withLock { _mode } }
        set { lock.withLock { _mode = newValue } }
    }
    let real = URLSessionTransport()
    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        switch mode {
        case "offline": throw URLError(.cannotConnectToHost)
        case "hang" where request.httpMethod == "POST" && request.url?.path.hasSuffix("/messages") == true:
            // Stays at "Sending…"; the message never leaves this device.
            try await Task.sleep(for: .seconds(600))
            throw URLError(.timedOut)
        case "slow" where request.url?.path == "/api/uploads":
            try await Task.sleep(for: .seconds(4))
            return try await real.send(request)
        case "refuse" where request.httpMethod == "POST" && request.url?.path.hasSuffix("/messages") == true:
            let body = #"{"error":{"code":"bot_paused","message":"The bot is paused.","hint":"Resume it in its settings, then send the message again."}}"#
            return (Data(body.utf8), HTTPURLResponse(url: request.url!, statusCode: 409, httpVersion: "HTTP/1.1", headerFields: ["Content-Type": "application/json"])!)
        default: return try await real.send(request)
        }
    }
}

/// Files held over the window, without the real pointer.
final class FakeDrag: NSObject, NSDraggingInfo {
    let board: NSPasteboard
    let window: NSWindow
    let point: NSPoint
    init(files: [URL], window: NSWindow, point: NSPoint) {
        board = NSPasteboard(name: NSPasteboard.Name("acorn-shots-drag"))
        board.clearContents()
        let wrote = board.writeObjects(files.map { url in
            let item = NSPasteboardItem()
            item.setString(url.absoluteString, forType: .fileURL)
            return item
        })
        if !wrote { print("NOTE the drag board took nothing") }
        self.window = window
        self.point = point
    }
    var draggingDestinationWindow: NSWindow? { window }
    var draggingSourceOperationMask: NSDragOperation { .copy }
    var draggingLocation: NSPoint { point }
    var draggedImageLocation: NSPoint { point }
    var draggedImage: NSImage? { nil }
    var draggingPasteboard: NSPasteboard { board }
    var draggingSource: Any? { nil }
    var draggingSequenceNumber: Int { 7 }
    func slideDraggedImage(to screenPoint: NSPoint) {}
    var draggingFormation: NSDraggingFormation = .default
    var animatesToDestination = false
    lazy var numberOfValidItemsForDrop = board.pasteboardItems?.count ?? 0
    func enumerateDraggingItems(options enumOpts: NSDraggingItemEnumerationOptions, for view: NSView?, classes: [AnyClass],
                                searchOptions: [NSPasteboard.ReadingOptionKey: Any], using block: (NSDraggingItem, Int, UnsafeMutablePointer<ObjCBool>) -> Void) {
        var stop = ObjCBool(false)
        for (n, item) in (board.readObjects(forClasses: classes, options: searchOptions) ?? []).enumerated() where !stop.boolValue {
            guard let writer = item as? any NSPasteboardWriting else { continue }
            block(NSDraggingItem(pasteboardWriter: writer), n, &stop)
        }
    }
    var springLoadingHighlight: NSSpringLoadingHighlight { .none }
    func resetSpringLoading() {}
}

/// An app that is not active gives taps to nobody (only buttons get them).
/// {"active":true} lets this process believe it is active; it never is.
final class ShotApp: NSApplication {
    nonisolated(unsafe) static var pretends = false
    // Not checked for the main actor: AppKit asks while a click of a command is
    // still under way, and the Swift runtime crashed in that check.
    nonisolated override var isActive: Bool { Self.pretends || super.isActive }
    /// What the system says, for the check at the end.
    var isReallyActive: Bool { super.isActive }
    /// Set when the system really made this process the active one.
    nonisolated(unsafe) static var tookFocus = false
    // Nothing here may come forward: a person works on this Mac.
    override func activate(ignoringOtherApps flag: Bool) { print("NOTE blocked: the app wanted to come forward") }
    override func activate() { print("NOTE blocked: the app wanted to come forward") }
}

/// {"active":true} makes a window behave as the key window for its own views,
/// so taps and keyboard focus work. The system's focus does not change.
final class ShotWindow: NSWindow {
    var active = false
    override var isKeyWindow: Bool { active || super.isKeyWindow }
    override var isMainWindow: Bool { active || super.isMainWindow }
    /// No beep on the user's Mac for a key that nothing takes.
    override func noResponder(for event: Selector) {}
}

@MainActor enum Shots {
    static let net = SwitchTransport()
    static var folder = URL(fileURLWithPath: ".")
    static var dragging: (view: NSView, info: FakeDrag)?

    /// The view a real drag at this point would go to.
    static func dropView(_ p: CGPoint, in w: NSWindow) -> NSView? {
        guard let root = w.contentView else { return nil }
        let loc = NSPoint(x: p.x, y: w.frame.height - p.y)
        var v = root.hitTest(root.superview?.convert(loc, from: nil) ?? loc)
        while let view = v, view.registeredDraggedTypes.isEmpty { v = view.superview }
        if v != nil { return v }
        // SwiftUI takes drops with a view of its own that no click finds:
        // the last one drawn that holds the point.
        var found: NSView?
        func look(_ view: NSView) {
            if !view.registeredDraggedTypes.isEmpty, !view.isHidden, view.bounds.contains(view.convert(loc, from: nil)) { found = view }
            view.subviews.forEach(look)
        }
        look(root.superview ?? root)
        return found
    }

    /// Into the message field only: it reads the clipboard we name. Any other
    /// text field would read the Mac's own clipboard, which is the user's.
    /// (Never `sendAction(to:)`: a view without `paste` throws, and an
    /// exception through a running Swift job breaks the process later on.)
    static func pasteIntoFocus() {
        guard let view = main.firstResponder as? NSTextView, view.accessibilityIdentifier() == "composer.text" else {
            print("NOTE not pasted; the keyboard is in", main.firstResponder.map { "\(Swift.type(of: $0))" } ?? "nothing")
            return
        }
        view.paste(nil)
    }

    static func hold(_ p: CGPoint, files: [String]) {
        let urls = files.map { folder.appendingPathComponent($0) }
        let info = FakeDrag(files: urls, window: main, point: NSPoint(x: p.x, y: main.frame.height - p.y))
        guard let view = dropView(p, in: main) else { print("NOTE nothing takes drops there"); return }
        if let old = dragging, old.view !== view { old.view.draggingExited(old.info) }
        print("drag over", Swift.type(of: view), "operation", view.draggingEntered(info).rawValue, view.draggingUpdated(info).rawValue)
        dragging = (view, info)
        RunLoop.main.run(until: Date(timeIntervalSinceNow: 0.3))
        print("held", view.draggingUpdated(info).rawValue)
    }

    static var main: NSWindow!
    static var settings: NSWindow?
    static var chat: NSWindow?
    static var quick: NSWindow?
    static var notificationAccess = NotificationAccess(previewStatus: .allowed)
    static var app: AppModel!
    static var out = URL(fileURLWithPath: ".")

    /// What speech uses instead of the user's microphone and speakers.
    static var speech: [String: Any] = [
        "inputs": [["id": "in-mac", "name": "MacBook Pro Microphone"], ["id": "in-usb", "name": "Studio USB Microphone"]],
        "outputs": [["id": "out-mac", "name": "MacBook Pro Speakers"], ["id": "out-pods", "name": "AirPods Pro"]],
        "systemInput": "in-mac", "systemOutput": "out-mac", "permission": "granted",
        "words": "Please ask keys to send the report before Friday and book a table for four people. Thank you.", "wordsPerSecond": 6,
    ]
    static let speechFile = FileManager.default.temporaryDirectory.appending(path: "acorn-shots-speech-\(ProcessInfo.processInfo.processIdentifier).json")

    static func writeSpeech() {
        guard let raw = try? JSONSerialization.data(withJSONObject: speech), (try? raw.write(to: speechFile, options: .atomic)) != nil else { fail("no stand-in for the microphone") }
        setenv("ACORN_SPEECH_STANDIN", speechFile.path, 1)
    }

    /// The app lock and the rest around the app, with a folder of its own, no
    /// shared sign-in and nobody to ask for a finger.
    static let finger = FakeAuthenticator(.touchID)

    static func system() -> SystemHub {
        if let hub = app.system { return hub }
        let folder = FileManager.default.temporaryDirectory.appending(path: "acorn-shots-\(ProcessInfo.processInfo.processIdentifier)")
        let hub = SystemHub(space: SharedSpace(root: folder), shared: nil, authenticator: finger)
        hub.start(app: app)
        return hub
    }

    static func fail(_ s: String) -> Never { print("FAIL", s); exit(1) }

    static func makeWindow<V: View>(_ view: V, size: CGSize, toolbar: Bool) -> NSWindow {
        let host = NSHostingController(rootView: view)
        host.sceneBridgingOptions = .all
        let w = ShotWindow(contentRect: NSRect(x: -32000, y: -32000, width: size.width, height: size.height),
                         styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView], backing: .buffered, defer: false)
        w.contentViewController = host
        // Closed and replaced windows (settings tabs) must not be freed by
        // AppKit while Swift still holds them, nor animate on close.
        w.isReleasedWhenClosed = false
        w.animationBehavior = .none
        if toolbar {
            w.toolbar = NSToolbar(identifier: "main")
            w.toolbarStyle = .unified
            w.titleVisibility = .hidden
        }
        w.titlebarAppearsTransparent = toolbar
        w.setContentSize(size)
        w.setFrameOrigin(NSPoint(x: -32000, y: -32000))
        w.orderBack(nil)
        return w
    }

    static func run(_ lines: [String]) async {
        for line in lines where !line.trimmingCharacters(in: .whitespaces).isEmpty && !line.hasPrefix("#") {
            guard let d = line.data(using: .utf8), let cmd = try? JSONSerialization.jsonObject(with: d) as? [String: Any] else { print("skip", line); continue }
            await step(cmd)
        }
    }

    static func textFit(_ label: String) {
        var checked = 0, wrong = 0
        func walk(_ v: NSView) {
            if let t = v as? NSTextView, !t.isEditable, let lm = t.layoutManager, let tc = t.textContainer, t.frame.width > 0, !t.string.isEmpty {
                lm.ensureLayout(for: tc)
                checked += 1
                let need = lm.usedRect(for: tc).height
                if abs(need - t.frame.height) > 8 { wrong += 1; print("  textfit \(label): frame \(t.frame.size) container \(tc.size.width) needs \(need): \(t.string.prefix(40))") }
            }
            v.subviews.forEach(walk)
        }
        if let v = main.contentView { walk(v) }
        print(wrong == 0 ? "PASS" : "FAIL", "textfit \(label): \(checked) texts, \(wrong) wrong")
    }

    /// The window a click or key goes to.
    static func target(_ c: [String: Any]) -> NSWindow {
        window(c["window"] as? String)
    }

    static func step(_ c: [String: Any]) async {
        if let s = c["size"] as? [Double] {
            main.setContentSize(CGSize(width: s[0], height: s[1]))
            main.setFrameOrigin(NSPoint(x: -32000, y: -32000))
        }
        if let s = c["select"] as? String {
            if s.hasPrefix("group:") {
                let name = String(s.dropFirst(6))
                guard let group = app.store?.groups.first(where: { $0.name == name }) else { print("no group", name); return }
                app.selection = .group(group.id)
            } else if s.hasPrefix("bot:") {
                let name = String(s.dropFirst(4))
                guard let bot = app.store?.bots.first(where: { $0.name == name || $0.handle == name }) else { print("no bot", name); return }
                app.selection = .bot(bot.id)
            } else {
                app.selection = ["inbox": .inbox, "routines": .routines, "tasks": .tasks, "files": .files, "pages": .pages, "connections": .connections, "secrets": .secrets, "skills": .skills, "usage": .usage, "meetings": .meetings][s] ?? .inbox
            }
        }
        // {"library": {"pins": ["routines"], "folded": false, "more": true}}: the sidebar's Library (Mac).
        if let l = c["library"] as? [String: Any] {
            var p = app.libraryPrefs
            if let pins = l["pins"] as? [String] { p.pins = Set(LibraryPrefs.all.filter { pins.contains($0.libraryKey) }) }
            if let f = l["folded"] as? Bool { p.folded = f }
            if let m = l["more"] as? Bool { p.showsMore = m }
            app.libraryPrefs = p
        }
        // {"page": "<title>"}: open the page with that title (newest first).
        if c["botSettings"] == nil, let title = c["page"] as? String, let store = app.store {
            await store.refreshPages()
            if let p = store.pages.first(where: { $0.title == title || $0.name == title }) { app.open(page: p.id) } else { print("no page", title) }
        }
        // {"meeting": "<title>", "atMs": 61000}: open a meeting (at that moment).
        if let title = c["meeting"] as? String, let store = app.store {
            await store.meetings.load()
            if let m = store.meetings.meetings.first(where: { $0.title == title }) { app.open(meeting: m.id, atMs: c["atMs"] as? Int) } else { print("no meeting", title, store.meetings.meetings.map(\.title)) }
        }
        // {"record": "start"|"pause"|"resume"|"stop"|"call"|"sheet"}: a recorder that hears nothing.
        if let what = c["record"] as? String {
            let r = app.recordings.recorder as? FakeRecorder ?? { let r = FakeRecorder(); r.runs = true; app.recordings.recorder = r; return r }()
            switch what {
            case "start": _ = await app.recordings.start(.mac, title: "Huddle")
            case "pause": app.recordings.pause()
            case "resume": app.recordings.resume()
            case "stop": app.recordings.stop()
            case "call": r.call = DetectedCall(id: "c1", app: "Slack", appId: "com.tinyspeck.slackmacgap")
            default: break
            }
        }
        // {"glide": 2.5}: scrolls the page with the longest content for that many seconds and prints how long a frame took.
        if let seconds = c["glide"] as? Double, let v = main.contentView {
            func all(_ v: NSView) -> [NSScrollView] { ((v as? NSScrollView).map { [$0] } ?? []) + v.subviews.flatMap(all) }
            if let sv = all(v).filter({ !$0.isHiddenOrHasHiddenAncestor }).max(by: { ($0.documentView?.frame.height ?? 0) < ($1.documentView?.frame.height ?? 0) }) {
                var took: [Double] = []
                let start = CACurrentMediaTime(), from = sv.contentView.bounds.origin.y
                var y = from
                while CACurrentMediaTime() - start < seconds {
                    let t = CACurrentMediaTime()
                    y += 60
                    sv.contentView.scroll(to: NSPoint(x: 0, y: y))
                    sv.reflectScrolledClipView(sv.contentView)
                    main.layoutIfNeeded()
                    main.displayIfNeeded()
                    CATransaction.flush()
                    took.append((CACurrentMediaTime() - t) * 1000)
                    try? await Task.sleep(for: .milliseconds(8))
                }
                took.sort()
                print(String(format: "glide %.0f to %.0f of %.0f pt, %d frames, p50 %.1f ms, p95 %.1f ms, max %.1f ms", from, sv.contentView.bounds.origin.y, sv.documentView?.frame.height ?? 0,
                             took.count, took[took.count / 2], took[took.count * 95 / 100], took.last ?? 0))
            }
        }
        // {"player": "toggle"|"seek"|"state"|"stop", "to": 61}
        if let what = c["player"] as? String { print("player", app.drivePlayer(what, to: c["to"] as? Double ?? 0)) }
        // {"task": "<title>"}: open the newest background task with that title ("" closes it).
        if let title = c["task"] as? String, let store = app.store {
            if title.isEmpty { app.openTask = nil }
            else if let t = store.tasks.first(where: { $0.title == title }) { app.open(task: t) } else { print("no task", title, store.tasks.map(\.title)) }
        }
        if c["undo"] != nil, let u = main.undoManager {
            print("undo", u.canUndo, u.undoActionName)
            if u.canUndo { u.undo() }
        }
        if let on = c["borderless"] as? Bool {
            let size = main.frame.size
            main.toolbar = on ? nil : main.toolbar
            main.styleMask = on ? [.borderless, .resizable] : [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView]
            main.setFrame(NSRect(origin: NSPoint(x: -32000, y: -32000), size: size), display: true)
        }
        if let on = c["active"] as? Bool, let w = main as? ShotWindow {
            w.active = on
            ShotApp.pretends = on
            NotificationCenter.default.post(name: on ? NSWindow.didBecomeKeyNotification : NSWindow.didResignKeyNotification, object: w)
        }
        if c["visible"] != nil, let v = main.contentView {
            func texts(_ v: NSView) -> [NSTextView] { ((v as? NSTextView).map { [$0] } ?? []) + v.subviews.flatMap(texts) }
            let shown = texts(v).filter { !$0.isEditable && !$0.visibleRect.isEmpty }
                .map { (v.convert($0.bounds, from: $0), $0.string.prefix(28).replacingOccurrences(of: "\n", with: " ")) }
                .sorted { v.isFlipped ? $0.0.minY < $1.0.minY : $0.0.maxY > $1.0.maxY }
            print("visible", shown.filter { (v.isFlipped ? $0.0.maxY : v.bounds.height - $0.0.minY) > 60 }.prefix(4).map { "\(Int(v.isFlipped ? $0.0.minY : v.bounds.height - $0.0.maxY)): \($0.1)" })
        }
        if let words = c["at"] as? String, let v = main.contentView {
            func texts(_ v: NSView) -> [NSTextView] { ((v as? NSTextView).map { [$0] } ?? []) + v.subviews.flatMap(texts) }
            var spot: CGPoint?
            for t in texts(v) where !t.isEditable && !t.visibleRect.isEmpty {
                let r = (t.string as NSString).range(of: words)
                guard r.location != NSNotFound, let m = t.layoutManager, let box = t.textContainer else { continue }
                let b = m.boundingRect(forGlyphRange: m.glyphRange(forCharacterRange: r, actualCharacterRange: nil), in: box).offsetBy(dx: t.textContainerOrigin.x, dy: t.textContainerOrigin.y)
                let w = t.convert(CGPoint(x: b.midX, y: b.midY), to: nil)
                spot = CGPoint(x: w.x + (c["dx"] as? Double ?? 0), y: main.frame.height - w.y + (c["dy"] as? Double ?? 0))
            }
            if let spot {
                print("at", words, Int(spot.x), Int(spot.y))
                if c["do"] as? String == "hover" { hover(spot, in: main) } else { await click(spot, in: main) }
            } else { print("NOTE not on screen:", words) }
        }
        if let on = c["front"] as? Bool { AppPresence.shared.force(on) }
        if let by = c["scrollBy"] as? Double, let v = main.contentView {
            func scrolls(_ v: NSView) -> [NSScrollView] { ((v as? NSScrollView).map { [$0] } ?? []) + v.subviews.flatMap(scrolls) }
            // The thread: the largest view that scrolls.
            if let s = scrolls(v).filter({ ($0.documentView?.frame.height ?? 0) > $0.frame.height }).max(by: { $0.frame.width * $0.frame.height < $1.frame.width * $1.frame.height }) {
                print("scrollBy \(by): \(Int(s.contentView.bounds.origin.y)) of \(Int(s.documentView?.frame.height ?? 0))")
                // Wheel events given to the view itself: the pointer has no part in it.
                var rest = by
                while abs(rest) >= 1 {
                    let part = max(-60, min(60, rest))
                    rest -= part
                    if let e = CGEvent(scrollWheelEvent2Source: nil, units: .pixel, wheelCount: 1, wheel1: Int32(-part), wheel2: 0, wheel3: 0), let event = NSEvent(cgEvent: e) {
                        s.scrollWheel(with: event)
                    }
                    try? await Task.sleep(for: .milliseconds(12))
                }
                print("scrolled to \(Int(s.contentView.bounds.origin.y))")
            }
        }
        if let wanted = c["readable"] as? [String] {
            let (all, bars) = Reader.words(AXUIElementCreateApplication(getpid()))
            for w in wanted { print("readable", w, all.contains { $0.contains(w) } ? "YES" : "no") }
            print("readable in all: \(all.count) texts; bars:", bars)
        }
        if let l = c["lock"] as? String {
            let hub = system()
            finger.result = .passed
            switch l {
            case "off": try? await hub.lock.setOn(false)
            case "open": await hub.lock.unlock()
            default:
                try? await hub.lock.setOn(true)
                if l == "locked" {
                    finger.result = .cancelled
                    hub.lock.lockNow()
                }
            }
        }
        if let text = c["share"] as? String, let store = app.store, var g = store.glance.chats.first(where: { $0.name == c["to"] as? String }) {
            // Shared items of known bots wait in their chat, the others in the inbox.
            if c["gone"] as? Bool == true { g.id = "gone" }
            let hub = system()
            if let stage = try? hub.outbox.stage() {
                try? hub.outbox.save(ShareItem(id: stage.id, accountId: store.account.id, chat: g, text: text, files: []), from: stage)
                hub.refreshWaiting()
            }
        }
        if let b = c["inspector"] as? Bool { app.showsInspector = b }
        if let b = c["palette"] as? Bool { app.showsCommandPalette = b }
        if let a = c["action"] as? String {
            if let action = AppAction(rawValue: a) { _ = app.perform(action) } else { print("no action", a) }
        }
        if let q = c["jump"] as? String, let store = app.store {
            var botId: String?
            var groupId: String?
            if case .bot(let id) = app.selection { botId = id }
            if case .group(let id) = app.selection { groupId = id }
            if let page = try? await store.api.search(q, botId: botId, groupId: groupId, limit: 1, newest: true), let hit = page.hits.first {
                app.open(hit: hit, query: q)
            } else { print("no hit", q) }
        }
        if let name = c["botSettings"] as? String {
            if name.isEmpty { app.botSettings = nil }
            else if let bot = app.store?.bots.first(where: { $0.name == name || $0.handle == name }) { app.botSettings = .init(botId: bot.id, section: (c["page"] as? String).flatMap(BotSettingsSection.init) ?? .profile) }
            else { print("no bot", name) }
        }
        if let b = c["newBot"] as? Bool { app.showsNewBot = b }
        if let b = c["newGroup"] as? Bool { app.showsNewGroup = b }
        if let name = c["editGroup"] as? String {
            if name.isEmpty { app.editGroup = nil }
            else if let g = app.store?.groups.first(where: { $0.name == name }) { app.editGroup = .init(groupId: g.id) }
            else { print("no group", name) }
        }
        if let name = c["chat"] as? String, let store = app.store {
            guard let chat = store.chats.first(where: { $0.name == name }) else { print("no chat", name); return }
            switch c["do"] as? String {
            case "pin": app.setPinned(chat.id, true)
            case "unpin": app.setPinned(chat.id, false)
            case "up": app.movePin(chat.id, by: -1)
            case "down": app.movePin(chat.id, by: 1)
            case "mute": app.setMuted(chat.id, true)
            case "unmute": app.setMuted(chat.id, false)
            case "hide": app.setHidden(chat.id, true)
            case "show": app.setHidden(chat.id, false)
            case "unread": app.markUnread(chat)
            case "read": app.markRead(chat)
            case "snooze": app.snooze(.chat(chat.id), until: Date().addingTimeInterval((c["minutes"] as? Double ?? 60) * 60))
            case "wake": app.snooze(.chat(chat.id), until: nil)
            case "rename": app.renamingChat = chat.id
            case "window": app.openChatWindow?(chat.id)
            case "snoozeSheet": app.snoozing = .chat(chat.id)
            case "duplicateSheet": app.duplicatingBot = BotRef(id: chat.id)
            case "newSection": app.namingSection = .new(chatId: chat.id)
            case "delete":
                switch chat {
                case .bot(let b): app.requestDelete(.bot(b))
                case .group(let g): app.requestDelete(.group(g))
                }
            default: print("no such change", c)
            }
        }
        if let name = c["section"] as? String, let store = app.store {
            let ids = (c["bots"] as? [String] ?? []).compactMap { n in store.chats.first { $0.name == n }?.id }
            do { try await store.addSection(name: name, chatIds: ids) } catch { print("section", error) }
        }
        if let name = c["fold"] as? String, let store = app.store, let s = store.chatList.sections.first(where: { $0.name == name }) {
            do { try await store.updateSection(s.id, folded: !s.folded) } catch { print("fold", error) }
        }
        for key in ["openNote", "deleteNote", "snoozeNote", "unreadNote"] {
            guard let title = c[key] as? String, let store = app.store else { continue }
            guard let note = store.notifications.first(where: { $0.title == title }) else { print("no note", title); continue }
            switch key {
            case "openNote": app.open(note: note)
            case "deleteNote": app.requestDelete(.notes([note]))
            case "snoozeNote": app.snooze(.notes([note.id]), until: Date().addingTimeInterval(3600))
            default: do { try await store.markNotificationsUnread([note.id]) } catch { print("unread", error) }
            }
        }
        // {"remove":"routine","title":"Morning"}: delete it as its row does.
        if let kind = c["remove"] as? String, let store = app.store {
            let title = c["title"] as? String ?? ""
            do {
                switch kind {
                case "routine": for r in store.routines where r.name == title { try await app.delete(.routine(r)) }
                case "secret": for x in try await store.api.secrets() where x.name == title { try await app.delete(.secret(x)) }
                case "rule": for r in try await store.api.approvalRules() where r.description == title { try await app.delete(.rule(r)) }
                default:
                    for b in store.bots { for m in try await store.api.memories(bot: b.id) where m.content == title { try await app.delete(.memory(m)) } }
                }
            } catch { print("remove", error) }
        }
        if c["closeSheets"] != nil { (app.snoozing, app.duplicatingBot, app.namingSection, app.confirmingDelete, app.renamingChat) = (nil, nil, nil, nil, nil); app.meetingSheet = nil }
        if c["undo"] != nil { app.runUndo() }
        if let b = c["holdCommand"] as? Bool { MacShortcuts.flagsChanged(b ? .command : [], app: app) }
        if let k = c["shortcut"] as? String {
            let w = (c["window"] as? String) == "chat" ? chat ?? main! : main!
            print("shortcut", k, press(k, mods: c["mods"] as? [String] ?? [], in: w) ? "handled" : "not handled")
        }
        if c["list"] != nil {
            for part in app.chatLayout.parts {
                print("list [\(part.title)\(part.folded ? ", folded" : "")]", part.entries.map { "\($0.name)\($0.unreadCount > 0 ? " (\($0.unreadCount))" : "")" }.joined(separator: ", "))
            }
            print("list inbox=\(app.store?.inboxCount ?? -1) undo=\(app.undo?.text ?? "-") notice=\(app.notice?.text ?? "-") error=\(app.store?.lastError?.message ?? "-")")
        }
        if let name = c["routine"] as? String {
            if name.isEmpty { app.routineSheet = nil }
            else if let r = app.store?.routines.first(where: { $0.name == name }) { app.routineSheet = (c["edit"] as? Bool) == true ? .edit(r.id) : .detail(r.id) }
            else if name == "new", let bot = app.selectedBot ?? app.store?.bots.first { app.routineSheet = .new(botId: bot.id) }
            else { print("no routine", name) }
        }
        if let b = c["shortcuts"] as? Bool { app.showsShortcuts = b }
        if let t = c["theme"] as? String { UserDefaults.standard.set(t, forKey: AcornTheme.key) }
        if let on = c["contrast"] as? Bool {
            AcornContrast.forced = on ? true : nil
            // Colours are asked for again only when something is built again.
            let theme = UserDefaults.standard.string(forKey: AcornTheme.key) ?? "acorn"
            UserDefaults.standard.set(theme == "quiet" ? "acorn" : "quiet", forKey: AcornTheme.key)
            try? await Task.sleep(for: .milliseconds(200))
            UserDefaults.standard.set(theme, forKey: AcornTheme.key)
        }
        if c["looks"] != nil { print("looks app", NSApp.effectiveAppearance.name.rawValue, "window", main.appearance?.name.rawValue ?? "-", main.effectiveAppearance.name.rawValue, "popover", main.childWindows?.last?.effectiveAppearance.name.rawValue ?? "-") }
        if let s = c["scheme"] as? String { UserDefaults.standard.set(s, forKey: "appearance") }
        if let d = c["default"] as? [String] , d.count == 2 {
            if d[1].isEmpty { UserDefaults.standard.removeObject(forKey: d[0]) } else { UserDefaults.standard.set(d[1], forKey: d[0]) }
        }
        if let n = c["switch"] as? String { UserDefaults.standard.set(c["on"] as? Bool ?? true, forKey: n) }
        if let t = c["text"] as? String {
            // Delete what is there (up to 80 characters), then type the new text in.
            for _ in 0..<80 { key("delete", in: main) }
            app.composerTypeAhead = t
            app.composerFocusToken += 1
        }
        if let k = c["key"] as? String {
            var mods: NSEvent.ModifierFlags = []
            for m in (c["mods"] as? [String]) ?? [] {
                switch m {
                case "shift": mods.insert(.shift)
                case "option": mods.insert(.option)
                case "command": mods.insert(.command)
                case "control": mods.insert(.control)
                default: break
                }
            }
            key(k, in: target(c), modifiers: mods)
        }
        if let t = c["keys"] as? String {
            // Typed key by key into the first responder, as a person types.
            for ch in t { key(ch == "\n" ? "return" : String(ch), in: target(c)) }
        }
        if let t = c["type"] as? String {
            app.composerTypeAhead = t
            app.composerFocusToken += 1
        }
        if let p = c["click"] as? [Double] { await click(CGPoint(x: p[0], y: p[1]), in: target(c), count: c["count"] as? Int ?? 1) }
        if let name = c["frames"] as? String { await frames(name, count: c["count"] as? Int ?? 30, every: c["every"] as? Int ?? 12, in: main) }
        if let y = c["scroll"] as? Double { scroll(to: y, in: window(c["window"] as? String), every: c["every"] as? Bool ?? false) }
        if let p = c["hover"] as? [Double] { hover(CGPoint(x: p[0], y: p[1]), in: main) }
        if let p = c["drag"] as? [Double], p.count == 4 { drag(CGPoint(x: p[0], y: p[1]), CGPoint(x: p[2], y: p[3]), in: target(c)) }
        if let m = c["net"] as? String {
            net.mode = m
            if m == "up" { app.store?.outbox.wake() }
        }
        if let t = c["quote"] as? String, case .bot(let id)? = app.selection, let store = app.store, let bot = store.bot(id),
           let item = store.thread(for: bot).items.last(where: { $0.kind == .assistantMessage && ($0.text ?? "").contains(t) }) {
            app.quote(MessageQuote(ReplyRef(item: item, quote: t)), in: id)
        }
        if let f = c["quoteLines"] as? [Int], f.count == 2, case .bot(let id)? = app.selection, let store = app.store,
           let data = try? await store.api.fileContent(root: .shared, path: "/plan.txt"), let lines = TextFiles.lines(data) {
            app.quote(MessageQuote(file: QuotedFile(root: FileRoot.shared.queryValue, path: "/plan.txt", fromLine: f[0], toLine: f[1]),
                                   text: LineSelection(f[0]...f[1]).text(in: lines)), in: id)
        }
        if let t = c["paste"] as? String {
            let board = ComposerPasteboard.current
            board.clearContents()
            board.setString(String(repeating: t, count: Int((c["times"] as? Double) ?? 1)), forType: .string)
            pasteIntoFocus()
        }
        if let f = c["pasteFile"] as? String {
            let board = ComposerPasteboard.current
            board.clearContents()
            board.setString(folder.appendingPathComponent(f).absoluteString, forType: .fileURL)
            pasteIntoFocus()
        }
        if let p = c["dragOver"] as? [Double] { hold(CGPoint(x: p[0], y: p[1]), files: c["files"] as? [String] ?? []) }
        if let p = c["drop"] as? [Double] {
            hold(CGPoint(x: p[0], y: p[1]), files: c["files"] as? [String] ?? [])
            if let d = dragging { print("dropped", d.view.prepareForDragOperation(d.info), d.view.performDragOperation(d.info)); d.view.concludeDragOperation(d.info) }
            dragging = nil
        }
        if c["dragOut"] != nil { dragging.map { $0.view.draggingExited($0.info) }; dragging = nil }
        if let b = c["screenAccess"] as? Bool { ScreenGrab.previewAllowed = b }
        if c["unsent"] != nil, let store = app.store {
            print("unsent", store.outbox.messages.map { "\($0.send.stage.rawValue): \($0.draft.summary)" })
        }
        if let s = c["speech"] as? [String: Any] {
            for (k, v) in s { speech[k] = v is NSNull ? nil : v }
            writeSpeech()
        }
        for (k, v) in c["defaults"] as? [String: Any] ?? [:] { UserDefaults.standard.set(v is NSNull ? nil : v, forKey: k) }
        if c["menus"] != nil {
            func walk(_ v: NSView) {
                if let p = v as? NSPopUpButton { print("menu", p.frame.size, p.itemTitles, "shows", p.titleOfSelectedItem ?? "nothing") }
                v.subviews.forEach(walk)
            }
            if let v = window(c["window"] as? String).contentView { walk(v) }
        }
        if let s = c["notificationAccess"] as? String {
            notificationAccess = NotificationAccess(previewStatus: s == "denied" ? .denied : s == "notAsked" ? .notAsked : .allowed)
        }
        if let s = c["settings"] as? String {
            UserDefaults.standard.set(s, forKey: "settings.section")
            settings?.close()
            let view = MacSettingsView(initial: SettingsSection(rawValue: s) ?? .server).environment(app).environment(notificationAccess)
            settings = makeWindow(view, size: CGSize(width: 940, height: c["height"] as? Double ?? 600), toolbar: false)
        }
        if let q = c["setting"] as? String {
            app.openSettingsWindow = {
                settings?.close()
                settings = makeWindow(MacSettingsView().environment(app).environment(notificationAccess), size: CGSize(width: 940, height: 600), toolbar: false)
            }
            if !app.openSetting(matching: q) { print("no setting", q) }
        }
        if let t = c["quick"] as? String, let store = app.store {
            let bot = (c["bot"] as? String).flatMap { n in store.bots.first { $0.name == n }?.id }
            QuickMessageCenter.shared.fill(t, bot: bot, send: c["send"] as? Bool == true ? store : nil)
            if quick == nil { quick = makeWindow(QuickMessageCenter.shared.content(app), size: CGSize(width: 680, height: 620), toolbar: false) }
        }
        if let a = c["apple"] as? [String: [String]] {
            func kinds(_ k: String) -> [AppleKind] { (a[k] ?? []).compactMap(AppleKind.init(rawValue:)) }
            let permissions = FakePermissions([:])
            for k in kinds("on") { permissions.states[k] = .granted }
            for k in kinds("denied") { permissions.answers[k] = .denied }
            for k in kinds("noSend") { permissions.send[k] = .denied }
            let world = DemoWorld(folder: FileManager.default.temporaryDirectory.appending(path: "acorn-shots-apple"))
            let host = AppleDataController(kinds: AppleKind.onMac, sources: world.sources(phone: false), permissions: permissions, defaults: UserDefaults(suiteName: "acorn-shots-\(UUID())")!)
            for k in kinds("on") + kinds("denied") { _ = await host.turnOn(k) }
            app.appleData = host
        }
        if c["selection"] != nil { print("selection", String(describing: app.selection)) }
        if c["dump"] as? Bool == true, let store = app.store {
            print("dump connections=\(store.connections.count) skills=\(store.skills.count) routines=\(store.routines.count) commands=\(store.agentCommands.mapValues(\.count)) error=\(store.lastError?.message ?? "-")")
        }
        // {"textfit": "<label>"}: message texts whose row is not as high as their text.
        if let label = c["textfit"] as? String { textFit(label) }
        if let ms = c["wait"] as? Double { try? await Task.sleep(for: .milliseconds(Int(ms))) }
        if let name = c["shot"] as? String {
            try? await Task.sleep(for: .milliseconds(400))
            let which = c["window"] as? String, w = window(which)
            if which == "sheet" && main.attachedSheet == nil { print("NOTE no sheet attached") }
            if which == "settingsSheet" && settings?.attachedSheet == nil { print("NOTE no sheet on the settings window") }
            shot(w, to: out.appendingPathComponent(name + ".png"))
        }
    }

    /// A key press through the app's own handler, as the key monitor calls it.
    static func press(_ name: String, mods: [String], in w: NSWindow) -> Bool {
        let table: [String: (String, UInt16)] = ["left": ("\u{F702}", 123), "right": ("\u{F703}", 124), "up": ("\u{F700}", 126), "down": ("\u{F701}", 125)]
        let (chars, code) = table[name] ?? (name, 0)
        var flags: NSEvent.ModifierFlags = []
        if mods.contains("command") { flags.insert(.command) }
        if mods.contains("shift") { flags.insert(.shift) }
        if mods.contains("option") { flags.insert(.option) }
        if mods.contains("control") { flags.insert(.control) }
        guard let e = NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: flags, timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: w.windowNumber,
                                       context: nil, characters: chars, charactersIgnoringModifiers: chars, isARepeat: false, keyCode: code) else { return false }
        return MacShortcuts.handle(e, app: app, in: w)
    }

    /// The sheet in front: a sheet can have its own.
    static var topSheet: NSWindow {
        var w: NSWindow = main
        while let next = w.attachedSheet { w = next }
        return w
    }

    /// Scrolls the longest page of the window to `y` points from the top.
    static func scroll(to y: Double, in w: NSWindow, every: Bool = false) {
        var found: [NSScrollView] = []
        func walk(_ v: NSView) {
            if let s = v as? NSScrollView, s.frame.width > 300 { found.append(s) }
            v.subviews.forEach(walk)
        }
        if let v = w.contentView { walk(v) }
        guard let longest = found.max(by: { ($0.documentView?.frame.height ?? 0) < ($1.documentView?.frame.height ?? 0) }) else { print("nothing to scroll"); return }
        for s in every ? found : [longest] {
            guard let doc = s.documentView else { continue }
            let most = max(0, doc.frame.height - s.contentView.bounds.height)
            let top = min(y, most)
            s.contentView.scroll(to: NSPoint(x: 0, y: doc.isFlipped ? top : most - top))
            s.reflectScrolledClipView(s.contentView)
        }
    }

    /// A key press to the window only (never a global event).
    static func key(_ name: String, in w: NSWindow, modifiers: NSEvent.ModifierFlags = []) {
        let table: [String: (String, UInt16)] = [
            "up": ("\u{F700}", 126), "down": ("\u{F701}", 125), "left": ("\u{F702}", 123), "right": ("\u{F703}", 124),
            "pageUp": ("\u{F72C}", 116), "pageDown": ("\u{F72D}", 121), "home": ("\u{F729}", 115), "end": ("\u{F72B}", 119),
            "return": ("\r", 36), "tab": ("\t", 48), "escape": ("\u{1B}", 53), "delete": ("\u{7F}", 51), "space": (" ", 49),
        ]
        let (chars, code) = table[name] ?? (name, 0)
        // ⌘ keys go the way AppKit sends them: the app's own key monitor sees
        // them first, then the key equivalents.
        if w === main, w.attachedSheet == nil, let e = NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: modifiers,
                timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: w.windowNumber, context: nil, characters: chars,
                charactersIgnoringModifiers: chars, isARepeat: false, keyCode: code), MacShortcuts.handle(e, app: app, in: w) {
            return
        }
        if modifiers.contains(.command), let e = NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: modifiers,
                timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: w.windowNumber, context: nil, characters: chars,
                charactersIgnoringModifiers: chars, isARepeat: false, keyCode: code), w.performKeyEquivalent(with: e) {
            return
        }
        for type in [NSEvent.EventType.keyDown, .keyUp] {
            if let e = NSEvent.keyEvent(with: type, location: .zero, modifierFlags: modifiers, timestamp: ProcessInfo.processInfo.systemUptime,
                                        windowNumber: w.windowNumber, context: nil, characters: chars, charactersIgnoringModifiers: chars,
                                        isARepeat: false, keyCode: code) {
                w.sendEvent(e)
            }
        }
    }

    static func window(_ name: String?) -> NSWindow {
        switch name {
        case "settings": settings ?? main
        case "quick": quick ?? main
        case "chat": chat ?? main
        case "chatSheet": chat?.attachedSheet ?? chat ?? main
        case "sheet": topSheet
        case "settingsSheet": settings?.attachedSheet ?? settings ?? main
        case "popover": main.childWindows?.last ?? NSApp.windows.last { $0.isVisible && String(describing: Swift.type(of: $0)).contains("Popover") } ?? main
        default: main
        }
    }

    static func click(_ p: CGPoint, in w: NSWindow, count: Int = 1) async {
        let loc = NSPoint(x: p.x, y: w.frame.height - p.y)
        // A window that is not active does not give the keyboard to a text field that is clicked.
        if let root = w.contentView?.superview, let field = root.hitTest(root.convert(loc, from: nil)) as? NSTextView, field.isEditable {
            w.makeFirstResponder(field)
        }
        for n in 1...max(1, count) {
            func event(_ type: NSEvent.EventType) -> NSEvent? {
                NSEvent.mouseEvent(with: type, location: loc, modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
                                   windowNumber: w.windowNumber, context: nil, eventNumber: 0, clickCount: n, pressure: type == .leftMouseDown ? 1 : 0)
            }
            guard let down = event(.leftMouseDown), let up = event(.leftMouseUp) else { return }
            // A switch waits for the release in the queue before the press returns.
            NSApp.postEvent(up, atStart: false)
            w.sendEvent(down)
            if let e = NSApp.nextEvent(matching: .leftMouseUp, until: .now, inMode: .default, dequeue: true) { w.sendEvent(e) }
            try? await Task.sleep(for: .milliseconds(30))
        }
    }

    private static func mouse(_ type: NSEvent.EventType, _ p: CGPoint, in w: NSWindow) -> NSEvent? {
        NSEvent.mouseEvent(with: type, location: NSPoint(x: p.x, y: w.frame.height - p.y), modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
                           windowNumber: w.windowNumber, context: nil, eventNumber: 0, clickCount: 1, pressure: type == .leftMouseUp ? 0 : 1)
    }

    /// Tells the hosting view that the pointer moved. Tracking areas follow
    /// the real pointer only, so the event goes to the view directly.
    static func hover(_ p: CGPoint, in w: NSWindow) {
        guard let e = mouse(.mouseMoved, p, in: w), let root = w.contentView else { return }
        func tell(_ v: NSView) {
            for area in v.trackingAreas {
                let inside = (area.options.contains(.inVisibleRect) ? v.visibleRect : area.rect).contains(v.convert(e.locationInWindow, from: nil))
                guard let owner = area.owner as? NSResponder else { continue }
                let key = ObjectIdentifier(area)
                if inside {
                    if entered.insert(key).inserted, let enter = crossing(.mouseEntered, e, area) { owner.mouseEntered(with: enter) }
                    if area.options.contains(.mouseMoved) { owner.mouseMoved(with: e) }
                } else if entered.remove(key) != nil, let exit = crossing(.mouseExited, e, area) { owner.mouseExited(with: exit) }
            }
            v.subviews.forEach(tell)
        }
        tell(root)
    }

    private static var entered: Set<ObjectIdentifier> = []

    private static func crossing(_ type: NSEvent.EventType, _ e: NSEvent, _ area: NSTrackingArea) -> NSEvent? {
        NSEvent.enterExitEvent(with: type, location: e.locationInWindow, modifierFlags: [], timestamp: e.timestamp, windowNumber: e.windowNumber, context: nil,
                               eventNumber: 0, trackingNumber: unsafeBitCast(area, to: Int.self), userData: nil)
    }

    /// The text view tracks the mouse in its own loop: the moves and the
    /// release wait in the queue when the press arrives.
    static func drag(_ a: CGPoint, _ b: CGPoint, in w: NSWindow) {
        guard let down = mouse(.leftMouseDown, a, in: w), let up = mouse(.leftMouseUp, b, in: w) else { return }
        for i in 1...6 {
            let t = Double(i) / 6
            if let m = mouse(.leftMouseDragged, CGPoint(x: a.x + (b.x - a.x) * t, y: a.y + (b.y - a.y) * t), in: w) { NSApp.postEvent(m, atStart: false) }
        }
        NSApp.postEvent(up, atStart: false)
        // To the view directly: a window that is not key drops the first press.
        guard let root = w.contentView, let view = root.hitTest(root.superview?.convert(down.locationInWindow, from: nil) ?? down.locationInWindow) else { return }
        print("drag in", Swift.type(of: view))
        w.makeFirstResponder(view)
        view.mouseDown(with: down)
    }

    private typealias CaptureFn = @convention(c) (CGRect, UInt32, UInt32, UInt32) -> Unmanaged<CGImage>?

    /// {"frames":"fold","count":30,"every":12}: pictures of the main window every few
    /// milliseconds, kept in memory and written afterwards (a PNG takes ~400 ms),
    /// for checking an animation frame by frame: outdir/fold-00.png …
    static func frames(_ name: String, count: Int, every ms: Int, in w: NSWindow) async {
        var images: [CGImage] = []
        let start = Date()
        for _ in 0..<count {
            if let image = capture(w) { images.append(image) }
            try? await Task.sleep(for: .milliseconds(ms))
        }
        let elapsed = Int(Date().timeIntervalSince(start) * 1000)
        for (i, image) in images.enumerated() {
            let url = out.appendingPathComponent(String(format: "%@-%02d.png", name, i))
            try? NSBitmapImageRep(cgImage: image).representation(using: .png, properties: [:])?.write(to: url)
        }
        print("frames", name, images.count, "in", elapsed, "ms")
    }

    static func capture(_ w: NSWindow) -> CGImage? {
        guard let sym = dlsym(UnsafeMutableRawPointer(bitPattern: -2), "CGWindowListCreateImage") else { return nil }
        return unsafeBitCast(sym, to: CaptureFn.self)(.null, 8, UInt32(w.windowNumber), 1 | 8)?.takeRetainedValue()
    }

    static func isBlack(_ image: CGImage) -> Bool {
        var pixels = [UInt8](repeating: 0, count: 32 * 32 * 4)
        guard let c = CGContext(data: &pixels, width: 32, height: 32, bitsPerComponent: 8, bytesPerRow: 128, space: CGColorSpaceCreateDeviceRGB(),
                                bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue) else { return false }
        c.draw(image, in: CGRect(x: 0, y: 0, width: 32, height: 32))
        return !pixels.enumerated().contains { $0.offset % 4 != 3 && $0.element > 2 }
    }

    static func shot(_ w: NSWindow, to url: URL) {
        var image: CGImage?
        var how = "window server"
        if let sym = dlsym(UnsafeMutableRawPointer(bitPattern: -2), "CGWindowListCreateImage") {
            let fn = unsafeBitCast(sym, to: CaptureFn.self)
            // CGRectNull + including window + bounds ignore framing, best resolution.
            image = fn(.null, 8, UInt32(w.windowNumber), 1 | 8)?.takeRetainedValue()
        }
        // While the Mac is locked the window server draws no windows (all white or black).
        let locked = NSWorkspace.shared.frontmostApplication?.bundleIdentifier == "com.apple.loginwindow"
        if image == nil || image!.width < 4 || locked || isBlack(image!) {
            how = "view cache"
            guard let view = w.contentView?.superview ?? w.contentView, let rep = view.bitmapImageRepForCachingDisplay(in: view.bounds) else { print("FAIL capture", url.lastPathComponent); return }
            view.cacheDisplay(in: view.bounds, to: rep)
            image = rep.cgImage
        }
        guard let image, let data = NSBitmapImageRep(cgImage: image).representation(using: .png, properties: [:]) else { print("FAIL encode"); return }
        try? data.write(to: url)
        print("shot", url.lastPathComponent, image.width, "x", image.height, "via", how)
    }
}

setvbuf(stdout, nil, _IOLBF, 0)
let nsapp = ShotApp.shared as! ShotApp
// The system may pick this process when the user's front app goes away. Then
// the focus goes straight back to the app the user was in.
nonisolated(unsafe) var lastFront = NSWorkspace.shared.frontmostApplication
NSWorkspace.shared.notificationCenter.addObserver(forName: NSWorkspace.didActivateApplicationNotification, object: nil, queue: .main) { n in
    guard let a = n.userInfo?[NSWorkspace.applicationUserInfoKey] as? NSRunningApplication, a.processIdentifier != getpid() else { return }
    lastFront = a
}
NotificationCenter.default.addObserver(forName: NSApplication.didBecomeActiveNotification, object: nil, queue: .main) { _ in
    ShotApp.tookFocus = true
    let back = lastFront.flatMap { $0.isTerminated ? nil : $0 }
    print("NOTE this process became active; focus goes back to", back?.localizedName ?? "the system")
    MainActor.assumeIsolated {
        if back?.activate() != true { NSApplication.shared.deactivate() }
    }
}
nsapp.setActivationPolicy(.accessory)
let args = CommandLine.arguments
guard args.count >= 3 else { print("usage: MacShots script.jsonl outdir"); exit(2) }
let env = ProcessInfo.processInfo.environment
guard let url = env["ACORN_URL"].flatMap(URL.init(string:)), let token = env["ACORN_TOKEN"] else { print("set ACORN_URL and ACORN_TOKEN"); exit(2) }
// Before anything can ask for a microphone or a speaker.
MainActor.assumeIsolated { Shots.writeSpeech() }
let script = (try? String(contentsOfFile: args[1], encoding: .utf8)) ?? ""
Task { @MainActor in
    Shots.out = URL(fileURLWithPath: args[2])
    try? FileManager.default.createDirectory(at: Shots.out, withIntermediateDirectories: true)
    let front = NSWorkspace.shared.frontmostApplication?.localizedName ?? "?"
    let pointer = NSEvent.mouseLocation
    Shots.folder = URL(fileURLWithPath: args[1]).deletingLastPathComponent()
    ComposerPasteboard.current = NSPasteboard(name: NSPasteboard.Name("acorn-shots"))
    let store = AcornStore(account: ServerAccount(serverURL: url, token: token, deviceId: "ui-check", serverName: "live"), transport: Shots.net)
    // Unsent messages stay between two runs, as they do in the app.
    if let kept = env["ACORN_UNSENT"], !kept.isEmpty { store.outboxDirectory = URL(fileURLWithPath: kept).appendingPathComponent("Outbox") }
    let app = AppModel(store: store)
    QuickMessageCenter.isAllowed = false
    Shots.app = app
    // There are no window scenes here: a chat's own window is made by hand.
    app.openChatWindow = { id in
        Shots.chat?.close()
        Shots.chat = Shots.makeWindow(ChatWindowContent(chatId: id).environment(app).frame(minWidth: 480, minHeight: 400), size: CGSize(width: 720, height: 760), toolbar: false)
        Shots.chat?.titlebarAppearsTransparent = true
        Shots.chat?.titleVisibility = .hidden
        Shots.chat?.identifier = .init("chat")
    }
    app.showMainWindow = { print("main window comes forward") }
    // This process is never the front app; what it shows counts as seen all the same.
    AppPresence.shared.force(true)
    FilePreviewPanel.instead = { print("preview", $0.lastPathComponent, (try? String(contentsOf: $0, encoding: .utf8))?.prefix(40) ?? "-") }
    store.start()
    await store.refreshAll()
    // ACORN_FLAT=1: without the system's sidebar and toolbar, which a locked
    // screen leaves black.
    let flat = env["ACORN_FLAT"] == "1"
    let root = AcornRootView().environment(app).acornFlatChrome(flat).frame(minWidth: 640, minHeight: 480)
    Shots.main = Shots.makeWindow(root, size: CGSize(width: 1240, height: 820), toolbar: !flat)
    Shots.main.identifier = .init("main")
    try? await Task.sleep(for: .seconds(1.5))
    await Shots.run(script.components(separatedBy: "\n"))
    try? FileManager.default.removeItem(at: Shots.speechFile)
    print(NSEvent.mouseLocation == pointer ? "PASS pointer untouched" : "NOTE pointer moved (the user is using the Mac; we sent no pointer input)")
    print((NSWorkspace.shared.frontmostApplication?.localizedName ?? "?") == front && !nsapp.isReallyActive && !ShotApp.tookFocus ? "PASS front app stayed \(front)"
        : nsapp.isReallyActive || ShotApp.tookFocus ? "FAIL this process took the focus" : "NOTE the user went to another app; we never were active")
    exit(0)
}
nsapp.run()
