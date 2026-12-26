// Real-run check of background mode (docs/DECISIONS.md D29) that never disturbs the user:
// a window of this process sits far off screen, the process never activates, and
// every action goes through ComputerExecutor exactly as bot requests do.
// Run: swift run ComputerSelfTest   (exit code 0 = all checks passed)
import AppKit
import AcornComputer

final class Target: NSObject {
    var presses = 0, returns = 0, menus = 0
    @objc func press() { presses += 1 }
    @objc func entered() { returns += 1 }
}

/// Counts its context menu and shows none.
final class MenuButton: NSButton {
    override func accessibilityPerformShowMenu() -> Bool { (target as? Target)?.menus += 1; return true }
}

@MainActor enum Checks {
    static var failures = 0
}
@MainActor func check(_ ok: Bool, _ what: String) {
    print(ok ? "PASS" : "FAIL", what)
    if !ok { Checks.failures += 1 }
}

let app = NSApplication.shared
app.setActivationPolicy(.prohibited)
let target = Target()
let window = NSWindow(contentRect: NSRect(x: -30000, y: -30000, width: 360, height: 160), styleMask: [.titled], backing: .buffered, defer: false)
window.title = "Acorn Background Test"
let save = MenuButton(title: "Save Draft", target: target, action: #selector(Target.press))
save.frame = NSRect(x: 20, y: 20, width: 120, height: 30)
save.setAccessibilityIdentifier("save-button")
let field = NSTextField(frame: NSRect(x: 160, y: 22, width: 170, height: 24))
field.placeholderString = "Subject"
field.target = target
field.action = #selector(Target.entered)
(field.cell as? NSTextFieldCell)?.sendsActionOnEndEditing = false
let box = NSButton(checkboxWithTitle: "Remember me", target: nil, action: nil)
box.frame = NSRect(x: 20, y: 80, width: 200, height: 24)
let send = NSButton(title: "Send", target: target, action: #selector(Target.press))
send.frame = NSRect(x: 240, y: 80, width: 90, height: 30)
send.isEnabled = false
for v in [save, field, box, send] { window.contentView!.addSubview(v) }
window.orderBack(nil)

Task { @MainActor in
    try? await Task.sleep(for: .milliseconds(400))
    let safety = ComputerSafety(isEnabled: true)
    safety.showsIndicator = false
    let executor = ComputerExecutor(safety: safety, allowsOwnProcess: true)
    let me = JSONValue.string(String(getpid()))
    let pointer = NSEvent.mouseLocation
    let front = NSWorkspace.shared.frontmostApplication?.localizedName ?? "?"
    func run(_ action: String, _ params: [String: JSONValue]) async -> Result<JSONValue, Error> {
        do { return .success(try await executor.perform(action: action, params: params)) } catch { return .failure(error) }
    }
    func err(_ r: Result<JSONValue, Error>) -> ComputerError? {
        if case .failure(let e) = r { return e as? ComputerError } else { return nil }
    }

    let treeResult = await run("ui_tree", ["app": me])
    if let e = err(treeResult) {
        print("ui_tree failed:", e.responseText)
        if e.message.contains("locked") { print("The Mac is locked: unlock it and run again."); exit(3) }
    }
    let tree = try? treeResult.get()
    let text = tree?["text"]?.stringValue ?? ""
    print(text)
    check(text.contains("\"Acorn Background Test\""), "ui_tree lists the window")
    check(text.contains("button \"Save Draft\"") && text.contains("#save-button"), "ui_tree lists the button with its identifier")
    check(text.contains("placeholder=\"Subject\"") && text.contains("editable"), "ui_tree marks the text field editable")
    check(text.contains("\"Send\"") && text.contains("disabled"), "ui_tree marks the disabled button")

    let p1 = await run("ui_press", ["app": me, "query": "save draft"])
    check((try? p1.get())?["action"]?.stringValue == "press" && target.presses == 1, "ui_press by text presses the button")
    let line = text.split(separator: "\n").first { $0.contains("button \"Save Draft\"") } ?? "?"
    let id = String(line.split(separator: " ").first ?? "?")
    _ = await run("ui_press", ["app": me, "element": .string(id)])
    check(target.presses == 2, "ui_press by id \(id) presses the button")

    let f = await run("ui_set_value", ["app": me, "query": "Subject", "role": "textfield", "text": "Quarterly report"])
    check(field.stringValue == "Quarterly report", "ui_set_value fills the text field")
    check((try? f.get())?["characters"]?.intValue == 16 && (try? f.get())?["text"] == nil, "ui_set_value does not echo the value")
    check(target.returns == 0, "ui_set_value does not press Return")
    _ = await run("ui_press", ["app": me, "query": "save draft", "action": "showmenu"])
    check(target.menus == 1, "ui_press opens the context menu")
    _ = await run("ui_set_value", ["app": me, "query": "Remember me", "text": "on"])
    check(box.state == .on, "ui_set_value ticks the checkbox")

    check(err(await run("ui_press", ["app": me, "query": "Send"]))?.message.contains("disabled") == true, "a disabled button is refused")
    check(err(await run("ui_press", ["app": me, "query": "Launch rockets"]))?.code == .notFound, "a missing element is not_found")
    check(err(await run("ui_press", ["app": me, "element": "w0.99.4"]))?.message.contains("no longer exists") == true, "a stale id says so")
    check(err(await run("ui_set_value", ["app": me, "query": "Save Draft", "text": "x"]))?.message.contains("not editable") == true, "a button is not editable")
    check(err(await run("ui_tree", ["app": "No Such App 4711"]))?.hint?.contains("background: true") == true, "an app that is not running gets a hint")
    if !ComputerPermissions.accessibility {
        check(err(await run("ui_tree", ["app": "Finder"]))?.code == .accessibilityDenied, "other apps need Accessibility")
    }
    if !ComputerPermissions.screenRecording {
        check(err(await run("window_screenshot", ["app": "Finder"]))?.code == .screenRecordingDenied, "window_screenshot needs Screen Recording")
    }

    // Acorn sends input only to the target process, never to the shared pointer.
    // Someone working on the Mac moves it, so a moved pointer is only a note.
    if NSEvent.mouseLocation == pointer {
        check(true, "the pointer did not move")
    } else {
        print("NOTE the pointer moved during the test; this is normal while someone uses the Mac")
    }
    check((NSWorkspace.shared.frontmostApplication?.localizedName ?? "?") == front && !NSApp.isActive, "the front app stayed \(front)")
    check(safety.log.contains { $0.summary == "Pressed \"save draft\" in \(getpid())" }, "the activity log has a plain summary")
    print(Checks.failures == 0 ? "ALL PASSED" : "\(Checks.failures) FAILED")
    exit(Checks.failures == 0 ? 0 : 1)
}
app.run()
